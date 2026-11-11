package externalprovider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/pkg/provider"
)

const imageFormatsDefinitionID = "example-image-formats-openai-chat"

func imageFormatsModule() provider.RuntimeModule {
	return provider.RuntimeModuleFunc{Name: "example.image-formats", Version: "1", HostContractVersion: provider.RuntimeModuleHostContractVersion, Init: func(runtime *provider.RuntimeRegistry) error {
		definition, ok := runtime.Primitives.Definition(provider.ProviderDefinitionRef("openai-compatible-chat", 1))
		if !ok {
			return io.ErrUnexpectedEOF
		}
		definition.ID = imageFormatsDefinitionID
		return runtime.Primitives.RegisterDefinition(definition)
	}}
}

func TestIndependentImageFormatAdmission(t *testing.T) { runIndependentImageFormatAdmission(t, "") }

func TestInstalledCLIImageFormatAdmission(t *testing.T) {
	cli := os.Getenv("GOBROOM_TEST_CLI")
	if cli == "" {
		t.Skip("dedicated installed gate requires GOBROOM_TEST_CLI")
	}
	runIndependentImageFormatAdmission(t, cli)
}

func runIndependentImageFormatAdmission(t *testing.T, cli string) {
	runImageFormatAdmission(t, cli, func(t *testing.T) imageFormatHost {
		host := newPortabilityHost(t, imageFormatsModule())
		return imageFormatHost{IPCPath: host.config.IPCPath, ChatURL: "http://" + host.service.Addresses().HTTP + "/v1/chat/completions", Token: host.config.HTTPToken}
	})
}

type imageFormatHost struct{ IPCPath, ChatURL, Token string }

