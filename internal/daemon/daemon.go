package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fm39hz/gobroom/internal/access"
	"github.com/fm39hz/gobroom/internal/api"
	"github.com/fm39hz/gobroom/internal/artifacts"
	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/controlplane"
	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/netpolicy"
	"github.com/fm39hz/gobroom/internal/normalize"
	"github.com/fm39hz/gobroom/internal/provider"
	"github.com/fm39hz/gobroom/internal/quota"
	"github.com/fm39hz/gobroom/internal/ranking"
	runtimehealth "github.com/fm39hz/gobroom/internal/runtime"
	sessionruntime "github.com/fm39hz/gobroom/internal/runtime/sessionstore"
	"github.com/fm39hz/gobroom/internal/store"
	usageworker "github.com/fm39hz/gobroom/internal/usage"
	"golang.org/x/sync/semaphore"
)

type Config struct {
	DBPath                  string
	RuntimeSpoolPath        string
	RuntimeSpoolMaxBytes    int64
	RuntimeSpoolMaxRecords  int
	RuntimeSpoolMaxAttempts int
	IPCPath                 string
	HTTPEnabled             bool
	HTTPAddr                string
	HTTPControl             bool
	HTTPControlAddr         string
	HTTPToken               string
	HTTPControlToken        string
	UsagePolicy             *UsagePolicy
	ProviderManifestDir     string
	// ConfigBundlePath explicitly reapplies a secret-free desired configuration
	// at Start, before catalog freeze and serving. Empty means DB-managed state.
	ConfigBundlePath          string
	QuotaPolling              bool
	UsageDrainTimeout         time.Duration
	ArtifactStoreDir          string
	ArtifactStoreMaxBytes     int64
	ArtifactStoreMaxBodyBytes int64
	CallbackIngress           AuthorizationCallbackIngressConfig
}

type Daemon struct {
	usagePolicy               UsagePolicy
	config                    Config
	providerModules           []provider.RuntimeModule
	store                     *store.Store
	persistenceSpool          *runtimehealth.DurablePersistenceSpool
	artifactStore             *artifacts.Store
	server                    *api.Server
	ipc                       *IPCServer
	ipcLease                  *ipcSocket
	http                      *http.Server
	httpControl               *http.Server
	httpCallback              *http.Server
	callbackIngress           *authorizationCallbackIngress
	listeners                 httpListeners
	addresses                 atomic.Pointer[ListenerAddresses]
	kernel                    *kernel.Kernel
	networks                  *netpolicy.Manager
	networkMu                 sync.RWMutex
	rankingSources            []ranking.Source // nil selects the builtin ones
	accountReaders            []access.Reader  // nil uses the built-in ones
	providerBindings          map[string]provider.RuntimeBinding
	providerRegistry          *provider.RuntimeRegistry
	providerCatalog           []provider.DefinitionMetadata
	strategyCatalog           *kernel.StrategyCatalog
	strategyDefinitions       []kernel.StrategyDefinition
	extensionCatalog          extensions.CatalogView
	setupSchemas              *extensions.Snapshot
	authFlows                 map[string]provider.AuthFlow
	providerAuthModes         map[extensions.Ref]string
	providerAuthFlowIDs       map[extensions.Ref]map[string]string
	sessionCache              *sessionruntime.Cache
	usageWorker               *usageworker.Worker
	policy                    *runtimehealth.PolicyGate
	quotaPersistence          *runtimehealth.QuotaSnapshotQueue
	transformBindingsMu       sync.Mutex
	mu                        sync.Mutex
	authorizationMu           sync.Mutex
	authorizations            *authorizationSessions
	callbackMu                sync.Mutex
	callbackListeners         map[string]*authorizationCallbackListener
	callbackBindings          map[authorizationCallbackKey]authorizationCallbackBinding
	callbackReservations      map[authorizationCallbackKey]authorizationCallbackReservation
	callbacksClosed           bool
	runCtx                    context.Context
	runCancel                 context.CancelFunc
	authWG                    sync.WaitGroup
	credentialRefreshMu       sync.Mutex
	credentialRefreshes       map[string]*credentialRefreshLock
	activationWake            chan struct{}
	activationDone            chan struct{}
	logMu                     sync.RWMutex
	logs                      []LogRecord
	stop                      func(context.Context) error
	stopErr                   error
	sessionPersistenceFailure func() error
	events                    eventHub
	background                sync.WaitGroup // work that outlives the call that asked for it
	standingsMu               sync.Mutex
	standingsRun              *standingsRun
	standingsTried            time.Time // last background download of leaderboards
}

func (d *Daemon) appendLog(level, message string) {
	record := LogRecord{At: time.Now(), Level: level, Message: message}
	d.storeLog(record)
	logLevel := slog.LevelInfo
	switch strings.ToLower(level) {
	case "warn", "warning":
		logLevel = slog.LevelWarn
	case "error":
		logLevel = slog.LevelError
	case "debug":
		logLevel = slog.LevelDebug
	}
	slog.Log(context.Background(), logLevel, message)
}

func (d *Daemon) appendAccessLog(entry api.AccessLogRecord) {
	level := "info"
	logLevel := slog.LevelInfo
	// A stream can fail after its 200 was sent, so the status alone is not enough.
	if !entry.Cancelled && (entry.Status >= 500 || entry.Status < 400 && entry.Error != "") {
		level, logLevel = "error", slog.LevelError
	} else if entry.Status >= 400 || entry.Cancelled {
		level, logLevel = "warn", slog.LevelWarn
	}
	record := LogRecord{
		At: entry.At, Level: level, Message: "HTTP request", RequestID: entry.RequestID,
		Method: entry.Method, Path: entry.Path, Status: entry.Status, DurationMS: entry.DurationMS,
		Bytes: entry.Bytes, Model: entry.Model, Operation: entry.Operation, Error: entry.Error,
	}
	d.storeLog(record)
	fields := []any{
		"request_id", record.RequestID, "method", record.Method, "path", record.Path,
		"status", record.Status, "duration_ms", record.DurationMS, "bytes", record.Bytes,
		"model", record.Model, "operation", record.Operation,
	}
	if record.Error != "" {
		fields = append(fields, "error", record.Error)
	}
	slog.Log(context.Background(), logLevel, record.Message, fields...)
}

// publishQuota announces quota evidence. Running out also changes what a model
// says about its cost.
func (d *Daemon) publishQuota(snapshot quota.Snapshot) {
	d.events.publish(control.TopicQuota)
	if snapshot.Exhausted(time.Now()) {
		d.events.publish(control.TopicStandings)
	}
}

// appendRouteFailure records why a route failed as it happens: a later success
// clears the route's health, and with it the only other copy of the reason.
func (d *Daemon) appendRouteFailure(ctx context.Context, failure kernel.RouteFailure) {
	route := failure.Route.Label()
	api.NoteRouteFailure(ctx, route, failure.Message, failure.Skipped)
	// The access record explains these. A deadline is not the client leaving.
	if failure.Skipped || errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	requestID, model, operation := api.RequestSummary(ctx)
	next := "stop"
	if failure.Fallback {
		next = "fallback"
	}
	record := LogRecord{
		At: time.Now(), Level: "warn", Message: "route failed", RequestID: requestID, Model: model, Operation: operation,
		DurationMS: failure.Elapsed.Milliseconds(), Error: failure.Message, Route: route, Connection: failure.Route.CredentialID,
		UpstreamStatus: failure.Status, Cause: string(failure.Cause), Effect: string(failure.Effect), Next: next,
	}
	d.storeLog(record)
	slog.Warn(record.Message,
		"request_id", record.RequestID, "model", record.Model, "route", record.Route, "connection", record.Connection,
		"upstream_status", record.UpstreamStatus, "cause", record.Cause, "effect", record.Effect, "next", record.Next,
		"duration_ms", record.DurationMS, "error", record.Error,
	)
}

