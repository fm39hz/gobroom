package codex

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/fm39hz/gobroom/pkg/provider"
)

type requestOptions struct {
	Version    string `json:"version,omitempty"`
	UserAgent  string `json:"userAgent,omitempty"`
	Originator string `json:"originator,omitempty"`
}
type requestCodec struct {
	base    provider.RequestCodec
	options requestOptions
}

func newRequestCodec() *requestCodec {
	base, _ := provider.NewResponsesCodecs()
	return &requestCodec{base: base, options: requestOptions{Version: "0.159.0", UserAgent: "codex_cli_rs/0.159.0", Originator: "codex_cli_rs"}}
}
func (*requestCodec) ID() string { return "codex-responses-json" }

const outputLimitLoss = "codex.output-limit-unavailable"
const systemRoleLoss = "codex.system-role-demotion"

func requiresSystemMapping(request provider.NormalizedRequest) bool {
	for _, layer := range request.Prompt.Layers {
		if layer.Role == "system" {
			return true
		}
	}
	for _, message := range request.Messages {
		if message.Role == "system" {
			return true
		}
	}
	return false
}

func unsupportedSampling(request provider.NormalizedRequest) bool {
	if request.Generation.Temperature != nil || request.Generation.TopP != nil || len(request.Generation.StopSequences) > 0 {
		return true
	}
	for _, key := range []string{"temperature", "top_p", "stop"} {
		if value, ok := request.Raw[key]; ok && value != nil {
			return true
		}
	}
	return false
}

func outputLimitRequest(request provider.NormalizedRequest) map[string]any {
	values := map[string]any{}
	if request.Generation.MaxOutputTokens != nil {
		values["maxOutputTokens"] = *request.Generation.MaxOutputTokens
	}
	for _, key := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens"} {
		if value, ok := request.Raw[key]; ok && value != nil {
			values[key] = value
		}
	}
	return values
}

func (c *requestCodec) DescribeCompatibility(input provider.CompatibilityContext) []provider.FacetMapping {
	report := c.base.DescribeCompatibility(input)
	if requiresSystemMapping(input.Request) {
		for i := range report {
			if report[i].Facet == "prompt.layers" && report[i].Disposition != provider.FacetUnsupported && report[i].Disposition != provider.FacetUnknown {
				report[i].Disposition = provider.FacetDegraded
				report[i].Reason = "Codex accepts developer instructions instead of system message roles; explicit model-path permission is required"
				report[i].Losses = append(report[i].Losses, provider.LossRecord{ID: systemRoleLoss, Requested: "system", Effective: "developer", SemanticPaths: []string{"prompt.layers.role"}})
			}
		}
	}
	if unsupportedSampling(input.Request) || len(outputLimitRequest(input.Request)) > 0 {
		for i := range report {
			if report[i].Facet == "generation.options" {
				if report[i].Disposition == provider.FacetUnsupported || report[i].Disposition == provider.FacetUnknown {
					continue
				}
				if unsupportedSampling(input.Request) {
					report[i].Disposition = provider.FacetUnsupported
					report[i].Reason = "Codex backend cannot honor requested sampling/stop options"
				} else {
					report[i].Disposition = provider.FacetDegraded
					report[i].Reason = "Codex cannot honor the requested output-token cap; explicit model-path permission is required to omit it"
					report[i].Losses = append(report[i].Losses, provider.LossRecord{ID: outputLimitLoss, Requested: outputLimitRequest(input.Request), Effective: "no backend token cap; host time/byte limits only", SemanticPaths: []string{"generation.maxOutputTokens"}})
				}
			}
		}
	}
	return report
}

type inputMessage struct {
	Type    string      `json:"type"`
	Role    string      `json:"role"`
	Content []inputText `json:"content"`
}
type inputText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func (c *requestCodec) Prepare(ctx context.Context, request provider.NormalizedRequest, route provider.Route, credential provider.Credential) (provider.UpstreamRequest, error) {
	return c.prepare(ctx, request, route, credential, provider.CompatibilityPlan{})
}

func (c *requestCodec) PrepareWithCompatibility(ctx context.Context, request provider.NormalizedRequest, route provider.Route, credential provider.Credential, plan provider.CompatibilityPlan) (provider.UpstreamRequest, error) {
	return c.prepare(ctx, request, route, credential, plan)
}

