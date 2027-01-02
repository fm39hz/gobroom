package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fm39hz/gobroom/internal/artifacts"
	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/controlplane"
	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/ingress"
	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/normalize"
	"github.com/fm39hz/gobroom/internal/operations"
	"github.com/fm39hz/gobroom/internal/provider"
	"github.com/fm39hz/gobroom/internal/sessionpersistence"
	"github.com/fm39hz/gobroom/internal/store"
	"github.com/fm39hz/gobroom/internal/usage"
	"github.com/go-chi/chi/v5"
)

type Server struct {
	store                      *store.Store
	artifactStore              *artifacts.Store
	control                    *controlplane.Manager
	controlErr                 error
	started                    time.Time
	executor                   func(context.Context, normalize.Request, http.ResponseWriter) error
	reloadHook                 func(kernel.Snapshot) (kernel.Snapshot, error)
	reloadMu                   sync.Mutex
	hasReloadHook              atomic.Bool
	servingSnapshot            atomic.Pointer[kernel.Snapshot]
	lastReload                 atomic.Pointer[ReloadResult]
	dataPlaneToken             string
	ingress                    map[string]OperationIngress
	providerCatalog            []provider.DefinitionMetadata
	extensionCatalog           extensions.CatalogView
	operations                 *operations.Snapshot
	accessLogger               func(AccessLogRecord)
	usagePersistenceObserver   func() usage.Status
	sessionPersistenceObserver func() sessionpersistence.Status
}

func (s *Server) SetArtifactStore(bodyStore *artifacts.Store) {
	s.artifactStore = bodyStore
}

type AccessLogRecord struct {
	At         time.Time           `json:"at"`
	RequestID  string              `json:"requestId"`
	Method     string              `json:"method"`
	Path       string              `json:"path"`
	Status     int                 `json:"status"`
	DurationMS int64               `json:"durationMs"`
	Bytes      int64               `json:"bytes"`
	Model      string              `json:"model,omitempty"`
	Operation  normalize.Operation `json:"operation,omitempty"`
	// Error explains a failure, including one after the answer had started.
	Error     string `json:"error,omitempty"`
	Cancelled bool   `json:"cancelled,omitempty"`
}

type ReloadResult = control.ReloadResult

type accessLogContextKey struct{}

type accessLogState struct {
	requestID string
	model     string
	operation normalize.Operation

	failure string   // why the request failed
	routes  string   // the last failure a tried route reported
	skipped []string // why routes were not tried
}

const maxSkippedRoutes = 8

func accessState(ctx context.Context) *accessLogState {
	state, _ := ctx.Value(accessLogContextKey{}).(*accessLogState)
	return state
}

// RequestSummary identifies the data-plane request behind ctx, if there is one.
func RequestSummary(ctx context.Context) (requestID, model string, operation normalize.Operation) {
	if state := accessState(ctx); state != nil {
		return state.requestID, state.model, state.operation
	}
	return "", "", ""
}

// NoteRouteFailure lets the access record of ctx's request explain itself.
func NoteRouteFailure(ctx context.Context, route, reason string, skipped bool) {
	state := accessState(ctx)
	if state == nil {
		return
	}
	entry := route + ": " + reason
	if !skipped {
		state.routes = entry
	} else if len(state.skipped) < maxSkippedRoutes && !slices.Contains(state.skipped, entry) {
		state.skipped = append(state.skipped, entry)
	}
}

func (state *accessLogState) fail(err error) {
	switch {
	case state == nil:
	case state.routes != "":
		state.failure = state.routes
	case len(state.skipped) > 0:
		state.failure = kernel.FailureText(err) + " (" + strings.Join(state.skipped, "; ") + ")"
	default:
		state.failure = kernel.FailureText(err)
	}
}

type HandlerOptions struct {
	ControlPlane bool
	DataPlane    bool
}

func NewServer(s *store.Store) *Server {
	return NewServerWithRuntimeBindings(s, nil)
}