func (d *Daemon) storeLog(record LogRecord) {
	defer d.events.publish(control.TopicLogs)
	d.logMu.Lock()
	defer d.logMu.Unlock()
	d.logs = append(d.logs, record)
	if len(d.logs) > 256 {
		d.logs = d.logs[len(d.logs)-256:]
	}
}

func New(config Config) *Daemon { return NewWithProviderModules(config) }

// NewWithProviderModules lets a statically linked daemon build add reusable
// provider implementations at the composition root. Provider manifests and
// ordinary TUI/CLI workflows remain data-driven and unchanged.
func NewWithProviderModules(config Config, modules ...provider.RuntimeModule) *Daemon {
	return &Daemon{config: config, providerModules: append([]provider.RuntimeModule(nil), modules...)}
}

func (d *Daemon) Start(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stop != nil {
		return fmt.Errorf("daemon is already started")
	}
	if d.config.UsageDrainTimeout < 0 {
		return fmt.Errorf("usage drain timeout must not be negative")
	}
	if d.config.HTTPControl && strings.TrimSpace(d.config.HTTPControlToken) == "" {
		return fmt.Errorf("HTTP control token is required")
	}
	if d.config.HTTPControl && d.config.HTTPControlToken == d.config.HTTPToken {
		return fmt.Errorf("HTTP control token must differ from inference token")
	}
	policy := DefaultUsagePolicy()
	if d.config.UsagePolicy != nil {
		policy = *d.config.UsagePolicy
	}
	if err := policy.Validate(); err != nil {
		return err
	}
	d.usagePolicy = policy
	callbackIngress, err := callbackIngressConfig(d.config.CallbackIngress)
	if err != nil {
		return err
	}
	d.stopErr = nil
	if err := ctx.Err(); err != nil {
		return err
	}
	listeners, err := reserveHTTPListeners(ctx, d.config)
	if err != nil {
		return err
	}
	if listeners.callback != nil {
		d.callbackIngress = &authorizationCallbackIngress{origin: callbackIngress.origin, address: listeners.callback.Addr().String()}
	} else {
		d.callbackIngress = nil
	}
	started := false
	defer func() {
		if !started {
			listeners.close()
			d.callbackIngress = nil
		}
	}()
	ipcReservation, err := acquireIPCSocket(ctx, d.config.IPCPath)
	if err != nil {
		return err
	}
	defer func() {
		if !started {
			_ = ipcReservation.close()
		}
	}()
	s, err := store.Open(d.config.DBPath)
	if err != nil {
		return err
	}
	d.store = s
	startupBundle, err := readStartupBundle(d.config.ConfigBundlePath)
	if err != nil {
		_ = s.Close()
		return err
	}
	d.appendLog("info", "daemon starting")
	if reset := s.UsageResetCounts(); reset.Events > 0 || reset.Daily > 0 {
		d.appendLog("warn", fmt.Sprintf("replaced incompatible usage history: events=%d daily=%d; provider configuration preserved", reset.Events, reset.Daily))
	}
	spoolPath := d.config.RuntimeSpoolPath
	if spoolPath == "" && d.config.DBPath != ":memory:" {
		spoolPath = d.config.DBPath + ".runtime-spool.json"
	}
	if spoolPath != "" {
		d.persistenceSpool, err = runtimehealth.OpenDurablePersistenceSpool(spoolPath, d.config.RuntimeSpoolMaxBytes, d.config.RuntimeSpoolMaxRecords, d.config.RuntimeSpoolMaxAttempts)
		if err != nil {
			_ = s.Close()
			return fmt.Errorf("open runtime persistence spool: %w", err)
		}
		if count := d.persistenceSpool.DeadLetterCount(); count > 0 {
			d.appendLog("error", fmt.Sprintf("runtime persistence spool has %d dead-letter records at %s", count, d.persistenceSpool.Path()))
		}
	}
	runtimeRegistry, err := provider.NewRuntimeRegistryWithModules(d.providerModules...)
	if err != nil {
		_ = s.Close()
		return err
	}
	d.sessionCache, err = sessionruntime.New(s)
	if err != nil {
		_ = s.Close()
		return err
	}
	if err := runtimeRegistry.ReplaceSessionStore(d.sessionCache); err != nil {
		_ = s.Close()
		return err
	}
	if d.config.ProviderManifestDir != "" {
		if err := runtimeRegistry.LoadDefinitionDir(d.config.ProviderManifestDir); err != nil {
			_ = s.Close()
			return fmt.Errorf("load provider manifests: %w", err)
		}
	}
	if err := d.loadStoredProviderDefinitions(runtimeRegistry); err != nil {
		_ = s.Close()
		return err
	}
	if startupBundle != nil {
		for _, definition := range startupBundle.ProviderDefinitions {
			if err := runtimeRegistry.RegisterDefinitionIfAbsent(definition); err != nil {
				_ = s.Close()
				return fmt.Errorf("register startup provider definition: %w", err)
			}
		}
	}
	d.providerRegistry = runtimeRegistry
	d.providerCatalog, err = runtimeRegistry.DefinitionCatalog()
	if err != nil {
		_ = s.Close()
		return fmt.Errorf("build provider definition catalog: %w", err)
	}
	runtimeBindings, err := runtimeRegistry.BuildBindings()
	if err != nil {
		_ = s.Close()
		return err
	}
	operationSnapshot, err := runtimeRegistry.OperationSnapshot()
	if err != nil {
		_ = s.Close()
		return fmt.Errorf("build operation catalog: %w", err)
	}
	d.extensionCatalog, err = runtimeRegistry.ExtensionCatalog()
	if err != nil {
		_ = s.Close()
		return fmt.Errorf("build extension catalog: %w", err)
	}
	extensionSnapshot, err := runtimeRegistry.FreezeCatalog()
	if err != nil {
		_ = s.Close()
		return fmt.Errorf("resolve frozen extension catalog: %w", err)
	}
	d.setupSchemas = extensionSnapshot
	d.strategyCatalog, err = kernel.NewStrategyCatalog(extensionSnapshot)
	if err != nil {
		_ = s.Close()
		return fmt.Errorf("bind strategy catalog: %w", err)
	}
	d.strategyDefinitions = d.strategyCatalog.Definitions()
	if startupBundle != nil {
		if _, err := d.networkAssignmentsForBundle(ctx, *startupBundle, extensionSnapshot); err != nil {
			_ = s.Close()
			return fmt.Errorf("validate startup network requirements: %w", err)
		}
		if err := applyStartupBundle(s, *startupBundle, d.strategyCatalog, extensionSnapshot, runtimeBindings); err != nil {
			_ = s.Close()
			return fmt.Errorf("validate startup config bundle: %w", err)
		}
	}
	d.providerBindings = runtimeBindings
	d.networks = netpolicy.NewManager()
	if err := d.reloadNetworks(ctx); err != nil {
		d.networks.Close()
		_ = s.Close()
		return fmt.Errorf("load connection networking: %w", err)
	}
	defer func() {
		if d.stop == nil && d.networks != nil {
			d.networks.Close()
		}
	}()
	d.authFlows = runtimeRegistry.AuthFlowsForBindings(runtimeBindings)
	d.providerAuthModes = runtimeRegistry.DefaultCredentialTypes()
	d.providerAuthFlowIDs = runtimeRegistry.AuthFlowIDsByDefinition()
	d.server = api.NewServerWithRuntimeBindings(s, runtimeBindings, d.strategyCatalog)
	d.server.SetAccessLogger(d.appendAccessLog)
	d.server.SetProviderDefinitionCatalog(d.providerCatalog)
	d.server.SetExtensionCatalog(d.extensionCatalog)
	if err := d.server.SetOperationSnapshot(operationSnapshot); err != nil {
		_ = s.Close()
		return fmt.Errorf("bind data-plane operation catalog: %w", err)
	}
	for _, ingress := range runtimeRegistry.ClientIngresses() {
		if err := d.server.RegisterOperationIngress(ingress); err != nil {
			_ = s.Close()
			return fmt.Errorf("register client ingress %q: %w", ingress.IngressRef().Key(), err)
		}
	}
	d.server.SetDataPlaneToken(d.config.HTTPToken)
	ctx, cancel := context.WithCancel(ctx)
	d.runCtx = ctx
	d.runCancel = cancel
	var bodyStore *artifacts.Store
	defer func() {
		if !started {
			cancel()
			d.runCancel = nil
			if bodyStore != nil {
				_ = bodyStore.Close()
			}
		}
	}()
	if d.server.Control() == nil {
		_ = s.Close()
		if err := d.server.InitializationError(); err != nil {
			return fmt.Errorf("initialize control plane: %w", err)
		}
		return fmt.Errorf("initialize control plane: manager is unavailable without an initialization error")
	}
	d.policy = runtimehealth.NewPolicyGate()
	d.policy.SetEnrichmentContext(ctx)
	quotaPersistence := runtimehealth.NewQuotaSnapshotQueue(quotaSnapshotSinkFunc(d.persistQuotaSnapshot), 512, func(snapshot quota.Snapshot, err error) {
		d.appendLog("error", fmt.Sprintf("persist quota evidence %s/%s/%s/%s: %v", snapshot.ProviderNodeID, snapshot.ConnectionID, snapshot.ModelRef, snapshot.WindowName, err))
	})
	d.quotaPersistence = quotaPersistence
	d.policy.SetOutcomeQuotaObserver(func(snapshot quota.Snapshot) {
		d.publishQuota(snapshot)
		if !quotaPersistence.Enqueue(snapshot) {
			d.appendLog("warn", "quota evidence was not queued (queue full or configuration reset in progress)")
		}
	})
	d.kernel, err = kernel.New(d.server.Control().Snapshot(), d.policy, 256)
	if err != nil {
		_ = s.Close()
		return err
	}
	maxArtifactBytes := d.config.ArtifactStoreMaxBytes
	if maxArtifactBytes <= 0 {
		maxArtifactBytes = 256 << 20
	}
	maxArtifactBodyBytes := d.config.ArtifactStoreMaxBodyBytes
	if maxArtifactBodyBytes <= 0 || maxArtifactBodyBytes > maxArtifactBytes {
		maxArtifactBodyBytes = min(maxArtifactBytes, int64(64<<20))
	}
	bodyStore, err = artifacts.NewStore(d.config.ArtifactStoreDir, artifacts.Limits{MaxBytes: maxArtifactBytes, MaxBodyBytes: maxArtifactBodyBytes, DefaultTTL: time.Hour})
	if err != nil {
		_ = s.Close()
		return fmt.Errorf("initialize artifact body store: %w", err)
	}
	d.artifactStore = bodyStore
	d.kernel.ArtifactStore = bodyStore
	d.server.SetArtifactStore(bodyStore)
	d.kernel.Scheduler.SetStrategyDefinitions(d.strategyDefinitions)
	d.kernel.Features, err = kernel.NewFeatureRegistryFromCatalog(extensionSnapshot)
	if err != nil {
		_ = s.Close()
		return fmt.Errorf("bind feature evaluators: %w", err)
	}
	d.kernel.Transforms, err = kernel.NewRequestTransformRegistryFromCatalog(extensionSnapshot)
	if err != nil {
		_ = s.Close()
		return fmt.Errorf("bind request transforms: %w", err)
	}
	d.kernel.ResponseTransforms, err = kernel.NewResponseTransformRegistryFromCatalog(extensionSnapshot)
	if err != nil {
		_ = s.Close()
		return fmt.Errorf("bind response transforms: %w", err)
	}
	if err := d.kernel.ValidateTransformBindings(d.kernel.Snapshots.Load().TransformBindings); err != nil {
		_ = s.Close()
		return fmt.Errorf("validate configured transform bindings: %w", err)
	}
	d.kernel.Operations = operationSnapshot
	d.kernel.UsageCatalog = operationSnapshot.ExtensionCatalog()
	d.kernel.UsageLimits = kernel.UsageLimits{MaxValues: d.usagePolicy.MaxValues, MaxExtensionBytes: d.usagePolicy.MaxExtensionBytes}
	d.kernel.UsageCapture = kernel.UsageCapturePolicy{Enabled: d.usagePolicy.CaptureRaw, MaxBytes: d.usagePolicy.MaxRawBytes}
	if err := s.SetUsageCatalog(d.kernel.UsageCatalog); err != nil {
		_ = s.Close()
		return fmt.Errorf("bind usage history catalog: %w", err)
	}
	if err := s.SetUsageLimits(d.kernel.UsageLimits); err != nil {
		_ = s.Close()
		return fmt.Errorf("bind usage history limits: %w", err)
	}
	if err := s.SetUsageCapturePolicy(d.kernel.UsageCapture); err != nil {
		_ = s.Close()
		return fmt.Errorf("bind raw usage policy: %w", err)
	}
	d.kernel.Adapters = runtimeRegistry.AdaptersForBindings(runtimeBindings)
	d.kernel.NetworkContext = d.connectionNetworkContext
	d.kernel.ErrorClassifiers = runtimeRegistry.ErrorClassifiersForBindings(runtimeBindings)
	d.kernel.UsageSources = runtimeRegistry.UsageSources()
	d.kernel.SessionStores = runtimeRegistry.SessionStores()
	d.bindSessionPersistence()
	opportunisticQuota := &runtimehealth.OpportunisticQuota{
		NetworkContext:    d.connectionNetworkContext,
		Context:           ctx,
		Sources:           runtimeRegistry.QuotaSourcesForBindings(runtimeBindings),
		Endpoints:         runtimeRegistry.Endpoints(),
		Transports:        runtimeRegistry.Transports(),
		AcquireCredential: d.acquireQuotaCredentialLease,
		Record: func(snapshot quota.Snapshot) {
			resolved, accepted := d.policy.UpsertQuota(snapshot)
			if !accepted {
				return
			}
			d.publishQuota(resolved)
			if !quotaPersistence.Enqueue(resolved) {
				d.appendLog("warn", "opportunistic quota snapshot was not queued (queue full or configuration reset in progress)")
			}
		},
		OnError: func(route kernel.Route, stage, code string) {
			d.appendLog("warn", fmt.Sprintf("quota source failure: provider=%s connection=%s source=%s stage=%s code=%s", route.NodeID, route.CredentialID, route.QuotaSourceRef.ID, stage, code))
		},
	}
	d.policy.SetQuotaEnricher(opportunisticQuota.Trigger)
	quotaPersistenceDone := make(chan struct{})
	go func() {
		defer close(quotaPersistenceDone)
		quotaPersistence.Run()
	}()
	quotaPollerDone := make(chan struct{})
	go func() {
		defer close(quotaPollerDone)
		(runtimehealth.QuotaPoller{
			NetworkContext:    d.connectionNetworkContext,
			Sources:           runtimeRegistry.QuotaSourcesForBindings(runtimeBindings),
			Endpoints:         runtimeRegistry.Endpoints(),
			Transports:        runtimeRegistry.Transports(),
			Snapshot:          func() kernel.Snapshot { return d.kernel.Snapshots.Load() },
			AcquireCredential: d.acquireQuotaCredentialLease,
			Record: func(snapshot quota.Snapshot) {
				resolved, accepted := d.policy.UpsertQuota(snapshot)
				if !accepted {
					return
				}
				d.publishQuota(resolved)
				if !quotaPersistence.Enqueue(resolved) {
					d.appendLog("warn", "quota poll snapshot was not queued (queue full or configuration reset in progress)")
				}
			},
			OnError: func(route kernel.Route, stage, code string) {
				d.appendLog("warn", fmt.Sprintf("quota source failure: provider=%s connection=%s source=%s stage=%s code=%s", route.NodeID, route.CredentialID, route.QuotaSourceRef.ID, stage, code))
			},
			Enabled: d.config.QuotaPolling,
		}).Run(ctx)
	}()
	d.kernel.AcquireCredential = d.acquireCredentialLease
	d.kernel.RefreshCredentialLease = d.refreshCredentialLease
	healthQueue := runtimehealth.NewHealthObservationQueue(8192, func(observation runtimehealth.HealthObservation) error {
		return d.persistHealthObservation(observation)
	}, func(observation runtimehealth.HealthObservation, err error) {
		slog.Error("health state persistence failed", "scope", observation.State.LastScope, "route", observation.Route.ID, "error", err)
	})
	healthEventsDone := make(chan struct{})
	go func() {
		defer close(healthEventsDone)
		healthQueue.Run()
	}()
	d.policy.Health.SetObserver(func(route kernel.Route, state runtimehealth.RouteHealth) {
		d.events.publish(control.TopicHealth)
		if !healthQueue.Enqueue(runtimehealth.HealthObservation{Route: route, State: state}) {
			slog.Error("health state queue rejected observation", "scope", state.LastScope, "route", route.ID)
		}
	})
	initialRoutes := d.kernel.Snapshots.Load().Routes
	networkConfig, err := d.store.NetworkConfig(ctx)
	if err != nil {
		return fmt.Errorf("restore network quota groups: %w", err)
	}
	connections, err := d.store.Connections("")
	if err != nil {
		return fmt.Errorf("restore network connections: %w", err)
	}
	quotaSubjects, err := quotaSubjectIndexForConfig(networkConfig, initialRoutes, connections, "db:"+d.config.DBPath)
	if err != nil {
		return fmt.Errorf("compile network quota groups: %w", err)
	}
	d.policy.SetQuotaSubjects(quotaSubjects)
	d.policy.SetGenerations(initialRoutes)
	quotaSnapshots, err := d.store.QuotaSnapshots()
	if err != nil {
		return fmt.Errorf("restore quota snapshots: %w", err)
	}
	for _, snapshot := range quotaSnapshots {
		if d.policy.AcceptsQuotaSnapshot(snapshot) {
			d.policy.SetQuota(snapshot)
		}
	}
	if err := d.restoreHealthForRoutes(initialRoutes); err != nil {
		return fmt.Errorf("restore scoped health state: %w", err)
	}
	spoolReplayDone := d.runPersistenceSpoolReplay(ctx, healthQueue, quotaPersistence)
	d.kernel.OnRouteFailure = d.appendRouteFailure
	d.server.SetExecutor(func(ctx context.Context, request normalize.Request, writer http.ResponseWriter) error {
		err := d.kernel.Execute(ctx, request, kernel.Credential{}, writer)
		if failure, ok := kernel.ExecutionFailureForError(err); ok && d.policy != nil && len(failure.Context.Candidates) > 0 {
			explanations := d.policy.ExplainRoutes(failure.Context.Candidates, time.Now(), "", request.Session.ID)
			for _, explanation := range explanations {
				if !explanation.Usable {
					api.NoteRouteFailure(ctx, explanation.Route.Label(), explanation.Reason, true)
				}
			}
			if len(explanations) > 0 && explanations[0].Refusal != nil {
				err = runtimehealth.WrapRouteRefusal(err, explanations[0].Refusal)
			}
		}
		return err
	})
	d.server.SetReloadHook(func(snapshot kernel.Snapshot) (kernel.Snapshot, error) {
		if err := d.reloadNetworks(ctx); err != nil {
			return d.kernel.Snapshots.Load(), err
		}
		if err := d.kernel.ValidateTransformBindings(snapshot.TransformBindings); err != nil {
			return d.kernel.Snapshots.Load(), err
		}
		if err := kernel.ValidateSnapshot(snapshot); err != nil {
			return d.kernel.Snapshots.Load(), err
		}
		cfg, err := d.store.NetworkConfig(ctx)
		if err != nil {
			return d.kernel.Snapshots.Load(), err
		}
		connections, err := d.store.Connections("")
		if err != nil {
			return d.kernel.Snapshots.Load(), err
		}
		quotaSubjects, err := quotaSubjectIndexForConfig(cfg, snapshot.Routes, connections, "db:"+d.config.DBPath)
		if err != nil {
			return d.kernel.Snapshots.Load(), err
		}
		previous := d.kernel.Snapshots.Load()
		if err := d.applyQuotaServingTransition(previous, snapshot, quotaSubjects, func() error { return d.kernel.PublishSnapshot(snapshot) }); err != nil {
			return d.kernel.Snapshots.Load(), err
		}
		return d.kernel.Snapshots.Load(), nil
	})
	d.activationWake, d.activationDone = make(chan struct{}, 1), make(chan struct{})
	go d.runCredentialActivations(ctx)
	retentionDone := runUsageRetention(ctx, d.usagePolicy.Retention, s.PruneUsageBatch, func() { d.appendLog("warn", "usage retention pass incomplete") })
	usageCtx, cancelUsage := context.WithCancelCause(context.Background())
	usageDone := make(chan error, 1)
	engine := d.kernel
	worker := &usageworker.Worker{Store: s, Events: engine.Events, OnSaved: func() { d.events.publish(control.TopicUsage) }, OnFailure: func() {
		d.appendLog("error", "usage persistence incomplete; inspect storage and persistence counters")
	}}
	d.usageWorker = worker
	d.server.SetUsagePersistenceObserver(func() usageworker.Status {
		status := worker.Snapshot()
		status.QueueDropped = engine.DroppedUsage()
		return status
	})
	go func() {
		usageDone <- worker.Run(usageCtx)
	}()
	d.background.Go(func() { d.runBackgroundRefresh(ctx) })
	sessionDone := make(chan struct{})
	go func() {
		defer close(sessionDone)
		d.sessionCache.Run(ctx)
	}()

	d.stop = func(stopCtx context.Context) error {
		cancel()
		d.background.Wait()
		<-retentionDone
		d.cancelAuthorizationSessions()
		d.authWG.Wait()
		<-d.activationDone
		d.closeAuthorizationCallbacks()
		if d.kernel != nil {
			d.kernel.Close()
		}
		usageErr := drainUsage(stopCtx, d.config.UsageDrainTimeout, cancelUsage, usageDone)
		status := worker.Snapshot()
		if usageErr != nil {
			d.appendLog("error", fmt.Sprintf("usage drain incomplete: persisted=%d failed=%d abandoned=%d", status.Persisted, status.Failed, status.Abandoned))
		}
		if dropped := engine.DroppedUsage(); dropped > 0 {
			d.appendLog("warn", fmt.Sprintf("usage admission dropped %d events before shutdown", dropped))
		}
		<-spoolReplayDone
		healthQueue.Close()
		<-sessionDone
		<-healthEventsDone
		<-quotaPollerDone
		opportunisticQuota.Close()
		if d.networks != nil {
			d.networks.Close()
		}
		quotaPersistence.Close()
		<-quotaPersistenceDone
		if d.artifactStore != nil {
			_ = d.artifactStore.Close()
			d.artifactStore = nil
		}
		_ = d.store.Close()
		return errors.Join(usageErr, d.sessionPersistenceFailure())
	}

	d.ipc = NewIPCServer(d.config.IPCPath, d.handleIPC)
	d.ipc.operationProbe = d.serveOperationProbe
	d.ipc.events = d.serveEvents
	d.ipc.afterReply = func(request IPCRequest, response IPCResponse) {
		if request.Method == "shutdown" && response.OK {
			go d.Stop(context.Background())
		}
	}
	if err := ctx.Err(); err != nil {
		cleanupErr := d.stop(context.Background())
		d.stop = nil
		return errors.Join(err, cleanupErr)
	}
	if err := d.ipc.startReserved(ctx, ipcReservation); err != nil {
		cleanupErr := d.stop(context.Background())
		d.stop = nil
		return errors.Join(err, cleanupErr)
	}
	d.ipcLease = ipcReservation

	addresses := ListenerAddresses{IPC: d.config.IPCPath}
	d.listeners = listeners
	if listeners.data != nil {
		addresses.HTTP = listeners.data.Addr().String()
		d.http = newDaemonHTTPServer(addresses.HTTP, d.server.HandlerWithOptions(api.HandlerOptions{DataPlane: true}), ctx)
		d.serveHTTP(d.http, listeners.data, "data plane")
	}
	if listeners.control != nil {
		addresses.HTTPControl = listeners.control.Addr().String()
		d.httpControl = newDaemonHTTPServer(addresses.HTTPControl, d.controlHTTPHandler(), ctx)
		d.serveHTTP(d.httpControl, listeners.control, "control plane")
	}
	if listeners.callback != nil {
		addresses.CallbackIngress = listeners.callback.Addr().String()
		d.httpCallback = d.newAuthorizationIngressServer(ctx, addresses.CallbackIngress)
		d.serveHTTP(d.httpCallback, listeners.callback, "authorization callback ingress")
	}
	d.addresses.Store(&addresses)
	started = true
	return nil
}

