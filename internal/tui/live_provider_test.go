package tui

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/fm39hz/gobroom/internal/daemon"
)

func TestTUIProviderWorkflowActions(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Error("selected connection credential was not applied")
			http.Error(w, "unauthorized", 401)
			return
		}
		if r.URL.Path == "/v1/models" {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"data":[{"id":"fixture-model"},{"id":"vendor/fixture-model:free"},{"id":"other-model"}]}`)
			return
		}
		var input struct {
			Model  string `json:"model"`
			Stream bool   `json:"stream"`
		}
		if r.URL.Path != "/v1/chat/completions" || json.NewDecoder(r.Body).Decode(&input) != nil || input.Model != "fixture-model" {
			t.Error("TUI configured a wrong upstream model or endpoint")
			http.Error(w, "wrong model", 400)
			return
		}
		if input.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: {\"id\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"Hello\"},\"finish_reason\":null}]}\n\ndata: {\"id\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"fixture","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"Hello"},"finish_reason":"stop"}]}`)
	}))
	defer upstream.Close()
	root, err := os.MkdirTemp("", "gb-tui-e2e-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	manifestDir := filepath.Join(root, "providers")
	if err := os.MkdirAll(manifestDir, 0700); err != nil {
		t.Fatal(err)
	}
	d := daemon.New(daemon.Config{DBPath: filepath.Join(root, "state.db"), IPCPath: filepath.Join(root, "ipc.sock"), ProviderManifestDir: manifestDir, ArtifactStoreDir: filepath.Join(root, "artifacts"), HTTPEnabled: true, HTTPAddr: "127.0.0.1:0"})
	if err := d.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		d.Stop(ctx)
	}()
	create := func(method string, input map[string]any) string {
		t.Helper()
		response, err := daemon.CallIPC(t.Context(), d.Addresses().IPC, daemon.IPCRequest{Method: method, Params: input})
		if err != nil {
			t.Fatalf("%s failed: %v", method, err)
		}
		data, _ := json.Marshal(response.Result)
		var result struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(data, &result) != nil || result.ID == "" {
			t.Fatalf("%s returned no identity", method)
		}
		return result.ID
	}
	nodeID := create("providers.create", map[string]any{"name": "Fixture provider", "prefix": "fixture", "definitionId": "openai-compatible-chat", "protocol": "openai_chat", "baseURL": upstream.URL + "/v1"})
	connectionID := create("connections.create", map[string]any{"providerNodeId": nodeID, "name": "Fixture account", "credentialType": "api_key", "secret": "fixture-key"})
	if _, err := daemon.CallIPC(t.Context(), d.Addresses().IPC, daemon.IPCRequest{Method: "providers.refresh_models", Params: map[string]any{"nodeId": nodeID, "connectionId": connectionID, "modelIds": []string{"vendor/fixture-model:free"}}}); err != nil {
		t.Fatal(err)
	}
	item := liveProviderCase{NodeID: nodeID, ConnectionID: connectionID, UpstreamID: "fixture-model", PhysicalName: "fixture-model", ComboName: "e2e-junior", Label: "deterministic"}
	client := &http.Client{Timeout: 5 * time.Second}
	runLiveProviderCase(t, d.Addresses().IPC, "http://"+d.Addresses().HTTP, client, item)
	response, err := daemon.CallIPC(t.Context(), d.Addresses().IPC, daemon.IPCRequest{Method: "physical_models.list"})
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(response.Result)
	var physicals []physicalModel
	if err := json.Unmarshal(encoded, &physicals); err != nil {
		t.Fatal(err)
	}
	var reviewed *physicalModel
	for i := range physicals {
		if physicals[i].Name == item.PhysicalName {
			reviewed = &physicals[i]
		} else if physicals[i].Discoverable {
			t.Fatal("reconciliation exposed an unreviewed model")
		}
	}
	if reviewed == nil || len(reviewed.Sources) != 1 {
		t.Fatal("provider acceptance silently included additional suggested upstream variants")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := d.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := d.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := livePublicChat(t, client, "http://"+d.Addresses().HTTP, item.ComboName, item.ConnectionID); err != nil {
		t.Fatalf("TUI-managed role failed after restart: %v", err)
	}
	runLiveProviderCase(t, d.Addresses().IPC, "http://"+d.Addresses().HTTP, client, item)
}

