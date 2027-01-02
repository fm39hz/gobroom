package daemon

import (
	"context"
	"regexp"
	"testing"

	"github.com/fm39hz/gobroom/internal/control"
)

func TestControlMethodNamesFollowOneScheme(t *testing.T) {
	scheme := regexp.MustCompile(`^[a-z]+(_[a-z]+)*(\.[a-z]+(_[a-z]+)*)*$`)
	declared := map[string]bool{}
	for _, method := range control.Methods() {
		name := method.Name
		if declared[name] || controlHandlers[name] == nil {
			t.Errorf("method %q must be declared once and served", name)
		}
		declared[name] = true
		if !scheme.MatchString(name) {
			t.Errorf("method %q is not resource.action in snake_case", name)
		}
	}
	if len(declared) != len(controlHandlers) {
		t.Errorf("%d methods declared, %d served", len(declared), len(controlHandlers))
	}
	for old, name := range control.Aliases {
		if declared[old] || !declared[name] {
			t.Errorf("alias %q -> %q must lead from a retired name to a live one", old, name)
		}
	}
}

func TestControlErrorsCarryACode(t *testing.T) {
	dir := t.TempDir()
	d := New(Config{DBPath: dir + "/gobroom.db", IPCPath: dir + "/ipc.sock"})
	if err := d.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Stop(context.Background()) })
	for _, tc := range []struct {
		method string
		params map[string]any
		want   control.ErrorCode
	}{
		{"compatibility.loss-ceiling.get", nil, ""},
		{"compatibility.loss_ceiling.get", nil, ""},
		{"nothing.here", nil, control.CodeUnknownMethod},
		{"providers.delete", nil, control.CodeInvalidParams},
		{"combo_models.delete", map[string]any{"Id": "a", "ID": "b"}, control.CodeInvalidParams},
		{"connections.create", map[string]any{"naem": "typo"}, control.CodeInvalidParams},
		{"connections.update", map[string]any{"ID": "absent"}, control.CodeNotFound},
		{"combo_models.delete", map[string]any{"id": "absent"}, control.CodeNotFound},
		{"network_profiles.get", map[string]any{"id": "absent"}, control.CodeNotFound},
	} {
		response := d.handleIPC(t.Context(), IPCRequest{ID: "1", Method: tc.method, Params: tc.params})
		if response.Code != tc.want || response.OK != (tc.want == "") || response.OK != (response.Error == "") {
			t.Errorf("%s: ok=%v code=%q error=%q, want code %q", tc.method, response.OK, response.Code, response.Error, tc.want)
		}
	}
}
