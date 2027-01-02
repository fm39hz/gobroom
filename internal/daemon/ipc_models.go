package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/jsonvalue"
	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/normalize"
)

func (d *Daemon) controlResolve(_ context.Context, input control.ResolveParams) (control.ResolvedModel, error) {
	name := input.Model
	if name == "" {
		return control.ResolvedModel{}, control.Fail(control.CodeInvalidParams, "model is required")
	}
	if d.server.Control() == nil {
		return control.ResolvedModel{}, control.Fail(control.CodeUnavailable, "control plane unavailable")
	}
	resolved, err := d.server.Control().Resolve(name)
	if err != nil {
		return control.ResolvedModel{}, err
	}
	return resolved, nil
}

func (d *Daemon) controlRoutesExplain(ctx context.Context, input control.ExplainInput) ([]control.RouteExplanation, error) {
	model := input.Model
	if model == "" {
		return nil, control.Fail(control.CodeInvalidParams, "model is required")
	}
	snapshot := d.kernel.Snapshots.Load()
	nodeID := input.ModelID
	if nodeID != "" {
		if _, ok := snapshot.Nodes[nodeID]; !ok {
			return nil, control.Fail(control.CodeNotFound, "unknown model ID")
		}
		snapshot.PublicModels = map[string]kernel.PublicModel{model: {Name: model, TargetRef: nodeID}}
	}
	resolved, err := kernel.ResolvePublic(snapshot, model)
	if err != nil {
		return nil, err
	}
	requestClass := input.RequestClass
	sessionID := input.SessionID
	explanations := d.policy.ExplainRoutes(resolved.Candidates, time.Now(), requestClass, sessionID)
	if len(input.Request) > 0 {
		body, err := jsonvalue.Object(input.Request)
		if err != nil {
			return nil, control.Fail(control.CodeInvalidParams, "request must be a JSON object")
		}
		body["model"] = model
		requestPath := input.RequestPath
		if requestPath == "" {
			requestPath = "/v1/chat/completions"
		}
		headers := make(http.Header)
		if input.MinimumContextTokens != nil {
			headers.Set("X-Gobroom-Min-Context-Tokens", fmt.Sprint(*input.MinimumContextTokens))
		}
		if input.RequireExactEffort != nil {
			headers.Set("X-Gobroom-Require-Exact-Effort", fmt.Sprint(*input.RequireExactEffort))
		}
		if sessionID != "" {
			headers.Set("x-session-id", sessionID)
		}
		normalized, normalizeErr := normalize.Map(requestPath, headers, body)
		if normalizeErr != nil {
			return nil, control.Fail(control.CodeInvalidParams, "normalize compatibility request: "+normalizeErr.Error())
		}
		var semanticSample struct {
			Operation                string                   `json:"operation"`
			OperationContractVersion uint64                   `json:"operationContractVersion"`
			OperationPayload         json.RawMessage          `json:"operationPayload"`
			Artifacts                []extensions.ArtifactRef `json:"artifacts"`
		}
		encodedSample, marshalErr := json.Marshal(body)
		if marshalErr != nil {
			return nil, control.Fail(control.CodeInvalidParams, "encode compatibility request sample: "+marshalErr.Error())
		}
		if decodeErr := json.Unmarshal(encodedSample, &semanticSample); decodeErr != nil {
			return nil, control.Fail(control.CodeInvalidParams, "decode compatibility operation sample: "+decodeErr.Error())
		}
		if semanticSample.Operation != "" {
			if semanticSample.OperationContractVersion == 0 {
				return nil, control.Fail(control.CodeInvalidParams, "operationContractVersion is required with a non-chat operation sample")
			}
			normalized.Request.Operation = normalize.Operation(semanticSample.Operation)
			normalized.Request.OperationContractVersion = semanticSample.OperationContractVersion
		} else if semanticSample.OperationContractVersion != 0 {
			return nil, control.Fail(control.CodeInvalidParams, "operation is required with operationContractVersion")
		}
		if len(semanticSample.OperationPayload) > 0 {
			normalized.Request.OperationPayload = append(json.RawMessage(nil), semanticSample.OperationPayload...)
		}
		if semanticSample.Artifacts != nil {
			normalized.Request.Artifacts = make([]extensions.ArtifactRef, len(semanticSample.Artifacts))
			for index, artifact := range semanticSample.Artifacts {
				normalized.Request.Artifacts[index] = artifact.Clone()
			}
		}
		compatibility, explainErr := d.kernel.ExplainSnapshotCompatibility(ctx, snapshot, model, normalized.Request)
		if explainErr != nil {
			return nil, control.Fail(control.CodeFailed, "explain request compatibility: "+explainErr.Error())
		}
		for index := range resolved.Candidates {
			resolved.Candidates[index].SessionOperationRef = extensions.Ref{Kind: "operation", ID: string(normalized.Request.Operation), ContractVersion: normalized.Request.OperationContractVersion}
		}
		explanations = d.policy.ExplainRoutes(resolved.Candidates, time.Now(), requestClass, sessionID)
		byRoute := make(map[string][]kernel.RouteCompatibilityExplanation, len(compatibility))
		for _, item := range compatibility {
			byRoute[item.RouteID] = append(byRoute[item.RouteID], item)
		}
		for index := range explanations {
			explanations[index].Compatibility = byRoute[explanations[index].Route.ID]
		}
	}
	if resolved.Strategy == kernel.StrategyPriorityFallback {
		sort.SliceStable(explanations, func(i, j int) bool {
			return explanations[i].Route.Priority < explanations[j].Route.Priority
		})
		for i := range explanations {
			explanations[i].Rank = i + 1
		}
	}
	return explanations, nil
}