func NewServerWithRuntimeBindings(s *store.Store, bindings map[string]provider.RuntimeBinding, strategies ...*kernel.StrategyCatalog) *Server {
	manager, err := controlplane.NewManagerWithRuntimeBindings(s, bindings, strategies...)
	operationSnapshot, _ := operations.BuiltinSnapshot()
	server := &Server{store: s, control: manager, controlErr: err, started: time.Now(), ingress: map[string]OperationIngress{}, operations: operationSnapshot}
	if manager != nil {
		initial := manager.Snapshot()
		server.servingSnapshot.Store(&initial)
	}
	_ = server.RegisterOperationIngress(JSONOperationIngress{CodecID: "openai-chat-ingress", IngressContractVersion: 1, Operation: string(normalize.OperationChatGenerate), OperationContractVersion: 1, Endpoints: []IngressRoute{{Method: http.MethodPost, Path: "/v1/chat/completions"}}})
	_ = server.RegisterOperationIngress(JSONOperationIngress{CodecID: "openai-responses-ingress", IngressContractVersion: 1, Operation: string(normalize.OperationChatGenerate), OperationContractVersion: 1, Endpoints: []IngressRoute{{Method: http.MethodPost, Path: "/v1/responses"}}})
	_ = server.RegisterOperationIngress(JSONOperationIngress{CodecID: "anthropic-messages-ingress", IngressContractVersion: 1, Operation: string(normalize.OperationChatGenerate), OperationContractVersion: 1, Endpoints: []IngressRoute{{Method: http.MethodPost, Path: "/v1/messages"}}, FailureEncoding: ingress.AnthropicFailureEncoder{}})
	return server
}

// RegisterOperationIngress adds one exact client endpoint during daemon
// wiring. All registered operations use the same authentication, normalization
// handoff, kernel executor and error boundary.
func (s *Server) RegisterOperationIngress(codec OperationIngress) error {
	if err := validateOperationIngress(codec); err != nil {
		return err
	}
	if s.operations == nil {
		return fmt.Errorf("operation catalog is unavailable")
	}
	if _, ok := s.operations.Resolve(codec.OperationRef()); !ok {
		return fmt.Errorf("operation %q contract %d is not registered", codec.OperationRef().ID, codec.OperationRef().ContractVersion)
	}
	if multipartCodec, ok := codec.(MultipartOperationIngress); ok {
		if err := validateMultipartOperationBindings(multipartCodec, s.operations); err != nil {
			return err
		}
	}
	if s.ingress == nil {
		s.ingress = map[string]OperationIngress{}
	}
	for _, route := range codec.Routes() {
		key := strings.ToUpper(strings.TrimSpace(route.Method)) + " " + route.Path
		if key == "GET /v1/models" {
			return fmt.Errorf("operation ingress route %q is reserved", key)
		}
		if previous, exists := s.ingress[key]; exists {
			return fmt.Errorf("operation ingress route %q is already registered by %q", key, previous.ID())
		}
	}
	for _, route := range codec.Routes() {
		key := strings.ToUpper(strings.TrimSpace(route.Method)) + " " + route.Path
		s.ingress[key] = codec
	}
	return nil
}

func (s *Server) SetOperationSnapshot(snapshot *operations.Snapshot) error {
	if s == nil || snapshot == nil {
		return fmt.Errorf("server and operation snapshot are required")
	}
	for _, codec := range s.ingress {
		if _, ok := snapshot.Resolve(codec.OperationRef()); !ok {
			return fmt.Errorf("ingress codec %q references missing operation %s", codec.ID(), codec.OperationRef().Key())
		}
		if multipartCodec, ok := codec.(MultipartOperationIngress); ok {
			if err := validateMultipartOperationBindings(multipartCodec, snapshot); err != nil {
				return err
			}
		}
	}
	s.operations = snapshot
	return nil
}

func (s *Server) Handler() http.Handler {
	return s.HandlerWithOptions(HandlerOptions{ControlPlane: true, DataPlane: true})
}

