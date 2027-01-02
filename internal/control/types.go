package control

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/fm39hz/gobroom/internal/access"
	"github.com/fm39hz/gobroom/internal/controlplane"
	"github.com/fm39hz/gobroom/internal/discovery"
	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/netpolicy"
	"github.com/fm39hz/gobroom/internal/normalize"
	"github.com/fm39hz/gobroom/internal/provider"
	"github.com/fm39hz/gobroom/internal/quota"
	"github.com/fm39hz/gobroom/internal/ranking"
	"github.com/fm39hz/gobroom/internal/runtime"
	"github.com/fm39hz/gobroom/internal/sessionpersistence"
	"github.com/fm39hz/gobroom/internal/store"
	"github.com/fm39hz/gobroom/internal/usage"
)

const (
	AccessFree    = access.Free
	AccessPlan    = access.Plan
	AccessMetered = access.Metered
	AccessUnknown = access.Unknown
	AccessLocked  = access.Locked
)

// Resources owned by another package.
type (
	Provider            = store.ProviderNode
	CreateProviderInput = store.CreateProviderNodeInput
	UpdateProviderInput = store.UpdateProviderNodeInput
	ProviderDefinition  = provider.DefinitionMetadata
	AuthMode            = provider.AuthModeMetadata
	SetupField          = provider.SetupField
	ProviderOperation   = provider.OperationMetadata

	Connection            = store.ConnectionRecord
	CreateConnectionInput = store.CreateConnectionInput
	UpdateConnectionInput = store.UpdateConnectionInput
	ConnectionTestResult  = discovery.ConnectionTestResult
	InferenceTestResult   = discovery.InferenceTestResult
	OperationProbeInput   = discovery.OperationProbeInput
	OperationTestResult   = discovery.OperationTestResult
	ModelsPreview         = discovery.ConnectionModelsPreview
	RefreshResult         = discovery.Result

	Model                   = store.Model
	UpsertCatalogModelInput = store.UpsertCatalogModelInput
	DiscoveredRoute         = store.DiscoveredRoute
	ConnectionModelEvidence = store.ConnectionModelEvidence
	RouteReference          = store.RouteReference
	ModelReference          = store.ModelReference
	ModelReferenceKind      = store.ModelReferenceKind
	SourceFidelity          = kernel.SourceFidelity
	Evidence                = kernel.Evidence
	StrategySpec            = store.StrategySpec
	PhysicalModel           = store.PhysicalModel
	ComboModel              = store.ComboModel
	PhysicalReconcileResult = store.PhysicalReconcileResult
	ModelStandings          = ranking.View
	ModelAccess             = access.Summary
	AccessClass             = access.Class
	AccessPrice             = access.Price
	ModelStanding           = ranking.Standing
	NeedResult              = ranking.NeedResult
	RankingNeed             = ranking.Need
	RankingBoard            = ranking.Board
	RankingEvidence         = ranking.Evidence
	PhysicalSplitPreview    = store.PhysicalSplitPreviewInput
	PhysicalSplitDraft      = store.PhysicalSplitDraft
	PhysicalSplitResult     = store.PhysicalSplitResult
	PhysicalIdentity        = kernel.PhysicalIdentity
	ProfileProjection       = kernel.ProfileProjection
	CapabilityProfile       = kernel.CapabilityProfile
	Capability              = kernel.Capability
	SupportState            = kernel.SupportState
	TokenLimits             = kernel.TokenLimits
	ThinkingIntent          = normalize.ThinkingIntent
	LossPolicy              = kernel.LossPolicy
	LossPolicyCeiling       = kernel.LossPolicyCeiling
	StrategyDefinition      = kernel.StrategyDefinition
	ResolvedModel           = kernel.ResolvedModel
	RouteExplanation        = runtime.RouteExplanation

	TransformBinding     = kernel.TransformBinding
	TransformScope       = kernel.TransformScope
	TransformScopeKind   = kernel.TransformScopeKind
	TransformFailureMode = kernel.TransformFailureMode

	RouteHealth              = runtime.RouteHealth
	RouteHealthView          = runtime.RouteHealthView
	RouteState               = runtime.RouteState
	PersistenceStatus        = runtime.PersistenceSpoolStatus
	QuotaSnapshot            = quota.Snapshot
	QuotaIdentity            = quota.Identity
	UsageRecord              = store.UsageRecord
	UsageSummary             = store.UsageSummary
	UsageDetailOptions       = usage.DetailOptions
	UsageDetailRecord        = store.UsageDetailRecord
	UsageIssue               = kernel.UsageIssue
	CompatibilityPlanSummary = kernel.CompatibilityPlanSummary
	LossRecord               = kernel.LossRecord

	NetworkConfig      = netpolicy.Config
	NetworkProfile     = netpolicy.Profile
	QuotaGroup         = netpolicy.QuotaGroup
	QuotaGroupView     = netpolicy.QuotaGroupView
	QuotaGroupsView    = netpolicy.QuotaGroupsView
	QuotaGroupMutation = netpolicy.QuotaGroupMutation
	QuotaGroupDelete   = netpolicy.QuotaGroupDelete

	ConfigBundle = controlplane.ConfigBundle
	BundleDiff   = controlplane.BundleDiff

	CredentialTransition         = store.CredentialTransition
	AuthorizationAction          = provider.AuthorizationAction
	CredentialActivationProgress = store.CredentialActivationProgress
	AuthorizationCallbackMode    = provider.AuthorizationCallbackMode
)