func lossAdmitted(plan provider.CompatibilityPlan, id string) bool {
	if !plan.Supported {
		return false
	}
	for _, loss := range plan.Losses {
		if loss.ID == id {
			return true
		}
	}
	return false
}

func (c *requestCodec) prepare(ctx context.Context, request provider.NormalizedRequest, route provider.Route, credential provider.Credential, plan provider.CompatibilityPlan) (provider.UpstreamRequest, error) {
	allowOutputLimitLoss := lossAdmitted(plan, outputLimitLoss)
	allowSystemRoleLoss := lossAdmitted(plan, systemRoleLoss)
	if unsupportedSampling(request) || (len(outputLimitRequest(request)) > 0 && !allowOutputLimitLoss) {
		return provider.UpstreamRequest{}, errors.New("Codex does not accept output-limit/temperature/top-p/stop overrides; no requested option was discarded")
	}
	if requiresSystemMapping(request) && !allowSystemRoleLoss {
		return provider.UpstreamRequest{}, errors.New("Codex system-to-developer mapping requires explicit model-path permission")
	}
	for _, value := range outputLimitRequest(request) {
		data, err := json.Marshal(value)
		if err != nil {
			return provider.UpstreamRequest{}, errors.New("invalid output limit")
		}
		var limit int64
		if json.Unmarshal(data, &limit) != nil || limit < 1 {
			return provider.UpstreamRequest{}, errors.New("invalid output limit")
		}
	}
	account := credential.AuthContext[accountContextKey]
	if !validAccountID(account) || credential.Secret == "" {
		return provider.UpstreamRequest{}, errors.New("Codex account authorization is required")
	}
	request.Stream = true
	var upstream provider.UpstreamRequest
	var err error
	if planned, ok := c.base.(provider.PlannedRequestCodec); ok && plan.Supported {
		upstream, err = planned.PrepareWithCompatibility(ctx, request, route, credential, plan)
	} else {
		upstream, err = c.base.Prepare(ctx, request, route, credential)
	}
	if err != nil {
		return provider.UpstreamRequest{}, err
	}
	data, err := io.ReadAll(io.LimitReader(upstream.Body, 4<<20+1))
	if closer, ok := upstream.Body.(io.Closer); ok {
		_ = closer.Close()
	}
	if err != nil || len(data) > 4<<20 {
		return provider.UpstreamRequest{}, errors.New("Codex request exceeds codec bounds")
	}
	var body map[string]json.RawMessage
	if err = json.Unmarshal(data, &body); err != nil {
		return provider.UpstreamRequest{}, errors.New("Codex requires a JSON Responses request")
	}
	// Null/unset options carry no generation intent; the backend rejects even
	// null values for unsupported keys. Actual values were rejected above.
	for _, key := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens", "temperature", "top_p", "stop"} {
		delete(body, key)
	}
	if raw, ok := body["store"]; ok {
		var store bool
		if json.Unmarshal(raw, &store) != nil || store {
			return provider.UpstreamRequest{}, errors.New("Codex requires stateless store=false")
		}
	}
	if raw, ok := body["previous_response_id"]; ok {
		var id string
		if json.Unmarshal(raw, &id) != nil || id != "" {
			return provider.UpstreamRequest{}, errors.New("Codex requires full conversation history, not a stored-response reference")
		}
		delete(body, "previous_response_id")
	}
	var text string
	if json.Unmarshal(body["input"], &text) == nil {
		if text == "" {
			return provider.UpstreamRequest{}, errors.New("Codex input is empty")
		}
		body["input"], err = json.Marshal([]inputMessage{{Type: "message", Role: "user", Content: []inputText{{Type: "input_text", Text: text}}}})
		if err != nil {
			return provider.UpstreamRequest{}, err
		}
	} else {
		var items []json.RawMessage
		if err = json.Unmarshal(body["input"], &items); err != nil || len(items) == 0 {
			return provider.UpstreamRequest{}, errors.New("Codex requires nonempty input items")
		}
		for i, item := range items {
			var message struct {
				Type string `json:"type"`
				Role string `json:"role"`
			}
			if err = json.Unmarshal(item, &message); err != nil {
				return provider.UpstreamRequest{}, errors.New("invalid Codex input item")
			}
			if message.Role == "system" && (message.Type == "" || message.Type == "message") {
				if !allowSystemRoleLoss {
					return provider.UpstreamRequest{}, errors.New("Codex system-to-developer mapping requires explicit model-path permission")
				}
				var fields map[string]json.RawMessage
				if err = json.Unmarshal(item, &fields); err != nil {
					return provider.UpstreamRequest{}, err
				}
				fields["role"] = json.RawMessage(`"developer"`)
				items[i], err = json.Marshal(fields)
				if err != nil {
					return provider.UpstreamRequest{}, err
				}
			}
		}
		body["input"], err = json.Marshal(items)
		if err != nil {
			return provider.UpstreamRequest{}, err
		}
	}
	if _, ok := body["instructions"]; !ok {
		body["instructions"] = json.RawMessage(`""`)
	}
	body["store"] = json.RawMessage(`false`)
	body["stream"] = json.RawMessage(`true`)
	session := codexSession(request, route, account)
	cacheIdentity := session
	if raw, ok := body["prompt_cache_key"]; ok {
		var supplied *string
		if json.Unmarshal(raw, &supplied) != nil || (supplied != nil && *supplied == "") {
			return provider.UpstreamRequest{}, errors.New("Codex cache identity must be a nonempty string or null")
		}
		if supplied != nil {
			cacheIdentity = codexScopedIdentity(route, account, *supplied)
		}
	}
	body["prompt_cache_key"], err = json.Marshal(cacheIdentity)
	if err != nil {
		return provider.UpstreamRequest{}, err
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return provider.UpstreamRequest{}, err
	}
	headers := upstream.Headers.Clone()
	if headers == nil {
		headers = make(http.Header)
	}
	headers.Set("Accept", "text/event-stream")
	headers.Set("session_id", session)
	headers.Set("Originator", c.options.Originator)
	headers.Set("User-Agent", c.options.UserAgent)
	headers.Set("Version", c.options.Version)
	authorize := func(_ context.Context, h http.Header, _ io.Reader, fresh provider.Credential) error {
		if fresh.AuthContext[accountContextKey] != account || fresh.Secret == "" || fresh.ConnectionID != credential.ConnectionID {
			return errors.New("Codex authorization principal changed")
		}
		if err := provider.ApplyCredentialPresentation(h, fresh, provider.CredentialPresentation{Header: "Authorization", Prefix: "Bearer "}); err != nil {
			return err
		}
		h.Set("ChatGPT-Account-ID", account)
		return nil
	}
	return provider.PrepareBytesRequest(ctx, http.MethodPost, "/responses", headers, encoded, credential, authorize, true)
}

