package kernel

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fm39hz/gobroom/internal/normalize"
)

type frozenFailureAdapter struct {
	kernel    *Kernel
	next      Snapshot
	published bool
}

func (a *frozenFailureAdapter) ID() string { return "frozen-failure" }
func (a *frozenFailureAdapter) PlanCompatibility(input CompatibilityContext) CompatibilityPlan {
	return fixtureCompatibilityPlan(input, normalize.FormatOpenAIChat, FidelityNative)
}
func (a *frozenFailureAdapter) Prepare(_ context.Context, _ NormalizedRequest, route Route, _ Credential) (UpstreamRequest, error) {
	return UpstreamRequest{Method: http.MethodPost, URL: "fixture://" + route.ID}, nil
}
func (a *frozenFailureAdapter) Execute(_ context.Context, _ UpstreamRequest) (UpstreamResponse, error) {
	if !a.published {
		a.published = true
		if err := a.kernel.PublishSnapshot(a.next); err != nil {
			return UpstreamResponse{}, err
		}
	}
	return UpstreamResponse{Status: http.StatusTooManyRequests, Body: io.NopCloser(strings.NewReader(`{"error":"fixture refusal"}`))}, nil
}
func (*frozenFailureAdapter) ClassifyError(int, []byte) ErrorClass { return ErrorRetryable }
func (*frozenFailureAdapter) RenderResponse(context.Context, UpstreamResponse, http.ResponseWriter, normalize.Format, StreamHooks) error {
	return errors.New("response rendering was not expected")
}

func TestExecutionFailureRetainsFrozenOperationAndCandidatesAcrossReload(t *testing.T) {
	bindings := map[normalize.Operation]RouteOperationBinding{normalize.OperationChatGenerate: {ContractVersion: 1, AdapterIDs: []string{"frozen-failure"}}}
	first, err := BuildSnapshot(SnapshotInput{
		PublicModels: []PublicModel{{Name: "role", TargetRef: "first"}},
		Nodes:        []ModelNode{{ID: "first", Kind: ModelPhysical, Members: []MemberRef{{Kind: MemberRoute, ID: "route-a", Fidelity: FidelityExact}}}},
		Routes:       []Route{{ID: "route-a", NodeID: "provider-a", ExternalModel: "model-a", OperationBindings: bindings, Protocol: ProtocolOpenAIChat, Enabled: true}},
	}, 1)
	if err != nil {
		t.Fatal(err)
	}
	second, err := BuildSnapshot(SnapshotInput{
		PublicModels: []PublicModel{{Name: "role", TargetRef: "second"}},
		Nodes:        []ModelNode{{ID: "second", Kind: ModelPhysical, Members: []MemberRef{{Kind: MemberRoute, ID: "route-b", Fidelity: FidelityExact}}}},
		Routes:       []Route{{ID: "route-b", NodeID: "provider-b", ExternalModel: "model-b", OperationBindings: bindings, Protocol: ProtocolOpenAIChat, Enabled: true}},
	}, 2)
	if err != nil {
		t.Fatal(err)
	}
	k, err := New(first, nil, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	k.Adapters["frozen-failure"] = &frozenFailureAdapter{kernel: k, next: second}
	err = k.Execute(context.Background(), NormalizedRequest{Model: "role", Operation: normalize.OperationChatGenerate, OperationContractVersion: 1, SourceFormat: normalize.FormatOpenAIChat}, Credential{}, httptest.NewRecorder())
	if !errors.Is(err, ErrNoRoute) {
		t.Fatalf("execution lost ErrNoRoute identity: %v", err)
	}
	failure, ok := ExecutionFailureForError(err)
	if !ok || failure.Context.SnapshotVersion != 1 || failure.Context.OperationRef.ID != string(normalize.OperationChatGenerate) || len(failure.Context.Candidates) != 1 || failure.Context.Candidates[0].ID != "route-a" {
		t.Fatalf("execution failure was not frozen to the compatible source set: %#v", failure)
	}
	if current := k.Snapshots.Load(); current.Version != 2 || current.PublicModels["role"].TargetRef != "second" {
		t.Fatalf("fixture did not reload during execution: %#v", current)
	}
}