const (
	ModelCatalogProviderRegistry = provider.ModelCatalogProviderRegistry
	MaxAuthorizationStateBytes   = provider.MaxAuthorizationStateBytes
	AuthorizationInput           = provider.AuthorizationInput

	RequestTransformKind     = kernel.RequestTransformKind
	ResponseTransformKind    = kernel.ResponseTransformKind
	TransformFailClosed      = kernel.TransformFailClosed
	TransformSafeFailOpen    = kernel.TransformSafeFailOpen
	TransformScopeDaemon     = kernel.TransformScopeDaemon
	TransformScopeModel      = kernel.TransformScopeModel
	TransformScopeRoute      = kernel.TransformScopeRoute
	TransformScopeProvider   = kernel.TransformScopeProvider
	TransformScopeConnection = kernel.TransformScopeConnection

	NetworkTransportKind  = netpolicy.NetworkTransportKind
	OperationChatGenerate = normalize.OperationChatGenerate
	CapabilityReasoning   = kernel.CapabilityReasoning
)

// Knowledge a frontend needs before it asks the daemon anything.
var (
	// ProviderPreset suggests form values for a well-known provider.
	ProviderPreset = provider.ProfileFor
	// BuiltinStrategies validates options of the strategies every daemon has.
	BuiltinStrategies = kernel.NewBuiltinStrategyCatalog
)

// DefaultSocketPath is where a daemon listens unless configured otherwise.
func DefaultSocketPath() string {
	directory := os.Getenv("XDG_RUNTIME_DIR")
	if directory == "" {
		directory = filepath.Join(os.TempDir(), "gobroom")
	}
	return filepath.Join(directory, "gobroom.sock")
}

// StrategyRef names a built-in model strategy contract.
func StrategyRef(id string, version uint64) extensions.Ref { return kernel.StrategyRef(id, version) }

