package tui

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/fm39hz/gobroom/internal/kernel"
)

func TestTUIModelEditorsPreserveSemanticPolicies(t *testing.T) {
	for _, kind := range []string{"physical", "combo"} {
		t.Run(kind, func(t *testing.T) {
			data := []byte(`{"name":"reviewed","enabled":true,"sources":[{"routeId":"source","fidelity":"exact"}],"members":[{"kind":"physical","id":"model"}],"policy":{"ref":{"kind":"strategy","id":"ordered-fallback","contractVersion":1}},"strategy":{"ref":{"kind":"strategy","id":"ordered-fallback","contractVersion":1}},"lossPolicy":{"deny":["thinking.signature.drop"]},"reasoning":{"Mode":"enabled","Effort":"high"}}`)
			var payload any
			section := sectionPhysical
			if kind == "physical" {
				var value physicalModel
				if err := json.Unmarshal(data, &value); err != nil {
					t.Fatal(err)
				}
				payload = value
			} else {
				var value comboModel
				if err := json.Unmarshal(data, &value); err != nil {
					t.Fatal(err)
				}
				payload = value
				section = sectionComboModels
			}
			row := entry{key: "reviewed", modelRef: "reviewed", modelKind: kind, payload: payload}
			form := newResourceForm(int(section), &row, "")
			params, err := form.Params()
			if err != nil {
				t.Fatal(err)
			}
			encoded, _ := json.Marshal(params)
			var saved struct {
				LossPolicy kernel.LossPolicy `json:"lossPolicy"`
				Reasoning  map[string]any    `json:"reasoning"`
			}
			if err := json.Unmarshal(encoded, &saved); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(saved.LossPolicy.Deny, []string{"thinking.signature.drop"}) || saved.Reasoning["Effort"] != "high" {
				t.Fatal("editing a model silently discarded its semantic loss/reasoning policy")
			}
		})
	}
}