func persistHealthState(stateStore *store.Store, route kernel.Route, state runtimehealth.RouteHealth) error {
	if state.Lane == runtimehealth.HealthAuthentication {
		record := store.AuthRuntime{ProviderNodeID: route.NodeID, ConnectionID: route.CredentialID, ModelRef: route.ExternalModel, RouteID: route.ID, Scope: state.LastScope, OperationRef: state.OperationRef, Generation: state.Generation, CredentialRevision: route.HealthGeneration.Credential, Status: healthStatus(state), Failures: state.Failures, Successes: state.Successes, BlockedUntil: formatTime(state.CooldownUntil), LastError: state.LastError, Cause: string(state.LastCause), Evidence: string(state.LastEvidence), Confidence: state.Confidence, LastAttempt: formatTime(state.LastAttempt), LastSuccess: formatTime(state.LastSuccess), ObservedAt: state.LastAttempt}
		switch state.LastScope {
		case kernel.ScopeProvider:
			record.ConnectionID, record.ModelRef, record.RouteID = "", "", ""
		case kernel.ScopeConnection:
			record.ModelRef, record.RouteID = "", ""
		}
		return stateStore.SaveAuthRuntime(record)
	}
	if state.LastCause == kernel.CauseAuth {
		return fmt.Errorf("authentication evidence requires the authentication health lane")
	}
	switch state.LastScope {
	case kernel.ScopeOperation:
		return stateStore.SaveOperationRuntime(store.OperationRuntime{ConnectionID: route.CredentialID, ModelRef: route.ExternalModel, OperationRef: state.OperationRef, Status: healthStatus(state), BlockedUntil: formatTime(state.CooldownUntil), LastError: state.LastError, Cause: string(state.LastCause), Evidence: string(state.LastEvidence), Confidence: state.Confidence, Generation: state.Generation, Failures: state.Failures, Successes: state.Successes, LastAttempt: formatTime(state.LastAttempt), LastSuccess: formatTime(state.LastSuccess), ObservedAt: state.LastAttempt})
	case kernel.ScopeConnection:
		return stateStore.SaveConnectionRuntime(store.ConnectionRuntime{ConnectionID: route.CredentialID, Status: healthStatus(state), Generation: route.HealthGeneration.For(state.LastScope), ConsecutiveFailures: state.Failures, CooldownUntil: formatTime(state.CooldownUntil), LastError: state.LastError, ErrorCode: string(state.LastCause)})
	case kernel.ScopeProvider:
		return stateStore.SaveProviderRuntime(store.ProviderRuntime{ProviderNodeID: route.NodeID, Status: healthStatus(state), Generation: route.HealthGeneration.For(state.LastScope), ConsecutiveFailures: state.Failures, CooldownUntil: formatTime(state.CooldownUntil), LastError: state.LastError, ErrorCode: string(state.LastCause)})
	case kernel.ScopeRoute, kernel.ScopeRouteConnection:
		return stateStore.SaveModelAvailability(store.ModelAvailability{ConnectionID: route.CredentialID, ModelRef: route.ExternalModel, Status: healthStatus(state), Generation: route.HealthGeneration.For(state.LastScope), BlockedUntil: formatTime(state.CooldownUntil), Reason: string(state.LastCause), ErrorCode: string(state.LastScope), LastError: state.LastError, ConsecutiveFailures: state.Failures})
	default:
		return fmt.Errorf("unsupported health scope %q", state.LastScope)
	}
}