// Inputs.
type (
	None     struct{}
	IDParams struct {
		ID string `json:"id"`
	}
	// ModelKey accepts either the stable ID or the name of a model.
	ModelKey struct {
		ID   string `json:"id,omitempty"`
		Name string `json:"name,omitempty"`
	}
	ConnectionKey struct {
		ConnectionID string `json:"connectionId"`
	}
	ConnectionFilter struct {
		NodeID string `json:"nodeId,omitempty"`
	}
	DiscoveredFilter struct {
		ProviderNodeID string `json:"providerNodeId,omitempty"`
	}
	LimitParams struct {
		Limit *int `json:"limit,omitempty"`
	}
	InferenceTestInput struct {
		ConnectionID string `json:"connectionId"`
		ModelID      string `json:"modelId"`
	}
	RefreshModelsInput struct {
		NodeID       string `json:"nodeId"`
		ConnectionID string `json:"connectionId,omitempty"`
		// Nil imports everything; an empty selection imports nothing.
		ModelIDs         []string `json:"modelIds,omitzero"`
		EntitlementsOnly bool     `json:"entitlementsOnly,omitempty"`
		Reconcile        bool     `json:"reconcile,omitempty"`
	}
	CapabilityAssertion struct {
		ID         string       `json:"id"`
		Capability string       `json:"capability"`
		State      SupportState `json:"state"`
	}
	ResolveParams struct {
		Model string `json:"model"`
	}
	// ExplainInput asks why routes are chosen or skipped. Request is an optional
	// client body to preflight against RequestPath.
	ExplainInput struct {
		Model                string          `json:"model"`
		ModelID              string          `json:"modelId,omitempty"`
		RequestClass         string          `json:"requestClass,omitempty"`
		SessionID            string          `json:"sessionId,omitempty"`
		Request              json.RawMessage `json:"request,omitempty"`
		RequestPath          string          `json:"requestPath,omitempty"`
		MinimumContextTokens *int64          `json:"minimumContextTokens,omitempty"`
		RequireExactEffort   *bool           `json:"requireExactEffort,omitempty"`
	}
	PruneParams struct {
		Before string `json:"before"` // RFC3339
	}
	UsageDetailRequest struct {
		ID int64 `json:"id"`
		UsageDetailOptions
	}
	NetworkProfileQuery struct {
		ID             string `json:"id"`
		IncludePrivate bool   `json:"includePrivate,omitempty"`
	}
	NetworkAssignment struct {
		ConnectionID string `json:"connectionId"`
		ProfileID    string `json:"profileId,omitempty"`
	}
	AuthorizationSession struct {
		SessionID string `json:"sessionId"`
	}
	AuthorizationAdvance struct {
		SessionID string          `json:"sessionId"`
		ActionID  string          `json:"actionId"`
		Revision  uint64          `json:"revision"`
		Value     json.RawMessage `json:"value,omitempty"`
	}
	AuthorizationSetupStartMode  string
	AuthorizationSetupStartInput struct {
		ConnectionID string                      `json:"connectionId"`
		Mode         AuthorizationSetupStartMode `json:"mode,omitempty"`
	}
)

const (
	AuthorizationSetupNew    AuthorizationSetupStartMode = "new"
	AuthorizationSetupResume AuthorizationSetupStartMode = "resume"
)

const (
	CredentialRenewal    = store.CredentialRenewal
	PrincipalReplacement = store.PrincipalReplacement

	AuthorizationCallbackLoopback     = provider.AuthorizationCallbackLoopback
	AuthorizationCallbackManual       = provider.AuthorizationCallbackManual
	AuthorizationCallbackProxiedHTTPS = provider.AuthorizationCallbackProxiedHTTPS
)

// Results.
type (
	Deleted struct {
		ID string `json:"deleted"`
	}
	PinParams struct {
		ID     string `json:"id"`
		Pinned bool   `json:"pinned"`
	}
	StandingsRefresh struct {
		Sources []StandingsSource `json:"sources"`
		// Accounts lists the accounts whose provider can report a balance.
		Accounts []AccountRefresh `json:"accounts,omitempty"`
	}
	AccountRefresh struct {
		ConnectionID string         `json:"connectionId"`
		Name         string         `json:"name"`
		Report       *access.Report `json:"report,omitempty"`
		Error        string         `json:"error,omitempty"`
	}
	StandingsSource struct {
		ID     string `json:"id"`
		Boards int    `json:"boards"`
		Error  string `json:"error,omitempty"`
	}
	Updated struct {
		Status string `json:"status"`
	}
	RequeueResult struct {
		Requeued int `json:"requeued"`
	}
	PruneResult struct {
		Deleted int64     `json:"deleted"`
		Before  time.Time `json:"before"`
	}
	LossCeilingView struct {
		Configured bool              `json:"configured"`
		Ceiling    LossPolicyCeiling `json:"ceiling"`
	}
	BundleValidation struct {
		Valid   bool `json:"valid"`
		Version int  `json:"version"`
	}
	// ApplyResult is the daemon status after a bundle was stored.
	ApplyResult struct {
		Status
		RestartRequired bool   `json:"restartRequired,omitempty"`
		Message         string `json:"message,omitempty"`
	}
	ConnectionView struct {
		Connection
		NeedsSignIn bool `json:"needsSignIn,omitempty"`
	}
	NetworkProfileView struct {
		ID                string         `json:"id"`
		Name              string         `json:"name"`
		Transport         extensions.Ref `json:"transport"`
		Enabled           bool           `json:"enabled"`
		HasPrivateOptions bool           `json:"hasPrivateOptions"`
	}
	LogRecord struct {
		At         time.Time           `json:"at"`
		Level      string              `json:"level"`
		Message    string              `json:"message"`
		RequestID  string              `json:"requestId,omitempty"`
		Method     string              `json:"method,omitempty"`
		Path       string              `json:"path,omitempty"`
		Status     int                 `json:"status,omitempty"`
		DurationMS int64               `json:"durationMs,omitempty"`
		Bytes      int64               `json:"bytes,omitempty"`
		Model      string              `json:"model,omitempty"`
		Operation  normalize.Operation `json:"operation,omitempty"`
		// Error says why the request or the route failed, without credentials.
		Error string `json:"error,omitempty"`
		// The remaining fields describe one failed route of the request.
		Route          string `json:"route,omitempty"`
		Connection     string `json:"connection,omitempty"`
		UpstreamStatus int    `json:"upstreamStatus,omitempty"`
		Cause          string `json:"cause,omitempty"`
		Effect         string `json:"effect,omitempty"`
		Next           string `json:"next,omitempty"` // "fallback" or "stop"
	}
)

