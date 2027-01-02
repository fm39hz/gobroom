package kernel

import (
	"context"
	"errors"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/fm39hz/gobroom/internal/normalize"
)

func TestRoutesWithUnpublishedToolSupportRunLast(t *testing.T) {
	profile := func(state SupportState) CapabilityProfile {
		return CapabilityProfile{CapabilityTools: {State: state}}
	}
	// The fixture answers 429 for routes named child-*, and 200 for the rest.
	profiles := map[string]CapabilityProfile{
		"silent": nil, "child-silent": nil, "vague": profile(SupportUnknown),
		"refuses": profile(SupportUnsupported), "confirmed": profile(SupportNative), "child-confirmed": profile(SupportNative),
	}
	for name, tc := range map[string]struct {
		routes []string
		tools  bool
		vision bool
		want   []string
		failed bool
	}{
		"confirmed first":            {routes: []string{"silent", "confirmed"}, tools: true, want: []string{"confirmed"}},
		"unconfirmed as a last step": {routes: []string{"silent", "refuses", "child-confirmed"}, tools: true, want: []string{"child-confirmed", "silent"}},
		"one refusal is not the end": {routes: []string{"child-silent", "vague"}, tools: true, want: []string{"child-silent", "vague"}},
		"unsupported is never tried": {routes: []string{"refuses"}, tools: true, failed: true},
		"unknown media is not tried": {routes: []string{"silent"}, tools: true, vision: true, failed: true},
		"no tools, configured order": {routes: []string{"silent", "confirmed"}, want: []string{"silent"}},
		"everything refuses":         {routes: []string{"child-silent", "child-confirmed"}, tools: true, want: []string{"child-confirmed", "child-silent"}, failed: true},
	} {
		t.Run(name, func(t *testing.T) {
			node := ModelNode{ID: "role", Kind: ModelCombo, Strategy: StrategyFallback}
			var routes []Route
			for _, id := range tc.routes {
				node.Members = append(node.Members, MemberRef{Kind: MemberRoute, ID: id})
				routes = append(routes, Route{ID: id, Enabled: true, Profile: profiles[id], OperationBindings: map[normalize.Operation]RouteOperationBinding{normalize.OperationChatGenerate: {ContractVersion: 1, AdapterIDs: []string{"test"}}}})
			}
			snapshot, err := BuildSnapshot(SnapshotInput{PublicModels: []PublicModel{{Name: "role", TargetRef: "role"}}, Nodes: []ModelNode{node}, Routes: routes}, 1)
			if err != nil {
				t.Fatal(err)
			}
			k, err := New(snapshot, nil, 8)
			if err != nil {
				t.Fatal(err)
			}
			defer k.Close()
			var attempts []string
			k.Adapters["test"] = attemptAdapter{attempts: &attempts}
			request := NormalizedRequest{Model: "role", Operation: normalize.OperationChatGenerate, OperationContractVersion: 1, SourceFormat: normalize.FormatOpenAIChat}
			if tc.tools {
				request.Tools = []normalize.Tool{{Name: "run"}}
			}
			request.Modalities.Vision = tc.vision
			err = k.Execute(context.Background(), request, Credential{}, httptest.NewRecorder())
			if errors.Is(err, ErrNoRoute) != tc.failed || !tc.failed && err != nil || !slices.Equal(attempts, tc.want) {
				t.Errorf("attempts=%v err=%v, want %v failed=%v", attempts, err, tc.want, tc.failed)
			}
		})
	}
}