func (s *Server) HandlerWithOptions(options HandlerOptions) http.Handler {
	r := chi.NewRouter()
	if options.ControlPlane {
		r.Get("/api/status", s.status)
		r.Get("/api/kernel/resolve", s.resolve)
		r.Get("/api/provider-definitions", s.providerDefinitions)
		r.Get("/api/extensions", s.extensions)
		r.HandleFunc("/api/models", s.models)
	}
	if options.DataPlane {
		r.Get("/v1/models", s.dataPlane(s.models, nil))
		routes := make([]string, 0, len(s.ingress))
		for route := range s.ingress {
			routes = append(routes, route)
		}
		sort.Strings(routes)
		for _, route := range routes {
			parts := strings.SplitN(route, " ", 2)
			method, path, codec := parts[0], parts[1], s.ingress[route]
			r.Method(method, path, s.dataPlane(s.operationHandler(codec), codec))
		}
	}
	return logging(r, s.accessLogger)
}

func (s *Server) SetAccessLogger(logger func(AccessLogRecord)) {
	if s != nil {
		s.accessLogger = logger
	}
}

// SetUsagePersistenceObserver installs the usage persistence status snapshot
// source during server initialization, before the server begins handling
// requests.
func (s *Server) SetUsagePersistenceObserver(observer func() usage.Status) {
	if s != nil {
		s.usagePersistenceObserver = observer
	}
}

// SetSessionPersistenceObserver is initialization-only, like the usage observer.
func (s *Server) SetSessionPersistenceObserver(observer func() sessionpersistence.Status) {
	if s != nil {
		s.sessionPersistenceObserver = observer
	}
}

// SetProviderDefinitionCatalog installs the secret-free setup metadata shared
// by HTTP and IPC control clients.
func (s *Server) SetProviderDefinitionCatalog(catalog []provider.DefinitionMetadata) {
	if s == nil {
		return
	}
	s.providerCatalog = append([]provider.DefinitionMetadata(nil), catalog...)
}

func (s *Server) providerDefinitions(w http.ResponseWriter, _ *http.Request) {
	control.WriteHTTPResult(w, http.StatusOK, map[string]any{"definitions": s.providerCatalog})
}

func (s *Server) SetExtensionCatalog(catalog extensions.CatalogView) {
	if s != nil {
		s.extensionCatalog = catalog
	}
}

func (s *Server) extensions(w http.ResponseWriter, _ *http.Request) {
	control.WriteHTTPResult(w, http.StatusOK, s.extensionCatalog)
}

func (s *Server) SetDataPlaneToken(token string) { s.dataPlaneToken = token }
func (s *Server) dataPlane(next http.HandlerFunc, codec OperationIngress) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.dataPlaneToken != "" && r.Header.Get("Authorization") != "Bearer "+s.dataPlaneToken {
			if codec == nil {
				control.WriteHTTPResult(w, http.StatusUnauthorized, map[string]any{"error": map[string]string{"message": "data plane authentication required"}})
			} else {
				s.renderClientFailure(w, r, codec, "", http.StatusUnauthorized, kernel.ClientFailure{Code: "authentication_required", Type: "authentication_error", Message: "data plane authentication required"}, nil, kernel.EffectNotDispatched)
			}
			return
		}
		next(w, r)
	}
}