type liveProviderCase struct {
	ConnectionID string `json:"connectionId"`
	NodeID       string `json:"nodeId"`
	UpstreamID   string `json:"upstreamID"`
	PhysicalName string `json:"physicalName"`
	ComboName    string `json:"comboName"`
	Label        string `json:"label"`
	AllowDynamic bool   `json:"allowDynamicSources,omitempty"`
}

func TestLiveProviderTUIWorkflow(t *testing.T) {
	ipcPath := os.Getenv("GOBROOM_LIVE_IPC")
	casesPath := os.Getenv("GOBROOM_LIVE_CASES_FILE")
	if ipcPath == "" || casesPath == "" {
		t.Skip("set GOBROOM_LIVE_IPC and GOBROOM_LIVE_CASES_FILE to run live provider acceptance")
	}
	encoded, err := os.ReadFile(casesPath)
	if err != nil {
		t.Fatal("could not read live case file")
	}
	var cases []liveProviderCase
	if err := json.Unmarshal(encoded, &cases); err != nil || len(cases) == 0 {
		t.Fatal("live case file must contain a nonempty JSON array of typed cases")
	}
	baseURL := strings.TrimRight(os.Getenv("GOBROOM_LIVE_HTTP"), "/")
	if baseURL == "" {
		baseURL = "http://127.0.0.1:2712"
	}
	client := &http.Client{Timeout: 90 * time.Second}
	for index, item := range cases {
		label := item.Label
		if label == "" {
			label = fmt.Sprintf("case-%d", index+1)
		}
		t.Run(label, func(t *testing.T) {
			if item.ConnectionID == "" || item.NodeID == "" || item.UpstreamID == "" || item.PhysicalName == "" || item.ComboName == "" {
				t.Fatal("live case is missing a required field")
			}
			runLiveProviderCase(t, ipcPath, baseURL, client, item)
		})
	}
}

