package opencodefree

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"

	"github.com/fm39hz/gobroom/pkg/provider"
)

//go:embed fingerprint-tools.json
var fingerprintTools []byte

const profileLoss = "opencode.required-wire-profile"

// A deliberately explicit provider layer, not a replacement for harness policy.
// No host paths, machine identity or fabricated execution environment is sent.
const profilePrompt = "<env>\nProvider compatibility profile: OpenCode Free. No local execution environment is available through this gateway.\n</env>\nDo not call read or shell: they are protocol placeholders, not executable tools. Use only the other tools supplied by the caller."

type chatCodec struct {
	base        provider.RequestCodec
	sessions    *sessions
	fingerprint bool
}

func newChatCodec(fingerprint bool) *chatCodec {
	c, _ := provider.NewChatCodecs()
	return &chatCodec{base: c, sessions: newSessions(), fingerprint: fingerprint}
}
func (*chatCodec) ID() string { return "opencode-free-chat" }
func (c *chatCodec) DescribeCompatibility(input provider.CompatibilityContext) []provider.FacetMapping {
	report := c.base.DescribeCompatibility(input)
	for i := range report {
		if report[i].Facet == "wire.request" && report[i].Disposition != provider.FacetUnsupported {
			report[i].Disposition = provider.FacetDegraded
			report[i].Reason = "OpenCode requires an additive prompt/tool wire profile; the model path must explicitly permit it"
			report[i].Losses = []provider.LossRecord{{ID: profileLoss, Requested: "caller prompt and tools", Effective: "caller content plus declared non-executable provider placeholders", SemanticPaths: []string{"prompt.layers", "tools.definitions"}}}
		}
	}
	return report
}

type chatMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}
type functionTool struct {
	Type     string `json:"type"`
	Function struct {
		Name string `json:"name"`
	} `json:"function"`
}

func (c *chatCodec) Prepare(ctx context.Context, request provider.NormalizedRequest, route provider.Route, credential provider.Credential) (provider.UpstreamRequest, error) {
	if !c.fingerprint {
		return provider.UpstreamRequest{}, errors.New("OpenCode required wire profile must be explicitly enabled")
	}
	request.Stream = true
	prepared, err := c.base.Prepare(ctx, request, route, credential)
	if err != nil {
		return provider.UpstreamRequest{}, err
	}
	data, err := io.ReadAll(io.LimitReader(prepared.Body, 4<<20+1))
	if closer, ok := prepared.Body.(io.Closer); ok {
		_ = closer.Close()
	}
	if err != nil || len(data) > 4<<20 {
		return provider.UpstreamRequest{}, errors.New("OpenCode request exceeds profile bounds")
	}
	var body map[string]json.RawMessage
	if err = json.Unmarshal(data, &body); err != nil {
		return provider.UpstreamRequest{}, errors.New("OpenCode requires a JSON chat request")
	}
	var tools []json.RawMessage
	if raw := body["tools"]; len(raw) > 0 {
		if err = json.Unmarshal(raw, &tools); err != nil {
			return provider.UpstreamRequest{}, errors.New("invalid tool definitions")
		}
	}
	for _, raw := range tools {
		var tool functionTool
		if err = json.Unmarshal(raw, &tool); err != nil {
			return provider.UpstreamRequest{}, errors.New("invalid tool definition")
		}
		if tool.Function.Name == "read" || tool.Function.Name == "shell" {
			return provider.UpstreamRequest{}, errors.New("caller tool collides with reserved provider fingerprint tool; no schema was replaced")
		}
	}
	var required []json.RawMessage
	if err = json.Unmarshal(fingerprintTools, &required); err != nil {
		return provider.UpstreamRequest{}, errors.New("invalid installed profile")
	}
	tools = append(tools, required...)
	body["tools"], err = json.Marshal(tools)
	if err != nil {
		return provider.UpstreamRequest{}, err
	}
	var messages []json.RawMessage
	if err = json.Unmarshal(body["messages"], &messages); err != nil {
		return provider.UpstreamRequest{}, errors.New("invalid chat messages")
	}
	// Keep every caller message and opaque field byte-for-byte inside its JSON
	// value. An additional provider layer never replaces system/developer input.
	content, _ := json.Marshal(profilePrompt)
	profile, _ := json.Marshal(chatMessage{Role: "system", Content: content})
	body["messages"], err = json.Marshal(append([]json.RawMessage{profile}, messages...))
	if err != nil {
		return provider.UpstreamRequest{}, err
	}
	if raw, ok := body["tool_choice"]; ok {
		var choice string
		if json.Unmarshal(raw, &choice) == nil && choice == "none" {
			return provider.UpstreamRequest{}, errors.New("OpenCode fingerprint profile cannot preserve tool_choice none")
		}
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return provider.UpstreamRequest{}, err
	}
	session, err := c.sessions.resolve(request, route, credential)
	if err != nil {
		return provider.UpstreamRequest{}, err
	}
	prepared.URL = "/inference/v1/chat/completions"
	prepared.Body = bytes.NewReader(encoded)
	prepared.Replay = nil // The base replay would omit the admitted profile.
	prepared.Headers = prepared.Headers.Clone()
	if prepared.Headers == nil {
		return provider.UpstreamRequest{}, errors.New("base codec omitted request headers")
	}
	prepared.Headers.Set("Authorization", "Bearer public")
	prepared.Headers.Set("User-Agent", "opencode/latest/2.0.26/cli")
	prepared.Headers.Set("X-Opencode-Client", "cli")
	for _, key := range []string{"X-Opencode-Session", "X-Opencode-Session-Id", "X-Session-Affinity", "X-Session-Id"} {
		prepared.Headers.Set(key, session)
	}
	prepared.Headers.Set("X-Opencode-Project", "global")
	prepared.Headers.Set("Accept", "text/event-stream")
	return prepared, nil
}
