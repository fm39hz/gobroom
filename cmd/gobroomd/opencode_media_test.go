package main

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
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/daemon"
)

func TestStockOpenCodeImageCapabilityCells(t *testing.T) {
	imageBytes := func() []byte {
		var encoded bytes.Buffer
		pixel := image.NewNRGBA(image.Rect(0, 0, 1, 1))
		pixel.SetNRGBA(0, 0, color.NRGBA{R: 0x42, G: 0x8a, B: 0xf5, A: 0xff})
		if err := png.Encode(&encoded, pixel); err != nil {
			t.Fatalf("encode PNG fixture: %v", err)
		}
		return encoded.Bytes()
	}()
	imageDataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(imageBytes)
	type upstreamMessage struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	type upstreamRequest struct {
		Model    string            `json:"model"`
		Stream   bool              `json:"stream"`
		Messages []upstreamMessage `json:"messages"`
	}
	type contentPart struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		ImageURL struct {
			URL string `json:"url"`
		} `json:"image_url"`
	}

	for _, tc := range []struct {
		name           string
		inventory      string
		customModel    bool
		wantDispatch   bool
		wantPublicText string
		wantUpstreamID string
	}{
		{
			name:         "discovered native image",
			inventory:    `{"data":[{"id":"glm-5.3-flash-free","modalities":{"input":["text","image/png"]}}]}`,
			wantDispatch: true, wantPublicText: "image received", wantUpstreamID: "glm-5.3-flash-free",
		},
		{
			name:      "discovered unknown image",
			inventory: `{"data":[{"id":"glm-5.3-flash-free"}]}`,
		},
		{
			name:      "discovered image format mismatch",
			inventory: `{"data":[{"id":"glm-5.3-flash-free","modalities":{"input":["text","image/jpeg"]}}]}`,
		},
		{
			name:        "custom explicitly unsupported image",
			customModel: true, wantUpstreamID: "explicit-image-negative-model",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var dispatches atomic.Int32
			observed := make(chan upstreamRequest, 1)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/zen/v1/models" {
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, tc.inventory)
					return
				}
				if r.URL.Path != "/inference/v1/chat/completions" {
					http.Error(w, "unexpected upstream path", http.StatusBadRequest)
					return
				}
				dispatches.Add(1)
				var got upstreamRequest
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
					t.Errorf("decode upstream request: %v", err)
					http.Error(w, "invalid upstream JSON", http.StatusBadRequest)
					return
				}
				select {
				case observed <- got:
				default:
					t.Error("unexpected duplicate inference dispatch")
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"image received\"}}]}\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			}))
			defer upstream.Close()

			root := t.TempDir()
			cfg := daemon.Config{
				DBPath: filepath.Join(root, "state.db"), IPCPath: filepath.Join(root, "run.sock"),
				HTTPEnabled: true, HTTPAddr: "127.0.0.1:0",
			}
			d := newDaemon(cfg)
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
			call := func(method string, params map[string]any) json.RawMessage {
				t.Helper()
				response, err := daemon.CallIPC(t.Context(), cfg.IPCPath, daemon.IPCRequest{Method: method, Params: params})
				if err != nil || !response.OK {
					t.Fatalf("%s: %v %s", method, err, response.Error)
				}
				encoded, err := json.Marshal(response.Result)
				if err != nil {
					t.Fatal(err)
				}
				return encoded
			}
			var node, connection struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(call("providers.create", map[string]any{
				"name": "OpenCode media fixture", "prefix": "ocm", "definitionID": "opencode",
				"baseUrl": upstream.URL, "protocol": "openai_chat", "modelsPath": "/zen/v1/models",
			}), &node); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(call("connections.create", map[string]any{
				"providerNodeID": node.ID, "name": "public", "credentialType": "none",
			}), &connection); err != nil {
				t.Fatal(err)
			}
			call("network_profiles.upsert", map[string]any{
				"id": "media-wire", "name": "fixture transport",
				"transport": map[string]any{"kind": "network_transport", "id": "fingerprint-http", "contractVersion": 1},
				"options":   map[string]any{"mode": "direct"}, "enabled": true,
			})
			call("network_assignments.set", map[string]any{"connectionID": connection.ID, "profileID": "media-wire"})

			var routeID string
			if tc.customModel {
				var custom struct {
					ID      string `json:"id"`
					Profile struct {
						InputImage struct {
							State string `json:"state"`
						} `json:"input.image"`
					} `json:"profile"`
				}
				if err := json.Unmarshal(call("custom_models.upsert", map[string]any{
					"id": "explicit-image-negative-route", "providerNodeID": node.ID,
					"kind": "custom", "externalID": tc.wantUpstreamID,
					"displayName": "Explicit image negative fixture", "connectionIds": []string{connection.ID},
					"profile": map[string]any{"input.image": map[string]any{"state": "unsupported"}},
				}), &custom); err != nil {
					t.Fatal(err)
				}
				if custom.Profile.InputImage.State != "unsupported" {
					t.Fatalf("custom model input.image profile=%q, want unsupported", custom.Profile.InputImage.State)
				}
				routeID = custom.ID
			} else {
				call("providers.refresh_models", map[string]any{"nodeID": node.ID, "connectionID": connection.ID})
				var models []struct {
					ID string `json:"id"`
				}
				if err := json.Unmarshal(call("models.list", nil), &models); err != nil || len(models) != 1 {
					t.Fatalf("discovered models=%d err=%v", len(models), err)
				}
				routeID = models[0].ID
			}
			physicalID := "media-physical"
			comboID := "media-public"
			call("physical_models.upsert", map[string]any{
				"name":       physicalID,
				"sources":    []any{map[string]any{"routeId": routeID, "fidelity": "exact"}},
				"enabled":    true,
				"lossPolicy": map[string]any{"allow": []string{"opencode.required-wire-profile"}},
			})
			call("combo_models.upsert", map[string]any{
				"name":    comboID,
				"members": []any{map[string]any{"kind": "physical", "id": physicalID}},
				"enabled": true, "discoverable": true,
			})
			if !tc.wantDispatch {
				var explanations []struct {
					Route struct {
						ID string `json:"id"`
					} `json:"route"`
					Usable bool `json:"usable"`
				}
				if err := json.Unmarshal(call("routes.explain", map[string]any{"model": comboID}), &explanations); err != nil {
					t.Fatal(err)
				}
				if len(explanations) != 1 || explanations[0].Route.ID == "" || !explanations[0].Usable {
					t.Fatalf("public model route is not exactly one usable route before image admission: %+v", explanations)
				}
			}

			payload, err := json.Marshal(map[string]any{
				"model": comboID,
				"messages": []any{map[string]any{
					"role": "user",
					"content": []any{
						map[string]any{"type": "text", "text": "Describe this image."},
						map[string]any{"type": "image_url", "image_url": map[string]any{"url": imageDataURI}},
					},
				}},
				"stream": true,
			})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodPost,
				"http://"+d.Addresses().HTTP+"/v1/chat/completions", bytes.NewReader(payload))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			responseBody, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantDispatch {
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("native image request status=%d body=%s", resp.StatusCode, responseBody)
				}
				got := receiveOpenCodeFixture(t, observed)
				if got.Model != tc.wantUpstreamID || !got.Stream {
					t.Fatalf("upstream model/stream=%q/%t", got.Model, got.Stream)
				}
				var callerMessage *upstreamMessage
				for i := range got.Messages {
					if got.Messages[i].Role == "user" {
						callerMessage = &got.Messages[i]
						break
					}
				}
				if callerMessage == nil {
					t.Fatal("upstream request omitted caller user message")
				}
				var parts []contentPart
				if err := json.Unmarshal(callerMessage.Content, &parts); err != nil {
					t.Fatalf("decode upstream user content: %v: %s", err, callerMessage.Content)
				}
				wantParts := []contentPart{{Type: "text", Text: "Describe this image."}, {Type: "image_url"}}
				wantParts[1].ImageURL.URL = imageDataURI
				if !reflect.DeepEqual(parts, wantParts) {
					t.Fatalf("upstream media content changed: got=%+v want=%+v", parts, wantParts)
				}
				publicChunks := decodeOpenCodeFixtureStream(t, responseBody)
				var publicText string
				for _, chunk := range publicChunks {
					for _, choice := range chunk.Choices {
						publicText += choice.Delta.Content
					}
				}
				if publicText != tc.wantPublicText {
					t.Fatalf("public response=%q want %q", publicText, tc.wantPublicText)
				}
			} else {
				if resp.StatusCode < http.StatusBadRequest {
					t.Fatalf("image request was accepted: %d %s", resp.StatusCode, responseBody)
				}
				if got := dispatches.Load(); got != 0 {
					t.Fatalf("rejected image request reached upstream: dispatches=%d", got)
				}
			}
			if tc.wantDispatch && dispatches.Load() != 1 {
				t.Fatalf("native image inference dispatches=%d want 1", dispatches.Load())
			}
		})
	}
}