func (s *Server) Status() control.Status {
	controlVersion := uint64(0)
	if s.control != nil {
		controlVersion = s.control.Version()
	}
	servingVersion := s.dataPlaneSnapshot().Version
	if !s.hasReloadHook.Load() {
		servingVersion = controlVersion
	}
	status := "ok"
	if s.control == nil || s.controlErr != nil || controlVersion != servingVersion {
		status = "degraded"
	}
	result := control.Status{Name: "gobroomd", Status: status, ControlSnapshotVersion: controlVersion, ServingSnapshotVersion: servingVersion, Runtime: readRuntimeStatus()}
	if s.usagePersistenceObserver != nil {
		usageStatus := s.usagePersistenceObserver()
		result.UsagePersistence = &usageStatus
		if usageStatus.Failed > 0 || usageStatus.Abandoned > 0 || usageStatus.QueueDropped > 0 {
			result.Status = "degraded"
		}
	}
	if s.sessionPersistenceObserver != nil {
		sessionStatus := s.sessionPersistenceObserver()
		result.SessionPersistence = &sessionStatus
		if sessionStatus.Faulted() {
			result.Status = "degraded"
		}
	}
	if last := s.lastReload.Load(); last != nil {
		result.LastReload = last
		if last.FailureStage != "" {
			result.Status = "degraded"
		}
	}
	return result
}
func (s *Server) Control() *controlplane.Manager { return s.control }
func (s *Server) InitializationError() error {
	if s == nil {
		return fmt.Errorf("API server is nil")
	}
	return s.controlErr
}
func (s *Server) SetExecutor(executor func(context.Context, normalize.Request, http.ResponseWriter) error) {
	s.executor = executor
}
func (s *Server) SetReloadHook(hook func(kernel.Snapshot) (kernel.Snapshot, error)) {
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()
	s.reloadHook = hook
	s.hasReloadHook.Store(hook != nil)
}
func (s *Server) Reload() (ReloadResult, error) {
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()
	var result ReloadResult
	if s.control == nil {
		err := fmt.Errorf("control plane unavailable")
		result.FailureStage = "control_reload"
		s.lastReload.Store(&result)
		return result, err
	}
	controlResult, err := s.control.Reload()
	result.Control = controlResult
	result.ServingVersion = s.dataPlaneSnapshot().Version
	if controlResult.Published {
		if s.reloadHook != nil {
			actual, hookErr := s.reloadHook(s.control.Snapshot())
			result.ServingVersion = actual.Version
			s.servingSnapshot.Store(&actual)
			result.ServingPublished = actual.Version == controlResult.Version
			if hookErr != nil {
				result.FailureStage = "serve_publish"
				err = errors.Join(err, hookErr)
			}
			if hookErr == nil && actual.Version != controlResult.Version {
				result.FailureStage = "serve_publish"
				err = errors.Join(err, fmt.Errorf("serving version %d does not match control version %d", actual.Version, controlResult.Version))
			}
		} else {
			result.ServingVersion = controlResult.Version
			actual := s.control.Snapshot()
			s.servingSnapshot.Store(&actual)
			result.ServingPublished = true
		}
	}
	if result.FailureStage == "" && err != nil {
		result.FailureStage = controlResult.FailureStage
	}
	if err != nil && result.FailureStage == "" {
		result.FailureStage = "reload"
	}
	s.lastReload.Store(&result)
	return result, err
}

// Model discovery must describe the serving publication, not an unapplied
// control candidate. Standalone servers serve their control snapshot directly.
func (s *Server) dataPlaneSnapshot() kernel.Snapshot {
	if !s.hasReloadHook.Load() && s.control != nil {
		return s.control.Snapshot()
	}
	if snapshot := s.servingSnapshot.Load(); snapshot != nil {
		return *snapshot
	}
	return kernel.Snapshot{}
}

func (s *Server) status(w http.ResponseWriter, _ *http.Request) {
	status := s.Status()
	uptime := int(time.Since(s.started).Seconds())
	status.UptimeSeconds = &uptime
	control.WriteHTTPResult(w, http.StatusOK, status)
}

func (s *Server) resolve(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("model")
	if name == "" {
		control.WriteHTTPError(w, control.Fail(control.CodeInvalidParams, "model is required"))
		return
	}
	if s.control == nil {
		control.WriteHTTPError(w, control.Fail(control.CodeUnavailable, "control plane unavailable"))
		return
	}
	resolved, err := s.control.Resolve(name)
	if err != nil {
		control.WriteHTTPError(w, control.Fail(control.CodeNotFound, err.Error()))
		return
	}
	control.WriteHTTPResult(w, http.StatusOK, resolved)
}