func (d *Daemon) applyQuotaServingTransition(previous, next kernel.Snapshot, subjects *runtimehealth.QuotaSubjectIndex, publish func() error) error {
	previousQuotaState := d.policy.CaptureQuotaState()
	d.policy.SetGenerations(next.Routes)
	if err := d.restoreHealthForRoutes(next.Routes); err != nil {
		d.policy.SetGenerations(previous.Routes)
		d.policy.RestoreQuotaState(previousQuotaState)
		return err
	}
	d.policy.SetQuotaSubjects(subjects)
	if err := publish(); err != nil {
		d.policy.SetGenerations(previous.Routes)
		d.policy.RestoreQuotaState(previousQuotaState)
		return err
	}
	return nil
}

func (d *Daemon) restoreHealthForRoutes(routes map[string]kernel.Route) error {
	if err := d.restoreAuthenticationHealth(routes); err != nil {
		return err
	}
	operations, err := d.store.OperationRuntimes()
	if err != nil {
		return err
	}
	for _, item := range operations {
		if kernel.OutcomeCause(item.Cause) == kernel.CauseAuth {
			continue
		}
		for _, route := range routes {
			binding, exists := route.OperationBindings[normalize.Operation(item.OperationRef.ID)]
			if !exists || binding.ContractVersion != item.OperationRef.ContractVersion || route.CredentialID != item.ConnectionID || route.ExternalModel != item.ModelRef || item.Generation != route.HealthGeneration.For(kernel.ScopeOperation) {
				continue
			}
			route.SessionOperationRef = item.OperationRef
			d.policy.Health.Restore(route, runtimehealth.RouteHealth{OperationRef: item.OperationRef, Failures: item.Failures, Successes: item.Successes, Invalid: item.Status == "invalid", Generation: item.Generation, CooldownUntil: parseTime(item.BlockedUntil), LastError: item.LastError, LastCause: kernel.OutcomeCause(item.Cause), LastScope: kernel.ScopeOperation, LastEvidence: kernel.EvidenceSource(item.Evidence), Confidence: item.Confidence, LastAttempt: parseTime(item.LastAttempt), LastSuccess: parseTime(item.LastSuccess)})
		}
	}
	connections, err := d.store.ConnectionRuntimes()
	if err != nil {
		return err
	}
	for _, item := range connections {
		if kernel.OutcomeCause(item.ErrorCode) == kernel.CauseAuth {
			continue
		}
		for _, route := range routes {
			if route.CredentialID != item.ConnectionID || item.Generation != route.HealthGeneration.For(kernel.ScopeConnection) {
				continue
			}
			d.policy.Health.Restore(route, runtimehealth.RouteHealth{Failures: item.ConsecutiveFailures, Invalid: item.Status == "invalid", Generation: item.Generation, CooldownUntil: parseTime(item.CooldownUntil), LastError: item.LastError, LastCause: kernel.OutcomeCause(item.ErrorCode), LastScope: kernel.ScopeConnection})
		}
	}
	providers, err := d.store.ProviderRuntimes()
	if err != nil {
		return err
	}
	for _, item := range providers {
		if kernel.OutcomeCause(item.ErrorCode) == kernel.CauseAuth {
			continue
		}
		for _, route := range routes {
			if route.NodeID != item.ProviderNodeID || item.Generation != route.HealthGeneration.For(kernel.ScopeProvider) {
				continue
			}
			d.policy.Health.Restore(route, runtimehealth.RouteHealth{Failures: item.ConsecutiveFailures, Invalid: item.Status == "invalid", Generation: item.Generation, CooldownUntil: parseTime(item.CooldownUntil), LastError: item.LastError, LastCause: kernel.OutcomeCause(item.ErrorCode), LastScope: kernel.ScopeProvider})
		}
	}
	availability, err := d.store.ModelAvailabilities()
	if err != nil {
		return err
	}
	for _, item := range availability {
		if kernel.OutcomeCause(item.Reason) == kernel.CauseAuth {
			continue
		}
		blockedUntil := parseTime(item.BlockedUntil)
		invalid := item.Status == "invalid"
		if !invalid && (blockedUntil.IsZero() || !blockedUntil.After(time.Now())) {
			continue
		}
		scope := kernel.OutcomeScope(item.ErrorCode)
		if scope != kernel.ScopeRoute && scope != kernel.ScopeRouteConnection {
			continue
		}
		for _, route := range routes {
			if route.CredentialID != item.ConnectionID || route.ExternalModel != item.ModelRef || item.Generation != route.HealthGeneration.For(scope) {
				continue
			}
			d.policy.Health.Restore(route, runtimehealth.RouteHealth{Failures: item.ConsecutiveFailures, Invalid: invalid, Generation: item.Generation, CooldownUntil: blockedUntil, LastError: item.LastError, LastCause: kernel.OutcomeCause(item.Reason), LastScope: scope})
		}
	}
	return nil
}