func (d *Daemon) controlModelsList(_ context.Context, _ control.None) ([]control.Model, error) {
	items, err := d.store.Models()
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (d *Daemon) controlDiscoveredModelsList(_ context.Context, input control.DiscoveredFilter) ([]control.DiscoveredRoute, error) {
	items, err := d.store.DiscoveredRoutes(input.ProviderNodeID)
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (d *Daemon) controlModelsSetCapability(_ context.Context, input control.CapabilityAssertion) (control.IDParams, error) {
	if err := d.store.SetModelCapability(input.ID, input.Capability, input.State); err != nil {
		return control.IDParams{}, err
	}
	if _, err := d.server.Reload(); err != nil {
		return control.IDParams{}, control.Fail(control.CodeFailed, "model capability saved; reload failed: "+err.Error())
	}
	return control.IDParams{ID: input.ID}, nil
}

func (d *Daemon) controlPhysicalModelsReconcile(_ context.Context, _ control.None) (control.PhysicalReconcileResult, error) {
	report, err := d.store.ReconcilePhysicalModels()
	if err != nil {
		return control.PhysicalReconcileResult{}, err
	}
	if _, err := d.server.Reload(); err != nil {
		return control.PhysicalReconcileResult{}, control.Fail(control.CodeFailed, "Physical models saved; reload failed: "+err.Error())
	}
	return report, nil
}

func (d *Daemon) controlPhysicalModelsList(_ context.Context, _ control.None) ([]control.PhysicalModel, error) {
	items, err := d.store.PhysicalModels()
	if err != nil {
		return nil, err
	}
	snapshot := d.server.Control().Snapshot()
	routesBySource := map[string][]kernel.Route{}
	for id, route := range snapshot.Routes {
		base, _, _ := strings.Cut(id, "@")
		routesBySource[base] = append(routesBySource[base], route)
	}
	for index := range items {
		var routes []kernel.Route
		node := kernel.ModelNode{Kind: kernel.ModelPhysical, AllowCompatibleSources: items[index].AllowCompatibleSources, AllowDynamicSources: items[index].AllowDynamicSources}
		for _, source := range items[index].Sources {
			member := kernel.MemberRef{Fidelity: source.Fidelity, Evidence: source.Evidence}
			if !kernel.PhysicalSourceAllowed(node, member) {
				continue
			}
			routes = append(routes, routesBySource[source.RouteID]...)
		}
		items[index].Projection = kernel.ProjectProfiles(items[index].Profile, routes)
	}
	return items, nil
}

func (d *Daemon) controlPhysicalModelsUpsert(_ context.Context, item control.PhysicalModel) (control.PhysicalModel, error) {
	if item.Policy.Ref == (extensions.Ref{}) {
		item.Policy.Ref = kernel.StrategyRef("ordered-fallback", 1)
	}
	if err := d.strategyCatalog.Validate(item.Policy.Ref, item.Policy.Config); err != nil {
		return control.PhysicalModel{}, err
	}
	if err := d.store.UpsertPhysicalModel(item); err != nil {
		return control.PhysicalModel{}, err
	}
	stored, err := d.store.PhysicalModel(item.ID)
	if item.ID == "" {
		stored, err = d.store.PhysicalModel(item.Name)
	}
	if err != nil {
		return control.PhysicalModel{}, err
	}
	return published(d, stored)
}

func (d *Daemon) controlPhysicalModelsDelete(_ context.Context, input control.ModelKey) (control.Deleted, error) {
	id := input.ID
	if id == "" {
		id = input.Name
	}
	if id == "" {
		return control.Deleted{}, control.Fail(control.CodeInvalidParams, "id is required")
	}
	if err := d.store.DeletePhysicalModel(id); err != nil {
		return control.Deleted{}, err
	}
	return published(d, control.Deleted{ID: id})
}

func (d *Daemon) controlComboModelsList(_ context.Context, _ control.None) ([]control.ComboModel, error) {
	items, err := d.store.ComboModels()
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (d *Daemon) controlComboModelsUpsert(_ context.Context, item control.ComboModel) (control.ComboModel, error) {
	if item.Strategy.Ref == (extensions.Ref{}) {
		item.Strategy.Ref = kernel.StrategyRef("ordered-fallback", 1)
	}
	if err := d.strategyCatalog.Validate(item.Strategy.Ref, item.Strategy.Config); err != nil {
		return control.ComboModel{}, err
	}
	if err := d.store.UpsertComboModel(item); err != nil {
		return control.ComboModel{}, err
	}
	stored, err := d.store.ComboModel(item.ID)
	if item.ID == "" {
		stored, err = d.store.ComboModel(item.Name)
	}
	if err != nil {
		return control.ComboModel{}, err
	}
	return published(d, stored)
}

func (d *Daemon) controlComboModelsDelete(_ context.Context, input control.ModelKey) (control.Deleted, error) {
	id := input.ID
	if id == "" {
		id = input.Name
	}
	if id == "" {
		return control.Deleted{}, control.Fail(control.CodeInvalidParams, "id is required")
	}
	if err := d.store.DeleteComboModel(id); err != nil {
		return control.Deleted{}, err
	}
	return published(d, control.Deleted{ID: id})
}

func (d *Daemon) controlCustomModelsUpsert(_ context.Context, item control.UpsertCatalogModelInput) (control.UpsertCatalogModelInput, error) {
	if item.Kind == "" {
		item.Kind = "custom"
	}
	if err := d.store.UpsertCatalogModel(item); err != nil {
		return control.UpsertCatalogModelInput{}, err
	}
	return published(d, item)
}

func (d *Daemon) controlCustomModelsDelete(_ context.Context, input control.IDParams) (control.Deleted, error) {
	id := input.ID
	if id == "" {
		return control.Deleted{}, control.Fail(control.CodeInvalidParams, "id is required")
	}
	if err := d.store.DeleteCatalogModel(id); err != nil {
		return control.Deleted{}, err
	}
	return published(d, control.Deleted{ID: id})
}