// Status describes the running daemon. Its Status field is "ok" or "degraded".
type Status struct {
	Name                   string                     `json:"name"`
	Status                 string                     `json:"status"`
	ControlSnapshotVersion uint64                     `json:"controlSnapshotVersion"`
	ServingSnapshotVersion uint64                     `json:"servingSnapshotVersion"`
	Runtime                RuntimeStatus              `json:"runtime"`
	UsagePersistence       *usage.Status              `json:"usagePersistence,omitempty"`
	SessionPersistence     *sessionpersistence.Status `json:"sessionPersistence,omitempty"`
	LastReload             *ReloadResult              `json:"lastReload,omitempty"`
	UptimeSeconds          *int                       `json:"uptimeSeconds,omitempty"`
}

type RuntimeStatus struct {
	Goroutines          uint64 `json:"goroutines"`
	GOMAXPROCS          uint64 `json:"gomaxprocs"`
	HeapObjectsBytes    uint64 `json:"heapObjectsBytes"`
	TotalAllocatedBytes uint64 `json:"totalAllocatedBytes"`
	TotalFreedBytes     uint64 `json:"totalFreedBytes"`
	MemoryTotalBytes    uint64 `json:"memoryTotalBytes"`
	HeapReleasedBytes   uint64 `json:"heapReleasedBytes"`
}

type ReloadResult struct {
	Control          controlplane.ReloadResult `json:"control"`
	ServingVersion   uint64                    `json:"servingVersion"`
	ServingPublished bool                      `json:"servingPublished"`
	FailureStage     string                    `json:"failureStage"`
}

type CredentialActivationView struct {
	ConnectionID        string                       `json:"connectionId"`
	Transition          CredentialTransition         `json:"transition"`
	CredentialCommitted bool                         `json:"credentialCommitted"`
	Status              string                       `json:"status"`
	Attempts            int                          `json:"attempts"`
	NextAttempt         time.Time                    `json:"nextAttempt,omitzero"`
	ErrorCode           string                       `json:"errorCode,omitempty"`
	Progress            CredentialActivationProgress `json:"progress"`
}

// AuthorizationSetupView contains only provider-declared public instructions.
// Private driver state and submitted values never enter a retained public view.
type AuthorizationSetupView struct {
	SessionID     string                      `json:"sessionId"`
	ConnectionID  string                      `json:"connectionId"`
	Status        string                      `json:"status"`
	Revision      uint64                      `json:"revision"`
	Actions       []AuthorizationAction       `json:"actions,omitempty"`
	ExpiresAt     time.Time                   `json:"expiresAt"`
	Error         string                      `json:"error,omitempty"`
	Activation    *CredentialActivationView   `json:"activation,omitempty"`
	CallbackModes []AuthorizationCallbackView `json:"callbackModes,omitempty"`
}

type AuthorizationCallbackView struct {
	ActionID string                    `json:"actionId"`
	Mode     AuthorizationCallbackMode `json:"mode"`
}

// States of a route in RouteHealthView.
const (
	RouteUntested   = runtime.RouteUntested
	RouteHealthy    = runtime.RouteHealthy
	RouteRecovering = runtime.RouteRecovering
	RouteDegraded   = runtime.RouteDegraded
	RouteCooldown   = runtime.RouteCooldown
	RouteInvalid    = runtime.RouteInvalid
)
