package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"reflect"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/store"
)

func physicalSplitCall(t *testing.T, d *Daemon, method string, input any) IPCResponse {
	t.Helper()
	cli := os.Getenv("GOBROOM_TEST_CLI")
	if cli == "" || method != "physical_models.split_preview" && method != "physical_models.split" {
		return networkControlCall(t, d, method, input)
	}
	data := mustJSON(t, input)
	args := []string{"--ipc", d.config.IPCPath, "physical-models"}
	if method == "physical_models.split" {
		args = append(args, "split", "--file", "-")
	} else {
		var value struct {
			Source, TargetName, CanonicalName string
			RouteIDs                          []string
		}
		if err := json.Unmarshal(data, &value); err != nil {
			t.Fatal(err)
		}
		args = append(args, "split-preview", "--source", value.Source, "--target", value.TargetName)
		if value.CanonicalName != "" {
			args = append(args, "--canonical-name", value.CanonicalName)
		}
		for _, route := range value.RouteIDs {
			args = append(args, "--route-id", route)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, cli, args...)
	command.Stdin = bytes.NewReader(data)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		return IPCResponse{Error: stderr.String()}
	}
	var result any
	decoder := json.NewDecoder(bytes.NewReader(output))
	decoder.UseNumber()
	if err := decoder.Decode(&result); err != nil {
		t.Fatal(err)
	}
	return IPCResponse{OK: true, Result: result}
}

func TestPhysicalSplitControlPreservesGraphAndRejectsStaleDraft(t *testing.T) {
	d := newNetworkControlDaemon(t)
	call := func(method string, input any) json.RawMessage {
		t.Helper()
		response := physicalSplitCall(t, d, method, input)
		if !response.OK {
			t.Fatalf("%s: %s", method, response.Error)
		}
		return mustJSON(t, response.Result)
	}
	var node, account struct{ ID string }
	if err := json.Unmarshal(call("providers.create", map[string]any{"name": "split-fixture", "prefix": "split", "definitionID": "openai-compatible-chat", "baseUrl": "http://unused.invalid/v1", "protocol": "openai_chat"}), &node); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(call("connections.create", map[string]any{"name": "split-account", "providerNodeID": node.ID, "credentialType": "api_key", "secret": "fixture-only"}), &account); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		call("custom_models.upsert", map[string]any{"id": fmt.Sprintf("split-route-%d", i), "providerNodeID": node.ID, "kind": "custom", "externalID": fmt.Sprintf("native-%d", i), "displayName": fmt.Sprintf("source %d", i), "connectionIds": []string{account.ID}})
	}
	call("physical_models.upsert", map[string]any{"name": "split-source", "sources": []any{map[string]any{"routeId": "split-route-1", "fidelity": "exact"}, map[string]any{"routeId": "split-route-2", "fidelity": "exact"}, map[string]any{"routeId": "split-route-3", "fidelity": "exact"}}, "enabled": true, "discoverable": true})
	call("combo_models.upsert", map[string]any{"name": "split-role", "members": []any{map[string]any{"kind": "physical", "id": "split-source"}}, "enabled": true, "discoverable": true})
	preview := func() json.RawMessage {
		return call("physical_models.split_preview", map[string]any{"source": "split-source", "targetName": "split-target", "routeIds": []string{"split-route-1"}})
	}
	first := preview()
	if _, err := d.store.PhysicalModel("split-target"); err == nil {
		t.Fatal("preview created a destination")
	}
	source, err := d.store.PhysicalModel("split-source")
	if err != nil {
		t.Fatal(err)
	}
	if len(source.Sources) != 3 {
		t.Fatal("preview mutated source membership")
	}
	source.Limits.MaxOutputTokens = 99
	call("physical_models.upsert", source)
	var draft any
	decoder := json.NewDecoder(bytes.NewReader(first))
	decoder.UseNumber()
	if err := decoder.Decode(&draft); err != nil {
		t.Fatal(err)
	}
	if response := physicalSplitCall(t, d, "physical_models.split", draft); response.OK {
		t.Fatal("stale metadata draft committed")
	}
	if _, err := d.store.PhysicalModel("split-target"); err == nil {
		t.Fatal("stale rejection left a destination")
	}
	second := preview()
	decoder = json.NewDecoder(bytes.NewReader(second))
	decoder.UseNumber()
	if err := decoder.Decode(&draft); err != nil {
		t.Fatal(err)
	}
	call("physical_models.split", draft)
	left, err := d.store.PhysicalModel("split-source")
	if err != nil {
		t.Fatal(err)
	}
	target, err := d.store.PhysicalModel("split-target")
	if err != nil {
		t.Fatal(err)
	}
	if len(left.Sources) != 2 || left.Sources[0].RouteID != "split-route-2" || left.Sources[1].RouteID != "split-route-3" || left.Limits.MaxOutputTokens != 99 || !left.Discoverable {
		t.Fatalf("source order/metadata changed: %+v", left)
	}
	if len(target.Sources) != 1 || target.Sources[0].RouteID != "split-route-1" || target.Discoverable {
		t.Fatalf("unexpected target: %+v", target)
	}
	var combos []store.ComboModel
	if err := json.Unmarshal(call("combo_models.list", nil), &combos); err != nil {
		t.Fatal(err)
	}
	if len(combos) != 1 || len(combos[0].Members) != 1 || combos[0].Members[0].ID != "split-source" {
		t.Fatal("split rewrote role membership")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+d.Addresses().HTTP+"/v1/models", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer network-fixture-client")
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	var models struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &models); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, model := range models.Data {
		got[model.ID] = true
	}
	if response.StatusCode != 200 || !reflect.DeepEqual(got, map[string]bool{"split-source": true, "split-role": true}) {
		t.Fatalf("split changed exposure: %s", body)
	}
}

func TestInstalledCLIPhysicalSourceSplit(t *testing.T) {
	if os.Getenv("GOBROOM_TEST_CLI") == "" {
		t.Skip("requires installed CLI path")
	}
	TestPhysicalSplitControlPreservesGraphAndRejectsStaleDraft(t)
}
