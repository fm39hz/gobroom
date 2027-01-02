package tui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/fm39hz/gobroom/internal/daemon"
)

func TestPhysicalSplitKeyboardUsesRealDaemonContract(t *testing.T) {
	root, err := os.MkdirTemp("", "gb-split-ui-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	manifestDir := filepath.Join(root, "providers")
	if err := os.MkdirAll(manifestDir, 0700); err != nil {
		t.Fatal(err)
	}
	d := daemon.New(daemon.Config{DBPath: filepath.Join(root, "state.db"), IPCPath: filepath.Join(root, "ipc.sock"), ProviderManifestDir: manifestDir, ArtifactStoreDir: filepath.Join(root, "artifacts")})
	if err := d.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := d.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	rpc := func(method string, params map[string]any) json.RawMessage {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		response, err := daemon.CallIPC(ctx, d.Addresses().IPC, daemon.IPCRequest{Method: method, Params: params})
		if err != nil || !response.OK {
			t.Fatalf("%s: %v %s", method, err, response.Error)
		}
		data, err := json.Marshal(response.Result)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	var node, account struct{ ID string }
	if err := json.Unmarshal(rpc("providers.create", map[string]any{"name": "ui-split", "prefix": "ui", "definitionId": "openai-compatible-chat", "protocol": "openai_chat", "baseUrl": "http://unused.invalid/v1"}), &node); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(rpc("connections.create", map[string]any{"name": "ui-account", "providerNodeId": node.ID, "credentialType": "api_key", "secret": "fixture"}), &account); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"route-a", "route-b"} {
		rpc("custom_models.upsert", map[string]any{"id": id, "providerNodeId": node.ID, "kind": "custom", "externalId": id, "displayName": id, "connectionIds": []string{account.ID}})
	}
	rpc("physical_models.upsert", map[string]any{"name": "source", "enabled": true, "sources": []any{map[string]any{"routeId": "route-a", "fidelity": "exact"}, map[string]any{"routeId": "route-b", "fidelity": "exact"}}})
	rpc("combo_models.upsert", map[string]any{"name": "role", "enabled": true, "discoverable": true, "members": []any{map[string]any{"kind": "physical", "id": "source"}}})
	m := splitFixture(t)
	m.ipcPath = d.Addresses().IPC
	key := func(code rune, mod tea.KeyMod) {
		_, cmd := m.Update(tea.KeyPressMsg{Code: code, Mod: mod})
		networkTestRun(t, m, cmd)
	}
	preview := func() {
		networkTestRun(t, m, runMenu(m, "split"))
		if m.form == nil {
			t.Fatal("split form missing")
		}
		m.form.inputs[0].SetValue("target")
		key('s', tea.ModCtrl)
		if m.workspace == nil || m.workspace.splitDraft == nil || m.workspace.physical.Name != "target" {
			t.Fatalf("real preview did not bind: %s", m.status)
		}
	}
	preview()
	var before []physicalModel
	if err := json.Unmarshal(rpc("physical_models.list", nil), &before); err != nil {
		t.Fatal(err)
	}
	if len(before) != 1 || len(before[0].Sources) != 2 {
		t.Fatal("preview mutated real daemon")
	}
	key(tea.KeyEscape, 0)
	key('y', 0)
	if m.workspace == nil || m.workspace.physical.Name != "source" {
		t.Fatal("cancel did not restore source workspace")
	}
	preview()
	key('s', tea.ModCtrl)
	var after []physicalModel
	if err := json.Unmarshal(rpc("physical_models.list", nil), &after); err != nil {
		t.Fatal(err)
	}
	if len(after) != 2 {
		t.Fatalf("split did not create target: status=%s", m.status)
	}
	for _, model := range after {
		if len(model.Sources) != 1 {
			t.Fatalf("split membership wrong: %+v", after)
		}
		if model.Name == "target" && model.Discoverable {
			t.Fatal("split exposed target")
		}
	}
	if m.workspace == nil || m.workspace.physical.Name != "source" || len(m.workspace.physical.Sources) != 1 {
		t.Fatalf("source workspace did not refresh after commit: %s", m.status)
	}
	var combos []comboModel
	if err := json.Unmarshal(rpc("combo_models.list", nil), &combos); err != nil {
		t.Fatal(err)
	}
	if len(combos) != 1 || len(combos[0].Members) != 1 || combos[0].Members[0].ID != before[0].ID {
		t.Fatal("TUI split changed role graph")
	}
}
