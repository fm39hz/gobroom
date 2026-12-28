package tui

import (
	"net/http"
	"testing"

	"github.com/fm39hz/gobroom/internal/normalize"
)

func TestRoutePreflightSample(t *testing.T) {
	params, err := routePreflightParams("model", map[string]any{
		"minimumContextTokens": "32000", "effort": "high", "outputTokens": "2048",
	})
	if err != nil {
		t.Fatal(err)
	}
	if params["model"] != "model" || params["requireExactEffort"] != true || params["minimumContextTokens"] != int64(32000) {
		t.Fatalf("unexpected route constraints: %#v", params)
	}
	body := params["request"].(map[string]any)
	body["model"] = params["model"]
	headers := http.Header{}
	headers.Set("X-Gobroom-Min-Context-Tokens", "32000")
	headers.Set("X-Gobroom-Require-Exact-Effort", "true")
	result, err := normalize.Map("/v1/chat/completions", headers, body)
	if err != nil {
		t.Fatal(err)
	}
	request := result.Request
	if request.Thinking.Effort != "high" || request.Generation.MaxOutputTokens == nil || *request.Generation.MaxOutputTokens != 2048 {
		t.Fatalf("unexpected normalized sample: %#v", request)
	}
}

func TestPreflightRejectsInvalidTokensAndStaleModel(t *testing.T) {
	m := workspaceFixture(t)
	model := comboModel{Name: "junior", Discoverable: true, Enabled: true}
	m.workspace = m.newWorkspace(entry{payload: model, publicName: model.Name, exposed: true}, nil)
	m.focus = focusMain
	m.openWorkspacePreflight()
	if m.form == nil || m.mode != modeForm {
		t.Fatal("preflight form did not open")
	}
	if cmd := m.submitWorkspacePreflight(map[string]any{"outputTokens": "-1"}); cmd != nil || m.form == nil {
		t.Fatal("invalid output reservation must keep the form open without sending a request")
	}
	m.workspace.base = []byte("changed")
	if cmd := m.submitWorkspacePreflight(nil); cmd != nil || m.form != nil {
		t.Fatal("stale preflight must close without sending a request")
	}
	m.workspace.dirty = true
	m.openWorkspacePreflight()
	if m.form != nil {
		t.Fatal("dirty workspace opened a preflight form")
	}
}
