package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fm39hz/gobroom/internal/artifacts"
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
}

type ReloadResult struct {
	Control          controlplane.ReloadResult `json:"control"`
	ServingVersion   uint64                    `json:"servingVersion"`
	ServingPublished bool                      `json:"servingPublished"`
	FailureStage     string                    `json:"failureStage"`
}

type accessLogContextKey struct{}

type accessLogState struct {
	requestID string
	model     string
	operation normalize.Operation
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
		r.HandleFunc("/api/providers", s.providerCollection)
		r.HandleFunc("/api/connections", s.connectionsCollection)
		r.HandleFunc("/api/models", s.models)
		r.HandleFunc("/api/custom-models", s.customModels)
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
	writeJSON(w, http.StatusOK, map[string]any{"definitions": s.providerCatalog})
}

func (s *Server) SetExtensionCatalog(catalog extensions.CatalogView) {
	if s != nil {
		s.extensionCatalog = catalog
	}
}

func (s *Server) extensions(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.extensionCatalog)
}

func (s *Server) SetDataPlaneToken(token string) { s.dataPlaneToken = token }
func (s *Server) dataPlane(next http.HandlerFunc, codec OperationIngress) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.dataPlaneToken != "" && r.Header.Get("Authorization") != "Bearer "+s.dataPlaneToken {
			if codec == nil {
				writeJSON(w, http.StatusUnauthorized, map[string]any{"error": map[string]string{"message": "data plane authentication required"}})
			} else {
				s.renderClientFailure(w, r, codec, "", http.StatusUnauthorized, kernel.ClientFailure{Code: "authentication_required", Type: "authentication_error", Message: "data plane authentication required"}, nil, kernel.EffectNotDispatched)
			}
			return
		}
		next(w, r)
	}
}

func (s *Server) Status() map[string]any {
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
	result := map[string]any{"name": "gobroomd", "status": status, "controlSnapshotVersion": controlVersion, "servingSnapshotVersion": servingVersion}
	result["runtime"] = readRuntimeStatus()
	if s.usagePersistenceObserver != nil {
		usageStatus := s.usagePersistenceObserver()
		result["usagePersistence"] = usageStatus
		if usageStatus.Failed > 0 || usageStatus.Abandoned > 0 || usageStatus.QueueDropped > 0 {
			result["status"] = "degraded"
		}
	}
	if s.sessionPersistenceObserver != nil {
		sessionStatus := s.sessionPersistenceObserver()
		result["sessionPersistence"] = sessionStatus
		if sessionStatus.Faulted() {
			result["status"] = "degraded"
		}
	}
	if last := s.lastReload.Load(); last != nil {
		result["lastReload"] = *last
		if last.FailureStage != "" {
			result["status"] = "degraded"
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
	status["uptimeSeconds"] = int(time.Since(s.started).Seconds())
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) reloadSnapshot(w http.ResponseWriter) bool {
	result, err := s.Reload()
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": err.Error(), "reload": result})
		return false
	}
	return true
}

func (s *Server) resolve(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("model")
	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "model is required"})
		return
	}
	if s.control == nil {
		writeError(w, fmt.Errorf("control plane unavailable"))
		return
	}
	resolved, err := s.control.Resolve(name)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, resolved)
}

func (s *Server) providers(w http.ResponseWriter, _ *http.Request) {
	items, err := s.store.ProviderNodes()
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"providers": items})
}