func (d *Daemon) resetConnectionRoutingState(connectionID string) error {
	reset := func() error { return d.store.ResetConnectionRoutingState(connectionID) }
	var err error
	if d.quotaPersistence != nil {
		err = d.quotaPersistence.ResetConnection(connectionID, reset)
	} else {
		err = reset()
	}
	if err == nil && d.policy != nil {
		d.policy.ClearQuotasForConnection(connectionID)
	}
	return err
}

func (d *Daemon) resetProviderRoutingState(providerNodeID string) error {
	reset := func() error { return d.store.ResetProviderRoutingState(providerNodeID) }
	var err error
	if d.quotaPersistence != nil {
		err = d.quotaPersistence.ResetProvider(providerNodeID, reset)
	} else {
		err = reset()
	}
	if err == nil && d.policy != nil {
		d.policy.ClearQuotasForProvider(providerNodeID)
	}
	return err
}

func resetProviderHealth(gate *runtimehealth.HealthGate, routes map[string]kernel.Route, connections []store.ConnectionRecord, nodeID string) {
	var providerRoute kernel.Route
	seenConnections := make(map[string]struct{})
	for _, route := range routes {
		if route.NodeID != nodeID {
			continue
		}
		if providerRoute.ID == "" {
			providerRoute = route
		}
		gate.ResetScope(route, kernel.ScopeRoute)
		gate.ResetScope(route, kernel.ScopeRouteConnection)
		if _, seen := seenConnections[route.CredentialID]; !seen {
			gate.ResetScope(route, kernel.ScopeConnection)
			seenConnections[route.CredentialID] = struct{}{}
		}
	}
	for _, connection := range connections {
		if connection.ProviderNodeID != nodeID {
			continue
		}
		if _, seen := seenConnections[connection.ID]; seen {
			continue
		}
		gate.ResetScope(kernel.Route{NodeID: nodeID, CredentialID: connection.ID}, kernel.ScopeConnection)
	}
	if providerRoute.ID == "" {
		providerRoute.NodeID = nodeID
	}
	gate.ResetScope(providerRoute, kernel.ScopeProvider)
}