func runLiveProviderCase(t *testing.T, ipcPath, baseURL string, client *http.Client, item liveProviderCase) {
	t.Helper()
	model := newApp(ipcPath)
	model.width, model.height = 140, 45
	model.resize()
	model, _ = liveTUIKey(t, model, tea.KeyPressMsg{Code: '1', Text: "1"})
	for _, section := range []sectionID{sectionProviders, sectionConnections, sectionModels, sectionDiscovered, sectionPhysical, sectionComboModels} {
		message := model.fetch(section)()
		updated, _ := model.Update(message)
		model = updated.(*app)
	}
	for index, row := range model.active().items {
		if row.key == item.NodeID {
			model.active().list.Select(index)
		}
	}
	model, _ = liveTUIKey(t, model, tea.KeyPressMsg{Code: tea.KeyEnter})
	connectionIndex := -1
	for index, row := range model.active().items {
		value, ok := row.payload.(connection)
		if ok && value.ID == item.ConnectionID && value.ProviderNodeID == item.NodeID {
			connectionIndex = index
			break
		}
	}
	if connectionIndex < 0 {
		t.Fatal("configured connection was not available through TUI IPC")
	}
	model.active().list.Select(connectionIndex)
	var command tea.Cmd
	model, command = liveTUIKey(t, model, tea.KeyPressMsg{Code: 'i', Text: "i"})
	model = liveTUICommand(t, model, command)
	foundTarget := false
	for _, candidate := range model.importPreview.Models {
		foundTarget = foundTarget || candidate.ID == item.UpstreamID
	}
	if !foundTarget {
		t.Fatal("TUI model preview did not include the configured upstream ID")
	}
	model, _ = liveTUIKey(t, model, tea.KeyPressMsg{Code: 'A', Text: "A"})
	model, _ = liveTUIKey(t, model, tea.KeyPressMsg{Code: '/', Text: "/"})
	for _, character := range item.UpstreamID {
		model, _ = liveTUIKey(t, model, tea.KeyPressMsg{Code: character, Text: string(character)})
	}
	model, _ = liveTUIKey(t, model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if row, ok := model.importPicker.SelectedItem().(entry); !ok || row.key != item.UpstreamID {
		t.Fatal("TUI import filter did not select the configured upstream ID")
	}
	model, _ = liveTUIKey(t, model, tea.KeyPressMsg{Code: tea.KeySpace})
	model, command = liveTUIKey(t, model, tea.KeyPressMsg{Code: tea.KeyEnter})
	model = liveTUICommand(t, model, command)
	t.Logf("%s: selected model imported through TUI", item.Label)

	model, _ = liveTUIKey(t, model, tea.KeyPressMsg{Code: tea.KeyEnter})
	routeIndex := -1
	for index, row := range model.workspace.items {
		route, ok := row.payload.(discoveredRoute)
		if ok && route.ExternalID == item.UpstreamID && route.ProviderNodeID == item.NodeID {
			routeIndex = index
			break
		}
	}
	if routeIndex < 0 {
		t.Fatal("imported upstream route was not available inside its account")
	}
	selectedRouteID := model.workspace.items[routeIndex].payload.(discoveredRoute).ID
	model = liveFilterSelect(t, model, item.UpstreamID, func(row entry) bool {
		route, ok := row.payload.(discoveredRoute)
		return ok && route.ID == selectedRouteID && route.ExternalID == item.UpstreamID && route.ProviderNodeID == item.NodeID
	})
	model, command = liveTUIKey(t, model, tea.KeyPressMsg{Code: 'c', Text: "c"})
	if command != nil || model.form == nil || model.form.method != "physical_models.upsert" {
		t.Fatal("TUI did not open the Physical source review")
	}
	if model.form.fields[0].key == "name" {
		model = liveReplaceActiveField(t, model, item.PhysicalName)
	} else if model.form.extra["name"] != item.PhysicalName {
		t.Fatal("Physical suggestion matched a different existing identity; review it manually")
	}
	if item.AllowDynamic {
		for steps := 0; steps < len(model.form.fields) && model.form.active != formFieldIndex(model.form, "allowDynamicSources"); steps++ {
			if model.form.active == formFieldIndex(model.form, moreField.key) {
				model, _ = liveTUIKey(t, model, tea.KeyPressMsg{Code: tea.KeySpace})
			}
			model, _ = liveTUIKey(t, model, tea.KeyPressMsg{Code: tea.KeyDown})
		}
		if model.form.inputs[model.form.active].Value() != "true" {
			model, _ = liveTUIKey(t, model, tea.KeyPressMsg{Code: tea.KeySpace})
		}
	}
	model, command = liveTUIKey(t, model, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	model = liveTUICommand(t, model, command)

	model, _ = liveTUIKey(t, model, tea.KeyPressMsg{Code: '2', Text: "2"})
	physicalIndex := liveFindModelRow(model.active().items, item.PhysicalName, "physical")
	if physicalIndex < 0 {
		t.Fatal("saved Physical model was not listed in the TUI")
	}
	model = liveFilterSelect(t, model, item.PhysicalName, func(row entry) bool {
		return row.modelRef == item.PhysicalName && row.modelKind == "physical"
	})
	// Identity suggestions intentionally include equivalent catalog sources.
	// A per-provider acceptance must explicitly review that set and retain only
	// its chosen upstream, so paid/free aliases cannot mask each other's result.
	model, _ = liveTUIKey(t, model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.mode != modeBrowse || model.workspace == nil || model.workspace.physical == nil {
		t.Fatal("TUI did not open Physical source editing")
	}
	for len(model.workspace.items) > 0 {
		model, _ = liveTUIKey(t, model, tea.KeyPressMsg{Code: 'd', Text: "d"})
	}
	model, _ = liveTUIKey(t, model, tea.KeyPressMsg{Code: 'a', Text: "a"})
	model, _ = liveTUIKey(t, model, tea.KeyPressMsg{Code: tea.KeyEnter})
	model = liveFilterSelect(t, model, item.UpstreamID, func(row entry) bool {
		route, ok := row.payload.(discoveredRoute)
		return ok && route.ID == selectedRouteID
	})
	model, command = liveTUIKey(t, model, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	model = liveTUICommand(t, model, command)
	model, _ = liveTUIKey(t, model, tea.KeyPressMsg{Code: tea.KeyEscape})
	model, command = liveTUIKey(t, model, tea.KeyPressMsg{Code: 'c', Text: "c"})
	if model.form == nil || model.form.method != "combo_models.upsert" {
		t.Fatal("TUI did not open Combo creation from the selected Physical model")
	}
	model = liveReplaceActiveField(t, model, item.ComboName)
	model, command = liveTUIKey(t, model, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	model = liveTUICommand(t, model, command)
	model, _ = liveTUIKey(t, model, tea.KeyPressMsg{Code: ']', Text: "]"})
	comboIndex := liveFindModelRow(model.active().items, item.ComboName, "combo")
	if comboIndex < 0 {
		t.Fatal("saved Combo was not listed in the TUI")
	}
	model = liveFilterSelect(t, model, item.ComboName, func(row entry) bool {
		return row.modelRef == item.ComboName && row.modelKind == "combo"
	})
	model, command = liveTUIKey(t, model, tea.KeyPressMsg{Code: 'p', Text: "p"})
	model = liveTUICommand(t, model, command)

	if err := livePublicModels(t, client, baseURL, item.ComboName); err != nil {
		t.Fatalf("public model list acceptance failed: %v", err)
	}
	t.Logf("%s: Physical and exposed Combo saved through TUI; /v1/models verified", item.Label)
	if err := livePublicChat(t, client, baseURL, item.ComboName, item.ConnectionID); err != nil {
		t.Fatalf("public chat acceptance failed: %v", err)
	}
	t.Logf("live provider case %q succeeded: imported, exposed, JSON and SSE chat returned assistant output", item.Label)
}

func liveTUIKey(t *testing.T, model *app, key tea.KeyPressMsg) (*app, tea.Cmd) {
	t.Helper()
	updated, command := model.Update(key)
	result, ok := updated.(*app)
	if !ok {
		t.Fatal("TUI key update returned an unexpected model")
	}
	return result, command
}

func liveReplaceActiveField(t *testing.T, model *app, value string) *app {
	t.Helper()
	if model.form == nil || model.form.active < 0 || model.form.active >= len(model.form.inputs) {
		t.Fatal("TUI form has no active text field")
	}
	model, _ = liveTUIKey(t, model, tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	model, _ = liveTUIKey(t, model, tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl})
	for _, character := range value {
		model, _ = liveTUIKey(t, model, tea.KeyPressMsg{Code: character, Text: string(character)})
	}
	return model
}

func liveFilterSelect(t *testing.T, model *app, query string, matches func(entry) bool) *app {
	t.Helper()
	model, _ = liveTUIKey(t, model, tea.KeyPressMsg{Code: '/', Text: "/"})
	for _, character := range query {
		model, _ = liveTUIKey(t, model, tea.KeyPressMsg{Code: character, Text: string(character)})
	}
	model, _ = liveTUIKey(t, model, tea.KeyPressMsg{Code: tea.KeyEnter})
	row := model.selectedEntry()
	if row == nil || !matches(*row) {
		t.Fatalf("TUI filter did not focus the requested catalog entry: query=%q got=%+v", query, row)
	}
	model, _ = liveTUIKey(t, model, tea.KeyPressMsg{Code: tea.KeySpace})
	return model
}

func liveTUICommand(t *testing.T, model *app, command tea.Cmd) *app {
	t.Helper()
	if command == nil {
		t.Fatal("TUI action did not produce a daemon IPC command")
	}
	message := command()
	if action, ok := message.(actionMsg); ok && action.err != nil {
		t.Fatalf("TUI daemon action %s failed", action.method)
	}
	updated, refresh := model.Update(message)
	model, ok := updated.(*app)
	if !ok {
		t.Fatal("TUI IPC response returned an unexpected model")
	}
	if refresh == nil {
		return model
	}
	var commands []tea.Cmd
	switch value := refresh().(type) {
	case tea.BatchMsg:
		commands = []tea.Cmd(value)
	default:
		commands = []tea.Cmd{func() tea.Msg { return value }}
	}
	for _, next := range commands {
		if next == nil {
			continue
		}
		result := next()
		if batch, ok := result.(tea.BatchMsg); ok {
			for _, child := range batch {
				if child == nil {
					continue
				}
				fetched, ok := child().(fetchMsg)
				if !ok || fetched.err != nil {
					t.Fatal("TUI refresh after daemon action failed")
				}
				updated, _ := model.Update(fetched)
				model = updated.(*app)
			}
			continue
		}
		fetched, ok := result.(fetchMsg)
		if !ok || fetched.err != nil {
			t.Fatal("TUI refresh after daemon action failed")
		}
		updated, _ := model.Update(fetched)
		model = updated.(*app)
	}
	return model
}

func liveFindModelRow(rows []entry, name, kind string) int {
	for index, row := range rows {
		if row.modelRef == name && row.modelKind == kind {
			return index
		}
	}
	return -1
}

func livePublicChat(t *testing.T, client *http.Client, baseURL, model, connectionID string) error {
	t.Helper()
	for _, requestCase := range []struct {
		stream    bool
		maxTokens int
	}{
		{stream: false, maxTokens: 64},
		{stream: true, maxTokens: 128},
	} {
		payload, _ := json.Marshal(map[string]any{"model": model, "stream": requestCase.stream, "max_tokens": requestCase.maxTokens, "messages": []map[string]string{{"role": "user", "content": "Reply with a short greeting."}}})
		request, err := http.NewRequest(http.MethodPost, baseURL+"/v1/chat/completions", bytes.NewReader(payload))
		if err != nil {
			return err
		}
		request.Header.Set("Content-Type", "application/json")
		// A Physical can legitimately group the same model across providers.
		// Pin this acceptance request so another account cannot mask failure.
		request.Header.Set("X-Connection-Id", connectionID)
		liveAuth(request)
		response, err := client.Do(request)
		if err != nil {
			return fmt.Errorf("request failed")
		}
		body, readErr := io.ReadAll(io.LimitReader(response.Body, 1<<20))
		_ = response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Errorf("public chat stream=%t returned HTTP status %d", requestCase.stream, response.StatusCode)
			return fmt.Errorf("public chat stage failed")
		}
		if readErr != nil {
			return fmt.Errorf("HTTP request was unsuccessful")
		}
		if requestCase.stream {
			var output strings.Builder
			done, terminal := 0, false
			scanner := bufio.NewScanner(bytes.NewReader(body))
			scanner.Buffer(make([]byte, 4096), 1<<20)
			for scanner.Scan() {
				data, ok := strings.CutPrefix(scanner.Text(), "data:")
				if !ok {
					continue
				}
				data = strings.TrimSpace(data)
				if data == "[DONE]" {
					done++
					continue
				}
				var chunk struct {
					Choices []struct {
						Delta struct {
							Content string `json:"content"`
						} `json:"delta"`
						FinishReason *string `json:"finish_reason"`
					} `json:"choices"`
				}
				if json.Unmarshal([]byte(data), &chunk) != nil {
					return fmt.Errorf("SSE contained an invalid JSON chunk")
				}
				for _, choice := range chunk.Choices {
					output.WriteString(choice.Delta.Content)
					terminal = terminal || (choice.FinishReason != nil && *choice.FinishReason == "stop")
				}
			}
			if scanner.Err() != nil || strings.TrimSpace(output.String()) == "" || done != 1 || !terminal {
				return fmt.Errorf("SSE response lacked output or terminal markers")
			}
			continue
		}
		var decoded struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
		}
		if json.Unmarshal(body, &decoded) != nil || len(decoded.Choices) == 0 || strings.TrimSpace(decoded.Choices[0].Message.Content) == "" || decoded.Choices[0].FinishReason != "stop" {
			return fmt.Errorf("JSON response lacked assistant output or terminal finish reason")
		}
	}
	return nil
}

func livePublicModels(t *testing.T, client *http.Client, baseURL, model string) error {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, baseURL+"/v1/models", nil)
	if err != nil {
		return fmt.Errorf("request could not be created")
	}
	liveAuth(request)
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("request failed")
	}
	defer response.Body.Close()
	var decoded struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if response.StatusCode != http.StatusOK || json.NewDecoder(response.Body).Decode(&decoded) != nil {
		return fmt.Errorf("model list request was unsuccessful")
	}
	for _, item := range decoded.Data {
		if item.ID == model {
			return nil
		}
	}
	return fmt.Errorf("exposed role was missing")
}

func liveAuth(request *http.Request) {
	token := os.Getenv("GOBROOM_LIVE_TOKEN")
	if token == "" {
		token = os.Getenv("GOBROOM_HTTP_TOKEN")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
}