func requestCodecFactory(raw json.RawMessage) (any, error) {
	c := newRequestCodec()
	if len(raw) > 0 {
		var options requestOptions
		if err := json.Unmarshal(raw, &options); err != nil {
			return nil, errors.New("invalid Codex wire options")
		}
		if options.Version != "" {
			c.options.Version = options.Version
			c.options.UserAgent = "codex_cli_rs/" + options.Version
		}
		if options.UserAgent != "" {
			c.options.UserAgent = options.UserAgent
		}
		if options.Originator != "" {
			c.options.Originator = options.Originator
		}
	}
	for _, value := range []string{c.options.Version, c.options.UserAgent, c.options.Originator} {
		if len(value) > 256 || strings.TrimSpace(value) == "" || strings.IndexFunc(value, func(r rune) bool { return r < 32 || r > 126 }) >= 0 {
			return nil, errors.New("invalid Codex wire header value")
		}
	}
	return c, nil
}

func codexSession(request provider.NormalizedRequest, route provider.Route, account string) string {
	identity := request.Session.ID
	if identity == "" {
		identity = request.Session.Conversation
	}
	if identity == "" {
		identity, _ = request.Raw["prompt_cache_key"].(string)
	}
	if identity == "" {
		identity = rand.Text()
	}
	return codexScopedIdentity(route, account, identity)
}

func codexScopedIdentity(route provider.Route, account, identity string) string {
	scope, _ := json.Marshal(struct{ Node, Endpoint, Account, Conversation string }{route.NodeID, route.BaseURL, account, identity})
	digest := sha256.Sum256(scope)
	return hex.EncodeToString(digest[:16])
}