func resetConnectionHealth(gate *runtimehealth.HealthGate, routes map[string]kernel.Route, connectionID, nodeID string) {
	found := false
	connectionReset := false
	for _, route := range routes {
		if route.CredentialID != connectionID {
			continue
		}
		found = true
		if nodeID == "" {
			nodeID = route.NodeID
		}
		gate.ResetScope(route, kernel.ScopeRoute)
		gate.ResetScope(route, kernel.ScopeRouteConnection)
		if !connectionReset {
			gate.ResetScope(route, kernel.ScopeConnection)
			connectionReset = true
		}
	}
	if !found {
		gate.ResetScope(kernel.Route{NodeID: nodeID, CredentialID: connectionID}, kernel.ScopeConnection)
	}
}

func (d *Daemon) loadStoredProviderDefinitions(runtimeRegistry *provider.RuntimeRegistry) error {
	definitions, err := d.store.ProviderDefinitions()
	if err != nil {
		return fmt.Errorf("load stored provider definitions: %w", err)
	}
	for _, definition := range definitions {
		if err := runtimeRegistry.RegisterDefinitionIfAbsent(definition); err != nil {
			return fmt.Errorf("register stored provider definition %q: %w", definition.ID, err)
		}
	}
	return nil
}

type credentialRefreshLock struct {
	semaphore *semaphore.Weighted
	users     int
}