func (s *Server) models(w http.ResponseWriter, _ *http.Request) {
	public := map[string]kernel.PublicModel{}
	if s.control != nil {
		public = s.dataPlaneSnapshot().PublicModels
	}
	names := make([]string, 0, len(public))
	for name := range public {
		names = append(names, name)
	}
	sort.Strings(names)
	data := make([]map[string]any, 0, len(names))
	for _, name := range names {
		item := public[name]
		data = append(data, map[string]any{"id": item.Name, "object": "model", "created": 0, "owned_by": item.OwnedBy, "gobroom_target": item.TargetRef})
	}
	control.WriteHTTPResult(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

const maxIngressBodyBytes = ingress.MaxRequestBodyBytes

func (s *Server) operationHandler(codec OperationIngress) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxIngressBodyBytes)
		if s.artifactStore != nil {
			r = r.WithContext(artifacts.WithStore(r.Context(), s.artifactStore))
		}
		request, err := codec.Decode(r)
		if err != nil {
			status := http.StatusBadRequest
			var maxBytesError *http.MaxBytesError
			if errors.As(err, &maxBytesError) || errors.Is(err, artifacts.ErrBodyTooLarge) {
				status = http.StatusRequestEntityTooLarge
			} else if errors.Is(err, ErrArtifactIngressUnavailable) || errors.Is(err, artifacts.ErrStoreFull) || errors.Is(err, artifacts.ErrClosed) {
				status = http.StatusServiceUnavailable
			}
			fallback := kernel.ClientFailure{Code: kernel.ClientFailureInvalidRequest, Type: "invalid_request_error", Message: "request could not be decoded"}
			if status == http.StatusRequestEntityTooLarge {
				fallback.Message = "request body exceeds the allowed limit"
			}
			if status == http.StatusServiceUnavailable {
				fallback = kernel.ClientFailure{Code: "service_unavailable", Type: "server_error", Message: "request input resources are unavailable"}
			}
			s.renderClientFailure(w, r, codec, "", status, fallback, err, kernel.EffectNotDispatched)
			return
		}
		if request.Operation == "" {
			s.renderClientFailure(w, r, codec, "", http.StatusBadRequest, kernel.ClientFailure{Code: kernel.ClientFailureInvalidRequest, Type: "invalid_request_error", Message: "ingress codec returned no semantic operation"}, nil, kernel.EffectNotDispatched)
			return
		}
		operationRef := codec.OperationRef()
		if string(request.Operation) != operationRef.ID || request.OperationContractVersion != operationRef.ContractVersion {
			s.renderClientFailure(w, r, codec, "", http.StatusBadRequest, kernel.ClientFailure{Code: kernel.ClientFailureInvalidRequest, Type: "invalid_request_error", Message: "ingress codec returned a different operation contract than declared"}, nil, kernel.EffectNotDispatched)
			return
		}
		if state := accessState(r.Context()); state != nil {
			state.model = safeAccessValue(request.Model, 128)
			state.operation = request.Operation
		}
		defer releaseRequestArtifacts(s.artifactStore, request.Artifacts)
		s.executeNormalized(w, r, request, codec)
	}
}

func releaseRequestArtifacts(bodyStore *artifacts.Store, references []extensions.ArtifactRef) {
	if bodyStore == nil {
		return
	}
	for _, artifact := range references {
		if artifact.Body != nil {
			_ = bodyStore.Release(artifact.Owner, *artifact.Body)
		}
	}
}