func (s *Server) providerCollection(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		s.providers(w, r)
		return
	}
	if r.Method == http.MethodDelete {
		id := r.URL.Query().Get("id")
		if id == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id is required"})
			return
		}
		if s.control != nil {
			if err := s.control.ValidateProviderDelete(id); err != nil {
				writeError(w, err)
				return
			}
		}
		if err := s.store.DeleteProviderNode(id); err != nil {
			writeError(w, err)
			return
		}
		if !s.reloadSnapshot(w) {
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method == http.MethodPut {
		var input store.UpdateProviderNodeInput
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if input.ID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id is required"})
			return
		}
		if input.DefinitionID == "" {
			if input.Protocol != "" {
				input.DefinitionID = store.DefaultDefinitionForProtocol(input.Protocol)
			} else if current, err := s.store.ProviderNode(input.ID); err == nil {
				input.DefinitionID = current.DefinitionID
			}
		}
		prefixes := provider.NewPrefixRegistry()
		for _, node := range mustProviderNodes(s.store) {
			if node.ID != input.ID {
				if err := prefixes.AddNode(node.Prefix, node.DefinitionID); err != nil {
					writeError(w, err)
					return
				}
			}
		}
		if input.Prefix != "" {
			if err := prefixes.AddNode(input.Prefix, input.DefinitionID); err != nil {
				writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
				return
			}
		}
		item, err := s.store.UpdateProviderNode(input)
		if err != nil {
			writeError(w, err)
			return
		}
		if !s.reloadSnapshot(w) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"provider": item})
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST, DELETE")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var input store.CreateProviderNodeInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	if input.DefinitionID == "" {
		input.DefinitionID = store.DefaultDefinitionForProtocol(input.Protocol)
	}
	prefixes := provider.NewPrefixRegistry()
	existing, err := s.store.ProviderNodes()
	if err != nil {
		writeError(w, err)
		return
	}
	for _, node := range existing {
		if err := prefixes.AddNode(node.Prefix, node.DefinitionID); err != nil {
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
	}
	if err := prefixes.AddNode(input.Prefix, input.DefinitionID); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	node, err := s.store.CreateProviderNode(input)
	if err != nil {
		writeError(w, err)
		return
	}
	if !s.reloadSnapshot(w) {
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"provider": node})
}

func (s *Server) connectionsCollection(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		items, err := s.store.Connections(r.URL.Query().Get("nodeID"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"connections": items})
	case http.MethodPost:
		var input store.CreateConnectionInput
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		item, err := s.store.CreateConnection(input)
		if err != nil {
			writeError(w, err)
			return
		}
		if !s.reloadSnapshot(w) {
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"connection": item})
	case http.MethodPut:
		var input store.UpdateConnectionInput
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if input.ID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id is required"})
			return
		}
		item, err := s.store.UpdateConnection(input)
		if err != nil {
			writeError(w, err)
			return
		}
		if !s.reloadSnapshot(w) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"connection": item})
	case http.MethodDelete:
		id := r.URL.Query().Get("id")
		if id == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id is required"})
			return
		}
		if err := s.store.DeleteConnection(id); err != nil {
			writeError(w, err)
			return
		}
		if !s.reloadSnapshot(w) {
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Allow", "GET, POST, PUT, DELETE")
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func mustProviderNodes(s *store.Store) []store.ProviderNode {
	items, _ := s.ProviderNodes()
	return items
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
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

func (s *Server) customModels(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		items, err := s.store.Models()
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"models": items})
	case http.MethodPut:
		var item store.UpsertCatalogModelInput
		if err := json.NewDecoder(r.Body).Decode(&item); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if item.Kind == "" {
			item.Kind = "custom"
		}
		if err := s.store.UpsertCatalogModel(item); err != nil {
			writeError(w, err)
			return
		}
		if !s.reloadSnapshot(w) {
			return
		}
		writeJSON(w, http.StatusOK, item)
	case http.MethodDelete:
		id := r.URL.Query().Get("id")
		if id == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id is required"})
			return
		}
		if err := s.store.DeleteCatalogModel(id); err != nil {
			writeError(w, err)
			return
		}
		if !s.reloadSnapshot(w) {
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Allow", "GET, PUT, DELETE")
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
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
		if state, ok := r.Context().Value(accessLogContextKey{}).(*accessLogState); ok {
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
		if err := s.executor(r.Context(), request, tracked); err != nil && !tracked.committed {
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

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func writeError(w http.ResponseWriter, err error) {
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
}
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