func (d *Daemon) lockCredentialRefresh(ctx context.Context, connectionID string) (func(), error) {
	d.credentialRefreshMu.Lock()
	if d.credentialRefreshes == nil {
		d.credentialRefreshes = make(map[string]*credentialRefreshLock)
	}
	lock := d.credentialRefreshes[connectionID]
	if lock == nil {
		lock = &credentialRefreshLock{semaphore: semaphore.NewWeighted(1)}
		d.credentialRefreshes[connectionID] = lock
	}
	lock.users++
	d.credentialRefreshMu.Unlock()
	drop := func() {
		d.credentialRefreshMu.Lock()
		lock.users--
		if lock.users == 0 {
			delete(d.credentialRefreshes, connectionID)
		}
		d.credentialRefreshMu.Unlock()
	}
	if err := lock.semaphore.Acquire(ctx, 1); err != nil {
		drop()
		return nil, err
	}
	return func() { lock.semaphore.Release(1); drop() }, nil
}

func (d *Daemon) providerNodeForConnection(connectionID string) (string, error) {
	if connectionID == "" {
		return "", fmt.Errorf("connectionID is required")
	}
	connections, err := d.store.Connections("")
	if err != nil {
		return "", err
	}
	for _, connection := range connections {
		if connection.ID == connectionID && connection.Enabled {
			return connection.ProviderNodeID, nil
		}
	}
	return "", fmt.Errorf("enabled connection %q was not found", connectionID)
}

func (d *Daemon) Wait(ctx context.Context) error {
	d.mu.Lock()
	runCtx := d.runCtx
	d.mu.Unlock()
	if runCtx == nil {
		return fmt.Errorf("daemon has not started")
	}
	select {
	case <-ctx.Done():
	case <-runCtx.Done():
	}
	return d.Stop(context.Background())
}

func newDaemonHTTPServer(address string, handler http.Handler, base context.Context) *http.Server {
	return &http.Server{
		Addr:              address,
		Handler:           handler,
		ReadHeaderTimeout: 3 * time.Second,
		BaseContext: func(net.Listener) context.Context {
			return base
		},
	}
}

func (d *Daemon) serveHTTP(server *http.Server, listener net.Listener, plane string) {
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			d.appendLog("error", fmt.Sprintf("HTTP %s stopped: %v", plane, err))
		}
	}()
}

func (d *Daemon) Stop(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stop == nil {
		return d.stopErr
	}
	// Cancel active request contexts before Shutdown waits for in-flight
	// handlers. Otherwise an unbounded streaming request can prevent Stop (and
	// Wait, which uses a background shutdown context) from ever reaching cleanup.
	if d.runCancel != nil {
		d.runCancel()
	}
	if d.http != nil {
		if err := d.http.Shutdown(ctx); err != nil {
			_ = d.http.Close()
		}
	}
	if d.httpControl != nil {
		if err := d.httpControl.Shutdown(ctx); err != nil {
			_ = d.httpControl.Close()
		}
	}
	if d.httpCallback != nil {
		if err := d.httpCallback.Shutdown(ctx); err != nil {
			_ = d.httpCallback.Close()
		}
	}
	d.listeners.close()
	var ipcErr error
	if d.ipc != nil {
		ipcErr = d.ipc.Close()
	}
	cleanupErr := d.stop(ctx)
	if d.ipcLease != nil {
		ipcErr = errors.Join(ipcErr, d.ipcLease.close())
	}
	d.stop = nil
	d.runCancel = nil
	d.http = nil
	d.httpControl = nil
	d.httpCallback = nil
	d.callbackIngress = nil
	d.ipc = nil
	d.ipcLease = nil
	d.listeners = httpListeners{}
	d.addresses.Store(nil)
	d.authorizationMu.Lock()
	d.authorizations = nil
	d.authorizationMu.Unlock()
	d.stopErr = errors.Join(ipcErr, cleanupErr)
	return d.stopErr
}

func (d *Daemon) upsertTransformBinding(binding kernel.TransformBinding) error {
	if err := kernel.ValidateTransformBinding(binding); err != nil {
		return err
	}
	if d.kernel == nil {
		return fmt.Errorf("kernel is unavailable for transform binding validation")
	}
	d.transformBindingsMu.Lock()
	defer d.transformBindingsMu.Unlock()
	bindings, err := d.store.TransformBindings()
	if err != nil {
		return err
	}
	replaced := false
	for index := range bindings {
		if bindings[index].ID == binding.ID {
			bindings[index] = binding
			replaced = true
			break
		}
	}
	if !replaced {
		bindings = append(bindings, binding)
	}
	if err := d.kernel.ValidateTransformBindings(bindings); err != nil {
		return err
	}
	if err := d.store.UpsertTransformBinding(binding); err != nil {
		return err
	}
	if d.server != nil {
		_, reloadErr := d.server.Reload()
		return reloadErr
	}
	return nil
}

func (d *Daemon) deleteTransformBinding(id string) error {
	if d.kernel == nil {
		return fmt.Errorf("kernel is unavailable for transform binding validation")
	}
	d.transformBindingsMu.Lock()
	defer d.transformBindingsMu.Unlock()
	bindings, err := d.store.TransformBindings()
	if err != nil {
		return err
	}
	remaining := make([]kernel.TransformBinding, 0, len(bindings))
	found := false
	for _, binding := range bindings {
		if binding.ID == id {
			found = true
			continue
		}
		remaining = append(remaining, binding)
	}
	if !found {
		return fmt.Errorf("transform binding %q not found", id)
	}
	if err := d.kernel.ValidateTransformBindings(remaining); err != nil {
		return err
	}
	if err := d.store.DeleteTransformBinding(id); err != nil {
		return err
	}
	if d.server != nil {
		_, reloadErr := d.server.Reload()
		return reloadErr
	}
	return nil
}

func (d *Daemon) runtimeForBundle(bundle controlplane.ConfigBundle) (*provider.RuntimeRegistry, *kernel.StrategyCatalog, error) {
	runtimeRegistry, strategies, err := d.runtimeWithProviderDefinitions(bundle.ProviderDefinitions)
	if err != nil {
		return nil, nil, err
	}
	bindings, err := runtimeRegistry.BuildBindings()
	if err != nil {
		return nil, nil, err
	}
	catalog, err := runtimeRegistry.FreezeCatalog()
	if err != nil {
		return nil, nil, err
	}
	if _, err := d.networkAssignmentsForBundle(context.Background(), bundle, catalog); err != nil {
		return nil, nil, err
	}
	if err := controlplane.ValidateBundleRuntime(bundle, strategies, bindings); err != nil {
		return nil, nil, err
	}
	return runtimeRegistry, strategies, nil
}