func runImageFormatAdmission(t *testing.T, cli string, startHost func(*testing.T) imageFormatHost) {
	t.Helper()
	var mu sync.Mutex
	var reached []string
	var remoteFetches atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		remoteFetches.Add(1)
		http.Error(w, "remote media must not be fetched", http.StatusBadGateway)
	}))
	t.Cleanup(remote.Close)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			http.Error(w, "unexpected request", http.StatusNotFound)
			return
		}
		var body struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode upstream body: %v", err)
			http.Error(w, "bad body", 400)
			return
		}
		mu.Lock()
		reached = append(reached, body.Model)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"image-format-proof","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"accepted"},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(upstream.Close)
	host := startHost(t)
	call := func(method string, params map[string]any) json.RawMessage {
		return portabilityOK(t, host.IPCPath, method, params)
	}
	var pngData bytes.Buffer
	pixel := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	pixel.SetNRGBA(0, 0, color.NRGBA{R: 20, G: 80, B: 160, A: 255})
	if err := png.Encode(&pngData, pixel); err != nil {
		t.Fatal(err)
	}
	dataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngData.Bytes())
	// Independently compiled modules use the same typed contract for their own
	// operation compilers; they do not need internal imports or a URI parser.
	facts, err := provider.CompileImageInputRequirements(provider.NormalizedRequest{Messages: []provider.Message{{Role: "user", Content: []provider.ContentPart{{Type: "image", URL: dataURI}}}}})
	if err != nil || len(facts) != 1 || facts[0].Ref != provider.ImageInputFeatureRef() {
		t.Fatalf("public image compiler contract: facts=%+v err=%v", facts, err)
	}
	var imageConstraint provider.ImageInputConstraints
	if err := json.Unmarshal(facts[0].Constraints, &imageConstraint); err != nil || len(imageConstraint.MediaTypes) != 1 || imageConstraint.MediaTypes[0] != "image/png" || imageConstraint.Unknown {
		t.Fatalf("public MIME fact binding failed: %+v err=%v", imageConstraint, err)
	}
	type idResult struct {
		ID string `json:"ID"`
	}
	roles := []struct{ name, format string }{{"image-png-role", "image/png"}, {"image-jpeg-role", "image/jpeg"}}
	for _, role := range roles {
		var node, connection idResult
		if err := json.Unmarshal(call("providers.create", map[string]any{"name": role.name, "prefix": role.name, "baseUrl": upstream.URL + "/v1", "protocol": "openai_chat", "definitionID": imageFormatsDefinitionID}), &node); err != nil || node.ID == "" {
			t.Fatalf("create provider %s: id=%q err=%v", role.name, node.ID, err)
		}
		if err := json.Unmarshal(call("connections.create", map[string]any{"providerNodeID": node.ID, "name": role.name, "credentialType": "api_key", "secret": "image-format-key"}), &connection); err != nil || connection.ID == "" {
			t.Fatalf("create connection %s: id=%q err=%v", role.name, connection.ID, err)
		}
		routeID := role.name + "-route"
		call("custom_models.upsert", map[string]any{"id": routeID, "providerNodeID": node.ID, "kind": "custom", "externalID": role.name + "-upstream", "displayName": role.name, "connectionIds": []string{connection.ID}, "profile": map[string]any{"input.image": map[string]any{"state": "native", "formats": []string{role.format}}}})
		physical := role.name + "-physical"
		call("physical_models.upsert", map[string]any{"name": physical, "identity": map[string]any{"canonicalName": role.name}, "sources": []map[string]any{{"routeId": routeID, "fidelity": "exact"}}, "enabled": true})
		call("combo_models.upsert", map[string]any{"name": role.name, "members": []map[string]any{{"kind": "physical", "id": physical}}, "enabled": true, "discoverable": true})
	}
	call("combo_models.upsert", map[string]any{"name": "image-format-fallback", "members": []map[string]any{{"kind": "physical", "id": "image-jpeg-role-physical"}, {"kind": "physical", "id": "image-png-role-physical"}}, "enabled": true, "discoverable": true})
	requestFor := func(model, url string) []byte {
		b, err := json.Marshal(map[string]any{"model": model, "messages": []any{map[string]any{"role": "user", "content": []any{map[string]any{"type": "image_url", "image_url": map[string]any{"url": url}}}}}})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	request := func(body []byte) (int, string) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, host.ChatURL, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+host.Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, string(data)
	}
	pngRequest := requestFor("image-png-role", dataURI)
	if status, response := request(pngRequest); status != http.StatusOK {
		t.Fatalf("PNG role response status=%d body=%s", status, response)
	} else {
		var completion struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(response), &completion); err != nil || len(completion.Choices) != 1 || completion.Choices[0].Message.Content != "accepted" || completion.Choices[0].FinishReason != "stop" {
			t.Fatalf("invalid successful completion: %s err=%v", response, err)
		}
	}
	if status, response := request(requestFor("image-jpeg-role", dataURI)); status >= 200 && status < 300 {
		t.Fatalf("JPEG-only role admitted PNG image: status=%d body=%s", status, response)
	}
	if status, response := request(requestFor("image-format-fallback", dataURI)); status != http.StatusOK {
		t.Fatalf("Combo did not skip its incompatible leading source: status=%d body=%s", status, response)
	}
	if status, response := request(requestFor("image-png-role", remote.URL+"/image.png")); status >= 200 && status < 300 {
		t.Fatalf("finite PNG role admitted unknown remote image: status=%d body=%s", status, response)
	}
	mu.Lock()
	got := append([]string(nil), reached...)
	mu.Unlock()
	if len(got) != 2 || got[0] != "image-png-role-upstream" || got[1] != "image-png-role-upstream" {
		t.Fatalf("upstream dispatches=%v, want only matching PNG source for direct role and Combo", got)
	}
	if remoteFetches.Load() != 0 {
		t.Fatal("format admission fetched an untrusted remote image")
	}
	if cli != "" {
		requestFile := filepath.Join(t.TempDir(), "image-request.json")
		for _, tc := range []struct {
			model        string
			wantEligible bool
		}{{"image-png-role", true}, {"image-jpeg-role", false}} {
			if err := os.WriteFile(requestFile, requestFor(tc.model, dataURI), 0o600); err != nil {
				t.Fatal(err)
			}
			out := portabilityCLI(t, cli, host.IPCPath, nil, "route-explain", "--model", tc.model, "--request-file", requestFile)
			var rows []struct {
				Route struct {
					ID            string `json:"id"`
					ExternalModel string `json:"externalModel"`
				} `json:"route"`
				Usable        bool `json:"usable"`
				Compatibility []struct {
					RouteID    string `json:"routeId"`
					Compatible bool   `json:"compatible"`
				} `json:"compatibility"`
			}
			if err := json.Unmarshal(out, &rows); err != nil {
				t.Fatalf("decode route-explain for %s: %v: %s", tc.model, err, out)
			}
			if len(rows) != 1 || rows[0].Route.ID == "" || rows[0].Route.ExternalModel != tc.model+"-upstream" || len(rows[0].Compatibility) != 1 || rows[0].Compatibility[0].RouteID != rows[0].Route.ID {
				t.Fatalf("CLI omitted the exact configured source/compatibility path: %s", out)
			}
			admitted := false
			for _, row := range rows {
				if row.Route.ID != "" && row.Route.ExternalModel == tc.model+"-upstream" && row.Usable {
					for _, compatibility := range row.Compatibility {
						if compatibility.RouteID == row.Route.ID && compatibility.Compatible {
							admitted = true
						}
					}
				}
			}
			if admitted != tc.wantEligible {
				t.Errorf("installed CLI route-explain model=%s admitted=%v want=%v output=%s", tc.model, admitted, tc.wantEligible, out)
			}
		}
	}
}