func (s *Server) executeNormalized(w http.ResponseWriter, r *http.Request, request normalize.Request, codec OperationIngress) {
	requestModel := request.Model
	if s.executor != nil {
		hostHeaders := w.Header().Clone()
		tracked := &trackingWriter{ResponseWriter: w}
		err := s.executor(r.Context(), request, tracked)
		if err != nil {
			accessState(r.Context()).fail(err)
		}
		if err != nil && !tracked.committed {
			// Begin may stage upstream headers before decoding fails. Restore
			// only the host's pre-execution headers, including correlation,
			// before writing either a safe failure or an empty fail-closed 500.
			clear(w.Header())
			for name, values := range hostHeaders {
				w.Header()[name] = values
			}
			s.renderClientFailure(w, r, codec, requestModel, executionFailureStatus(err), kernel.ClientFailure{Code: kernel.ClientFailureUpstream, Type: "upstream_error", Message: "upstream request failed"}, err, executionFailureEffect(err))
		}
		return
	}
	if s.control != nil {
		if item, ok := s.dataPlaneSnapshot().PublicModels[requestModel]; ok {
			s.renderClientFailure(w, r, codec, item.Name, http.StatusNotImplemented, kernel.ClientFailure{Code: kernel.ClientFailureUpstream, Type: "server_error", Message: "model is exposed; provider execution is not configured"}, nil, kernel.EffectNotDispatched)
			return
		}
	}
	s.renderClientFailure(w, r, codec, requestModel, http.StatusNotFound, kernel.ClientFailure{Code: kernel.ClientFailureModelUnavailable, Type: "invalid_request_error", Message: "model is not published"}, nil, kernel.EffectNotDispatched)
}

type trackingWriter struct {
	http.ResponseWriter
	committed bool
}

func (w *trackingWriter) WriteHeader(status int) {
	w.committed = true
	w.ResponseWriter.WriteHeader(status)
}

func (w *trackingWriter) Write(data []byte) (int, error) {
	if !w.committed {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(data)
}

func (w *trackingWriter) Flush() {
	_ = w.FlushError()
}

func (w *trackingWriter) FlushError() error {
	w.committed = true
	return http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *trackingWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func logging(next http.Handler, sink func(AccessLogRecord)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/v1/") {
			next.ServeHTTP(w, r)
			return
		}
		started := time.Now()
		state := &accessLogState{requestID: safeRequestID(r.Header.Get("X-Request-ID"))}
		ctx := context.WithValue(r.Context(), accessLogContextKey{}, state)
		r = r.WithContext(ctx)
		w.Header().Set("X-Request-ID", state.requestID)
		tracked := &accessLogResponseWriter{ResponseWriter: w}
		next.ServeHTTP(tracked, r)
		if tracked.status == 0 {
			tracked.status = http.StatusOK
		}
		if sink != nil {
			sink(AccessLogRecord{
				At: time.Now(), RequestID: state.requestID, Method: r.Method, Path: safeAccessValue(r.URL.Path, 256),
				Status: tracked.status, DurationMS: time.Since(started).Milliseconds(), Bytes: tracked.bytes,
				Model: state.model, Operation: state.operation,
				Error: state.failure, Cancelled: state.failure != "" && r.Context().Err() != nil,
			})
		}
	})
}

func safeAccessValue(value string, maxRunes int) string {
	var result strings.Builder
	count := 0
	for _, r := range value {
		if count >= maxRunes {
			break
		}
		if r < 0x20 || r == 0x7f {
			r = '?'
		}
		result.WriteRune(r)
		count++
	}
	return result.String()
}

func safeRequestID(value string) string {
	if value != "" && len(value) <= 64 {
		valid := true
		for _, r := range value {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' || r == ':') {
				valid = false
				break
			}
		}
		if valid {
			return value
		}
	}
	var random [12]byte
	if _, err := rand.Read(random[:]); err == nil {
		return hex.EncodeToString(random[:])
	}
	return fmt.Sprintf("req-%x", time.Now().UnixNano())
}

type accessLogResponseWriter struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (w *accessLogResponseWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *accessLogResponseWriter) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	n, err := w.ResponseWriter.Write(data)
	w.bytes += int64(n)
	return n, err
}

func (w *accessLogResponseWriter) Flush() {
	_ = w.FlushError()
}

func (w *accessLogResponseWriter) FlushError() error {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *accessLogResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