func (d *Daemon) runtimeWithProviderDefinitions(extra []provider.ProviderDefinition) (*provider.RuntimeRegistry, *kernel.StrategyCatalog, error) {
	runtimeRegistry, err := provider.NewRuntimeRegistryWithModules(d.providerModules...)
	if err != nil {
		return nil, nil, err
	}
	if d.sessionCache != nil {
		if err := runtimeRegistry.ReplaceSessionStore(d.sessionCache); err != nil {
			return nil, nil, err
		}
	}
	if d.config.ProviderManifestDir != "" {
		if err := runtimeRegistry.LoadDefinitionDir(d.config.ProviderManifestDir); err != nil {
			return nil, nil, fmt.Errorf("load provider manifests for config validation: %w", err)
		}
	}
	stored, err := d.store.ProviderDefinitions()
	if err != nil {
		return nil, nil, err
	}
	definitions := append(stored, extra...)
	for _, definition := range definitions {
		if err := runtimeRegistry.RegisterDefinitionIfAbsent(definition); err != nil {
			return nil, nil, fmt.Errorf("provider definition %q: %w", definition.ID, err)
		}
	}
	if _, err := runtimeRegistry.BuildBindings(); err != nil {
		return nil, nil, err
	}
	extensionSnapshot, err := runtimeRegistry.FreezeCatalog()
	if err != nil {
		return nil, nil, err
	}
	strategies, err := kernel.NewStrategyCatalog(extensionSnapshot)
	if err != nil {
		return nil, nil, err
	}
	return runtimeRegistry, strategies, nil
}

func (d *Daemon) applyProviderDefaults(input *store.CreateProviderNodeInput) error {
	if input.DefinitionID == "" {
		input.DefinitionID = store.DefaultDefinitionForProtocol(input.Protocol)
	}
	if input.DefinitionContractVersion == 0 {
		input.DefinitionContractVersion = 1
	}
	definitionRef := provider.ProviderDefinitionRef(input.DefinitionID, input.DefinitionContractVersion)
	if input.AuthMode == "" {
		input.AuthMode = d.providerAuthModes[definitionRef]
	}
	if input.AuthMode == "" || d.authFlowID(definitionRef, input.AuthMode) == "" {
		return fmt.Errorf("provider definition %q does not declare default credential type %q", input.DefinitionID, input.AuthMode)
	}
	protocol, err := d.definitionProtocol(definitionRef, input.Protocol)
	if err != nil {
		return err
	}
	input.Protocol = protocol
	return nil
}

// definitionProtocol settles which wire protocol a provider uses. The
// definition decides; a caller only has to choose when it offers several.
func (d *Daemon) definitionProtocol(definition extensions.Ref, requested string) (string, error) {
	offered := provider.InferenceProtocols(d.providerBindings, definition)
	if requested == "" && len(offered) == 1 {
		return string(offered[0]), nil
	}
	if len(offered) == 0 || slices.Contains(offered, kernel.Protocol(requested)) {
		return requested, nil
	}
	if requested == "" {
		return "", control.Fail(control.CodeInvalidParams, fmt.Sprintf("provider definition %q offers several protocols, choose one of %v", definition.ID, offered))
	}
	return "", control.Fail(control.CodeInvalidParams, fmt.Sprintf("provider definition %q does not speak %q, it offers %v", definition.ID, requested, offered))
}

func (d *Daemon) authFlowID(definitionRef extensions.Ref, credentialType string) string {
	return d.providerAuthFlowIDs[definitionRef][credentialType]
}

func (d *Daemon) validateConnectionSecret(ctx context.Context, providerNodeID, credentialType, secret string) error {
	node, err := d.store.ProviderNode(providerNodeID)
	if err != nil {
		return fmt.Errorf("provider node: %w", err)
	}
	if node.ID == "" {
		return fmt.Errorf("provider node %q not found", providerNodeID)
	}
	flowID := d.authFlowID(node.DefinitionRef(), credentialType)
	flow, ok := d.authFlows[flowID]
	if flowID == "" || !ok {
		return fmt.Errorf("provider definition %q does not declare credential type %q", node.DefinitionID, credentialType)
	}
	if credentialType == "none" && secret != "" {
		return fmt.Errorf("credential type none does not accept credential secret")
	}
	if strings.TrimSpace(secret) == "" {
		_, actionAuthorization := flow.(provider.AuthorizationFlow)
		if actionAuthorization {
			return nil
		}
	}
	_, err = flow.Resolve(ctx, provider.AuthInput{Type: credentialType, Secret: secret})
	if err != nil {
		return fmt.Errorf("validate connection credential: %w", err)
	}
	return nil
}

func (d *Daemon) validatePrefix(prefix, definitionID, protocol string) error {
	registry := provider.NewPrefixRegistry()
	items, err := d.store.ProviderNodes()
	if err != nil {
		return err
	}
	for _, item := range items {
		if err := registry.AddNode(item.Prefix, item.DefinitionID); err != nil {
			return err
		}
	}
	if definitionID == "" {
		definitionID = store.DefaultDefinitionForProtocol(protocol)
	}
	return prefixConflict(registry.AddNode(prefix, definitionID))
}

func (d *Daemon) validatePrefixUpdate(id, prefix, definitionID string) error {
	registry := provider.NewPrefixRegistry()
	items, err := d.store.ProviderNodes()
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.ID == id {
			if definitionID == "" {
				definitionID = item.DefinitionID
			}
			continue
		}
		if err := registry.AddNode(item.Prefix, item.DefinitionID); err != nil {
			return err
		}
	}
	if definitionID == "" {
		definitionID = "openai-compatible-chat"
	}
	return prefixConflict(registry.AddNode(prefix, definitionID))
}

func prefixConflict(err error) error {
	if err == nil {
		return nil
	}
	return control.Fail(control.CodeConflict, err.Error())
}

func DefaultConfig() (Config, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return Config{}, err
	}
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return Config{}, err
	}
	return Config{DBPath: filepath.Join(configDir, "gobroom", "gobroom.db"), RuntimeSpoolPath: filepath.Join(configDir, "gobroom", "runtime-spool.json"), IPCPath: control.DefaultSocketPath(), HTTPEnabled: true, HTTPAddr: defaultHTTPAddr, HTTPControl: false, HTTPControlAddr: defaultHTTPControlAddr, ProviderManifestDir: filepath.Join(configDir, "gobroom", "providers"), ArtifactStoreDir: filepath.Join(cacheDir, "gobroom", "artifacts"), UsageDrainTimeout: defaultUsageDrainTimeout}, nil
}

func (d *Daemon) UptimeHint() time.Duration { return 0 }

func parseTime(value string) time.Time {
	if value == "" {
		return time.Time{}
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}
	}
	return parsed
}

func formatTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339Nano)
}

func healthStatus(state runtimehealth.RouteHealth) string {
	if state.Invalid {
		return "invalid"
	}
	if !state.CooldownUntil.IsZero() && state.CooldownUntil.After(time.Now()) {
		return "cooldown"
	}
	return "available"
}
