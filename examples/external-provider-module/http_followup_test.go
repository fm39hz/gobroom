package externalprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/pkg/provider"
)

// This independent-module witness deliberately cannot compile before main
// exposes the response-scoped capability. No internal import can satisfy it.
var _ interface {
	Execute(context.Context, provider.UpstreamRequest) (provider.UpstreamResponse, error)
} = (*provider.HTTPFollowups)(nil)

var _ provider.Transport = provider.HTTPTransport{
	Client: &http.Client{},
	Followups: &provider.HTTPFollowupPolicy{
		AllowedOrigins:   []string{"https://poll.example.invalid"},
		ForwardHeaders:   []string{"X-Key"},
		MaxRequests:      4,
		MaxResponseBytes: 4096,
	},
}

var _ *provider.HTTPFollowups = (provider.UpstreamResponse{}).Followups

const httpFollowupDefinitionID = "fixture.http-followups"
const httpFollowupSample = "https://images.example.invalid/fixture.png"

// Module code owns only the provider state machine. The host capability owns
// client settings, credential authority, origin admission and read budgets.
type httpFollowupModule struct {
	client *http.Client
	policy provider.HTTPFollowupPolicy
}

func (httpFollowupModule) ModuleDescriptor() provider.ModuleRef {
	return provider.ModuleRef{ID: httpFollowupDefinitionID, Version: "1", HostContractVersion: provider.RuntimeModuleHostContractVersion}
}

var httpFollowupTransportRef = provider.Ref{Kind: string(provider.PrimitiveTransport), ID: httpFollowupDefinitionID, ContractVersion: 1}
var httpFollowupOptionsRef = provider.Ref{Kind: provider.SchemaKind, ID: httpFollowupDefinitionID + ".options", ContractVersion: 1}

const httpFollowupOptionsSchema = `{"type":"object","properties":{"followups":{"type":"object","properties":{"allowedOrigins":{"type":"array","maxItems":32,"items":{"type":"string"}},"forwardHeaders":{"type":"array","maxItems":32,"items":{"type":"string"}},"maxRequests":{"type":"integer","minimum":1,"maximum":1024},"maxResponseBytes":{"type":"integer","minimum":1,"maximum":8388608}},"additionalProperties":false}},"required":["followups"],"additionalProperties":false}`

type httpFollowupOptions struct {
	Followups *provider.HTTPFollowupPolicy `json:"followups,omitempty"`
}

type httpFollowupTransport struct{ provider.HTTPTransport }

func (httpFollowupTransport) ID() string { return httpFollowupDefinitionID }

func (t httpFollowupTransport) Execute(ctx context.Context, request provider.UpstreamRequest) (provider.UpstreamResponse, error) {
	// Sentinel submit-only headers make forwarding everything observably wrong.
	// X-Key itself is prepared by the stock codec from the selected credential.
	request.Headers = request.Headers.Clone()
	request.Headers.Set("Authorization", "Bearer submit-private-auth")
	request.Headers.Set("Cookie", "submit-private-cookie=private-value")
	return t.HTTPTransport.Execute(ctx, request)
}

func (m httpFollowupModule) Register(runtime *provider.RuntimeRegistry) error {
	// The low-level primitive schema API accepts a complete registry document.
	uri, err := httpFollowupOptionsRef.URI()
	if err != nil {
		return err
	}
	var shape map[string]any
	if err := json.Unmarshal([]byte(httpFollowupOptionsSchema), &shape); err != nil {
		return err
	}
	shape["$id"] = uri
	shape["$schema"] = "https://json-schema.org/draft/2020-12/schema"
	schema, err := json.Marshal(shape)
	if err != nil {
		return err
	}
	if err := runtime.RegisterPrimitiveOptionsSchema(provider.PrimitiveTransport, httpFollowupDefinitionID, 1, httpFollowupOptionsRef, schema); err != nil {
		return err
	}
	// The executable factory consumes only admitted binding data. Module policy
	// is serialized into the definition below, never used as a hidden fallback.
	client := m.client
	if err := runtime.RegisterPrimitiveImplementation(provider.PrimitiveTransport, httpFollowupDefinitionID, 1, func(raw json.RawMessage) (any, error) {
		var options httpFollowupOptions
		if err := json.Unmarshal(raw, &options); err != nil {
			return nil, err
		}
		if options.Followups == nil {
			return nil, errors.New("typed followups transport options required")
		}
		policy := *options.Followups
		policy.AllowedOrigins = append([]string(nil), policy.AllowedOrigins...)
		policy.ForwardHeaders = append([]string(nil), policy.ForwardHeaders...)
		return httpFollowupTransport{provider.HTTPTransport{Client: client, Followups: &policy}}, nil
	}); err != nil {
		return err
	}
	builtins, err := provider.NewRuntimeRegistry()
	if err != nil {
		return err
	}
	catalog, err := builtins.FreezeCatalog()
	if err != nil {
		return err
	}
	_, value, err := catalog.Bind(provider.Ref{Kind: string(provider.PrimitiveResponseDecoder), ID: "openai-sse", ContractVersion: 1}, nil)
	if err != nil {
		return err
	}
	delegate, ok := value.(provider.ResponseDecoder)
	if !ok {
		return errors.New("registered OpenAI decoder unavailable")
	}
	if err := runtime.RegisterResponseDecoder(httpFollowupDecoder{delegate: delegate}); err != nil {
		return err
	}
	definitionPolicy := m.policy
	transportOptions, err := json.Marshal(httpFollowupOptions{Followups: &definitionPolicy})
	if err != nil {
		return err
	}
	return runtime.Primitives.RegisterDefinition(provider.ProviderDefinition{
		ContractVersion: 1, ID: httpFollowupDefinitionID, Version: "1", DisplayName: "Independent HTTP follow-up proof", DefaultCredentialType: "api_key",
		AuthModes: []provider.AuthModeDefinition{{CredentialType: "api_key", Auth: provider.PrimitiveRef{Kind: provider.PrimitiveAuth, ID: "static-secret", ContractVersion: 1}, Presentation: provider.CredentialPresentation{Header: "X-Key"}}},
		Operations: map[provider.Operation]provider.OperationBinding{provider.OperationChat: {
			Protocol: "openai_chat", TaskRef: &provider.Ref{Kind: "operation", ID: "chat.generate", ContractVersion: 1},
			// This module wire is distinct from OpenAI so rendering uses canonical
			// events rather than exposing the provider's polling JSON as raw wire.
			ProviderFormat:   "fixture.http-followups",
			Endpoint:         provider.PrimitiveRef{Kind: provider.PrimitiveEndpoint, ID: "http-json", ContractVersion: 1},
			Transport:        provider.PrimitiveRef{Kind: provider.PrimitiveTransport, ID: httpFollowupDefinitionID, ContractVersion: 1},
			TransportOptions: transportOptions,
			RequestCodec:     provider.PrimitiveRef{Kind: provider.PrimitiveRequestCodec, ID: "openai-chat-json", ContractVersion: 1},
			ResponseDecoder:  provider.PrimitiveRef{Kind: provider.PrimitiveResponseDecoder, ID: httpFollowupDefinitionID, ContractVersion: 1},
		}},
		Capabilities: provider.CapabilitySet{Chat: true},
	})
}

type httpFollowupDecoder struct{ delegate provider.ResponseDecoder }

func (httpFollowupDecoder) ID() string { return httpFollowupDefinitionID }
func (d httpFollowupDecoder) PossibleEvents() []provider.ResponseEventKind {
	return d.delegate.PossibleEvents()
}
func (d httpFollowupDecoder) ClassifyError(status int, body []byte) provider.ErrorClass {
	return d.delegate.ClassifyError(status, body)
}

type httpFollowupWire struct {
	ID         string `json:"id"`
	PollingURL string `json:"polling_url"`
	Status     string `json:"status"`
	ResultURL  string `json:"result_url"`
	Result     struct {
		Sample string `json:"sample"`
	} `json:"result"`
}

func httpFollowupRead(response provider.UpstreamResponse) (httpFollowupWire, error) {
	var wire httpFollowupWire
	if response.Body == nil {
		return wire, errors.New("polling response body missing")
	}
	defer response.Body.Close()
	// Bound module parsing too, including the initial accepted response, for
	// which the follow-up capability's response byte limit does not apply.
	body, err := io.ReadAll(io.LimitReader(response.Body, 4097))
	if err != nil {
		return wire, err
	}
	if len(body) > 4096 {
		return wire, errors.New("polling response exceeds fixture byte bound")
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		return wire, errors.New("malformed polling response")
	}
	return wire, nil
}

func (d httpFollowupDecoder) Decode(ctx context.Context, response provider.UpstreamResponse, emit func(provider.ResponseEvent) error, hooks provider.StreamHooks) error {
	if response.Status != http.StatusAccepted || response.Followups == nil {
		return errors.New("accepted response with guarded follow-ups required")
	}
	initial, err := httpFollowupRead(response)
	if err != nil {
		return err
	}
	if initial.ID == "" || initial.PollingURL == "" {
		return errors.New("accepted job lacks id or polling URL")
	}
	for reads := 0; reads < 4; reads++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		poll, err := response.Followups.Execute(ctx, provider.UpstreamRequest{Method: http.MethodGet, URL: initial.PollingURL})
		if err != nil {
			return err
		}
		wire, err := httpFollowupRead(poll)
		if err != nil {
			return err
		}
		if poll.Status != http.StatusOK {
			return errors.New("polling HTTP request failed")
		}
		switch wire.Status {
		case "Pending":
			continue
		case "Ready":
			if wire.ResultURL != "" {
				result, err := response.Followups.Execute(ctx, provider.UpstreamRequest{Method: http.MethodGet, URL: wire.ResultURL})
				if err != nil {
					return err
				}
				wire, err = httpFollowupRead(result)
				if err != nil {
					return err
				}
				if result.Status != http.StatusOK {
					return errors.New("result HTTP request failed")
				}
			}
			if wire.Result.Sample == "" {
				return errors.New("ready job lacks sample")
			}
			body, err := json.Marshal(map[string]any{"id": initial.ID, "object": "chat.completion", "choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": wire.Result.Sample}, "finish_reason": "stop"}}})
			if err != nil {
				return err
			}
			// Copy the response so Followups and other runtime-only metadata
			// survive adaptation. Body.Close never revokes the shared capability.
			adapted := response
			adapted.Body = io.NopCloser(bytes.NewReader(body))
			defer adapted.Body.Close()
			adapted.Headers = response.Headers.Clone()
			adapted.Headers.Set("Content-Type", "application/json")
			return d.delegate.Decode(ctx, adapted, emit, hooks)
		case "Error", "Failed":
			return errors.New("accepted image job failed")
		default:
			return errors.New("unknown polling status")
		}
	}
	return errors.New("polling exceeded fixture request bound")
}

func TestIndependentModuleHTTPFollowups(t *testing.T) {
	runHTTPFollowupProof(t, "")
}

func TestHTTPFollowupDefaultPolicyUsesTypedBinding(t *testing.T) {
	runtime, err := provider.NewRuntimeRegistryWithModules(httpFollowupModule{})
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := runtime.FreezeCatalog()
	if err != nil {
		t.Fatal(err)
	}
	options, err := json.Marshal(httpFollowupOptions{Followups: &provider.HTTPFollowupPolicy{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := catalog.Bind(httpFollowupTransportRef, options); err != nil {
		t.Fatalf("typed default policy cannot bind: %v", err)
	}
	if _, err := runtime.BuildBindings(); err != nil {
		t.Fatalf("default policy definition cannot build: %v", err)
	}
}

func TestInstalledCLIHTTPFollowups(t *testing.T) {
	cli := os.Getenv("GOBROOM_TEST_CLI")
	if cli == "" {
		t.Skip("dedicated installed gate requires GOBROOM_TEST_CLI")
	}
	runHTTPFollowupProof(t, cli)
}

func runHTTPFollowupProof(t *testing.T, cli string) {
	t.Helper()
	t.Run("typed-public-transport-options", func(t *testing.T) {
		client := &http.Client{Timeout: time.Second}
		configured := provider.HTTPFollowupPolicy{AllowedOrigins: []string{"https://poll.example.invalid"}, ForwardHeaders: []string{"X-Key"}, MaxRequests: 3, MaxResponseBytes: 2048}
		runtime, err := provider.NewRuntimeRegistryWithModules(httpFollowupModule{client: client, policy: configured})
		if err != nil {
			t.Fatal(err)
		}
		// Registration must freeze definition bytes rather than retain slices
		// owned by the module's caller.
		configured.AllowedOrigins[0] = "https://changed.example.invalid"
		configured.ForwardHeaders[0] = "Authorization"
		catalog, err := runtime.FreezeCatalog()
		if err != nil {
			t.Fatal(err)
		}
		_, value, err := catalog.Bind(httpFollowupTransportRef, json.RawMessage(`{"followups":{"allowedOrigins":["https://poll.example.invalid"],"forwardHeaders":["X-Key"],"maxRequests":3,"maxResponseBytes":2048}}`))
		if err != nil {
			t.Fatal(err)
		}
		transport, ok := value.(httpFollowupTransport)
		want := provider.HTTPFollowupPolicy{AllowedOrigins: []string{"https://poll.example.invalid"}, ForwardHeaders: []string{"X-Key"}, MaxRequests: 3, MaxResponseBytes: 2048}
		if !ok || transport.Client != client || transport.Followups == nil || !reflect.DeepEqual(*transport.Followups, want) {
			t.Fatalf("typed transport policy/client binding lost: %#v", value)
		}
		definitionRef := provider.Ref{Kind: "provider-definition", ID: httpFollowupDefinitionID, ContractVersion: 1}
		bindings, err := runtime.BuildBindings()
		if err != nil {
			t.Fatal(err)
		}
		key := provider.RuntimeBindingKey(definitionRef, provider.OperationChat)
		bound, ok := bindings[key].Transport.(httpFollowupTransport)
		if !ok || bound.Followups == nil || !reflect.DeepEqual(*bound.Followups, want) {
			t.Fatalf("operation transport options were lost or retained mutable module policy: %#v", bindings[key].Transport)
		}
		bound.Followups.AllowedOrigins[0] = "https://mutated-binding.example.invalid"
		bound.Followups.ForwardHeaders[0] = "Authorization"
		bound.Followups.MaxRequests = 1024
		fresh, err := runtime.BuildBindings()
		if err != nil {
			t.Fatal(err)
		}
		rebound, ok := fresh[key].Transport.(httpFollowupTransport)
		if !ok || rebound.Followups == nil || !reflect.DeepEqual(*rebound.Followups, want) {
			t.Fatalf("bound transport mutation changed immutable definition options: %#v", fresh[key].Transport)
		}
		for _, bad := range []string{`{}`, `{"followups":null}`, `{"followups":{"maxRequests":"3"}}`, `{"followups":{"maxRequests":1025}}`, `{"followups":{"maxResponseBytes":8388609}}`, `{"followups":{"forwardHeaders":"X-Key"}}`, `{"followups":{"unknown":true}}`, `{"unknown":true}`} {
			if _, _, err := catalog.Bind(httpFollowupTransportRef, json.RawMessage(bad)); err == nil {
				t.Fatalf("invalid typed transport options accepted: %s", bad)
			}
		}
	})
	for _, mode := range []string{"same-origin", "approved-origin", "result-url"} {
		t.Run(mode+"-proxy-and-restart", func(t *testing.T) {
			f := newHTTPFollowupProof(t, mode)
			f.assertDiscoverable(t)
			f.assertSuccess(t)
			if cli != "" {
				exported := portabilityCLI(t, cli, f.host.config.IPCPath, nil, "config-export")
				if strings.Contains(string(exported), "sg1-fixture-key") {
					t.Fatal("portable configuration disclosed the connection secret")
				}
				portabilityCLI(t, cli, f.host.config.IPCPath, exported, "config-validate")
				portabilityCLI(t, cli, f.host.config.IPCPath, exported, "config-apply")
			}
			f.host.restart(t)
			f.assertDiscoverable(t)
			f.assertSuccess(t)
		})
	}
	for _, mode := range []string{"unapproved-origin", "failed", "malformed"} {
		t.Run(mode+"-never-resubmits-or-falls-back", func(t *testing.T) {
			f := newHTTPFollowupProof(t, mode)
			status, body := sg1Post(t, f.host, "/v1/chat/completions", httpFollowupInput(), "")
			if status < 400 {
				t.Fatalf("accepted job with invalid poll succeeded: HTTP %d %s", status, body)
			}
			if f.submits.Load() != 1 || f.fallbacks.Load() != 0 {
				t.Fatalf("accepted work replayed: submits=%d fallback=%d", f.submits.Load(), f.fallbacks.Load())
			}
			if mode == "unapproved-origin" {
				if f.crossHits.Load() != 0 || f.polls.Load() != 0 {
					t.Fatal("unapproved origin received a request (and possibly credentials)")
				}
				f.assertProxyPaths(t, []string{"POST /v1/chat/completions"})
			} else {
				if f.polls.Load() != 1 {
					t.Fatalf("terminal/malformed poll retried: %d polls", f.polls.Load())
				}
				f.assertProxyPaths(t, []string{"POST /v1/chat/completions", "GET /poll"})
			}
			if strings.Contains(string(body), "sg1-fixture-key") || strings.Contains(string(body), "submit-private-cookie") {
				t.Fatal("poll failure disclosed upstream credentials")
			}
		})
	}
	t.Run("caller-cancellation-stops-inflight-poll", func(t *testing.T) {
		f := newHTTPFollowupProof(t, "cancel")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		r, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+f.host.service.Addresses().HTTP+"/v1/chat/completions", strings.NewReader(`{"model":"http-followup-role","messages":[{"role":"user","content":"render a bounded fixture"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", "Bearer client-key-4b7e")
		r.Header.Set("Content-Type", "application/json")
		done := make(chan error, 1)
		go func() {
			response, err := (&http.Client{Timeout: 6 * time.Second}).Do(r)
			if response != nil {
				_, _ = io.Copy(io.Discard, response.Body)
				_ = response.Body.Close()
			}
			done <- err
		}()
		select {
		case <-f.pollStarted:
		case <-ctx.Done():
			t.Fatal("poll never started before bounded deadline")
		}
		cancel()
		select {
		case <-f.pollCancelled:
		case <-time.After(2 * time.Second):
			t.Fatal("caller cancellation did not reach the upstream poll")
		}
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled request returned %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("client request remained blocked after cancellation")
		}
		if f.submits.Load() != 1 || f.polls.Load() != 1 || f.fallbacks.Load() != 0 {
			t.Fatalf("cancellation replayed work: submits=%d polls=%d fallback=%d", f.submits.Load(), f.polls.Load(), f.fallbacks.Load())
		}
		f.assertProxyPaths(t, []string{"POST /v1/chat/completions", "GET /poll"})
	})
}

type httpFollowupProof struct {
	host                                          *portabilityHost
	mode                                          string
	submits, polls, results, crossHits, fallbacks atomic.Int32
	mu                                            sync.Mutex
	proxyPaths                                    []string
	pollStarted, pollCancelled                    chan struct{}
}

func httpFollowupInput() map[string]any {
	return map[string]any{"model": "http-followup-role", "messages": []any{map[string]any{"role": "user", "content": "render a bounded fixture"}}}
}

func newHTTPFollowupProof(t *testing.T, mode string) *httpFollowupProof {
	t.Helper()
	f := &httpFollowupProof{mode: mode, pollStarted: make(chan struct{}, 1), pollCancelled: make(chan struct{}, 1)}
	var origin, cross string
	poll := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("X-Key") != "sg1-fixture-key" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Content-Type") != "" {
			t.Errorf("poll method/explicit-header isolation violated: %s %s headers=%v", r.Method, r.URL.Path, r.Header)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/result" {
			f.results.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"sample": httpFollowupSample}})
			return
		}
		if r.URL.Path != "/poll" {
			t.Errorf("unexpected follow-up path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		n := f.polls.Add(1)
		switch mode {
		case "cancel":
			select {
			case f.pollStarted <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
				select {
				case f.pollCancelled <- struct{}{}:
				default:
				}
			case <-time.After(6 * time.Second):
			}
		case "failed":
			_, _ = io.WriteString(w, `{"status":"Failed","error":"bounded fixture failure"}`)
		case "malformed":
			_, _ = io.WriteString(w, `{"status":`)
		default:
			if n%2 == 1 {
				_, _ = io.WriteString(w, `{"status":"Pending"}`)
			} else if mode == "result-url" {
				_ = json.NewEncoder(w).Encode(map[string]any{"status": "Ready", "result_url": cross + "/result"})
			} else {
				_ = json.NewEncoder(w).Encode(map[string]any{"status": "Ready", "result": map[string]any{"sample": httpFollowupSample}})
			}
		}
	})
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.crossHits.Add(1)
		poll.ServeHTTP(w, r)
	}))
	t.Cleanup(other.Close)
	cross = other.URL
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			poll.ServeHTTP(w, r)
			return
		}
		f.submits.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" || r.Header.Get("X-Key") != "sg1-fixture-key" || r.Header.Get("Authorization") != "Bearer submit-private-auth" || r.Header.Get("Cookie") != "submit-private-cookie=private-value; ambient-submit=private-jar-cookie" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("wrong submit target or selected credential: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var input struct {
			Model    string          `json:"model"`
			Messages json.RawMessage `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.Model != "followup-native" || !strings.Contains(string(input.Messages), "render a bounded fixture") {
			t.Errorf("submit codec lost model/prompt: %#v err=%v", input, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		pollOrigin := origin
		if mode == "approved-origin" || mode == "unapproved-origin" {
			pollOrigin = cross
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "accepted-42", "polling_url": pollOrigin + "/poll"})
	}))
	t.Cleanup(upstream.Close)
	origin = upstream.URL
	// A real HTTP proxy records dispatches, then forwards through an independent
	// direct transport. Bypassing the injected client's proxy fails the trace.
	direct := &http.Transport{Proxy: nil}
	t.Cleanup(direct.CloseIdleConnections)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.proxyPaths = append(f.proxyPaths, r.Method+" "+r.URL.Path)
		f.mu.Unlock()
		out := r.Clone(r.Context())
		out.RequestURI = ""
		response, err := direct.RoundTrip(out)
		if err != nil {
			http.Error(w, "fixture proxy request failed", http.StatusBadGateway)
			return
		}
		defer response.Body.Close()
		for name, values := range response.Header {
			for _, value := range values {
				w.Header().Add(name, value)
			}
		}
		w.WriteHeader(response.StatusCode)
		_, _ = io.Copy(w, response.Body)
	}))
	t.Cleanup(proxy.Close)
	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL)}
	t.Cleanup(transport.CloseIdleConnections)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, rawOrigin := range []string{origin, cross} {
		cookieOrigin, err := url.Parse(rawOrigin)
		if err != nil {
			t.Fatal(err)
		}
		// These paths exclude the submit. An ambient Jar copied to the poll
		// client would disclose cookies even without ForwardHeaders selecting it.
		jar.SetCookies(cookieOrigin, []*http.Cookie{
			{Name: "ambient-poll", Value: "private-jar-cookie", Path: "/poll"},
			{Name: "ambient-result", Value: "private-jar-cookie", Path: "/result"},
		})
	}
	submitOrigin, err := url.Parse(origin)
	if err != nil {
		t.Fatal(err)
	}
	jar.SetCookies(submitOrigin, []*http.Cookie{{Name: "ambient-submit", Value: "private-jar-cookie", Path: "/v1"}})
	policy := provider.HTTPFollowupPolicy{ForwardHeaders: []string{"X-Key"}, MaxRequests: 4, MaxResponseBytes: 4096}
	if mode == "approved-origin" || mode == "result-url" {
		policy.AllowedOrigins = []string{cross}
	}
	f.host = newPortabilityHost(t, httpFollowupModule{client: &http.Client{Transport: transport, Jar: jar, Timeout: 8 * time.Second}, policy: policy})
	primary := sg1ConfigureModel(t, f.host, sg1ModelSpec{Name: "followup", Protocol: "openai_chat", DefinitionID: httpFollowupDefinitionID, BaseURL: origin + "/v1", ExternalModel: "followup-native"})
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		f.fallbacks.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"WRONG fallback"},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(fallback.Close)
	secondary := sg1ConfigureModel(t, f.host, sg1ModelSpec{Name: "followup-fallback", Protocol: "openai_chat", DefinitionID: "openai-compatible-chat", BaseURL: fallback.URL + "/v1", ExternalModel: "followup-native"})
	sg1PublishRole(t, f.host, "http-followup-role", primary, secondary)
	return f
}

func (f *httpFollowupProof) assertSuccess(t *testing.T) {
	t.Helper()
	beforeSubmit, beforePoll, beforeResult := f.submits.Load(), f.polls.Load(), f.results.Load()
	f.mu.Lock()
	f.proxyPaths = nil
	f.mu.Unlock()
	status, body := sg1Post(t, f.host, "/v1/chat/completions", httpFollowupInput(), "")
	var reply sg1ChatReply
	// The existing renderer preserves the accepted submit status while the
	// module's completed result traverses the ordinary canonical event path.
	if err := json.Unmarshal(body, &reply); err != nil || status != http.StatusAccepted || len(reply.Choices) != 1 || reply.Choices[0].Message.Content != httpFollowupSample || reply.Choices[0].FinishReason != "stop" {
		t.Fatalf("poll result did not use ordinary chat rendering: HTTP %d %s err=%v", status, body, err)
	}
	if f.submits.Load()-beforeSubmit != 1 || f.polls.Load()-beforePoll != 2 || f.fallbacks.Load() != 0 {
		t.Fatalf("wrong submit/pending/ready sequence: submits=%d polls=%d fallback=%d", f.submits.Load()-beforeSubmit, f.polls.Load()-beforePoll, f.fallbacks.Load())
	}
	paths := []string{"POST /v1/chat/completions", "GET /poll", "GET /poll"}
	wantResults := int32(0)
	if f.mode == "result-url" {
		wantResults = 1
		paths = append(paths, "GET /result")
	}
	if f.results.Load()-beforeResult != wantResults {
		t.Fatalf("result URL fetches=%d want=%d", f.results.Load()-beforeResult, wantResults)
	}
	wantCross := int32(0)
	if f.mode == "approved-origin" {
		wantCross = f.polls.Load()
	}
	if f.mode == "result-url" {
		wantCross = f.results.Load()
	}
	if f.crossHits.Load() != wantCross {
		t.Fatalf("approved cross-origin dispatches=%d want=%d", f.crossHits.Load(), wantCross)
	}
	f.assertProxyPaths(t, paths)
}

func (f *httpFollowupProof) assertProxyPaths(t *testing.T, want []string) {
	t.Helper()
	f.mu.Lock()
	got := append([]string(nil), f.proxyPaths...)
	f.mu.Unlock()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("configured proxy dispatches=%v want=%v", got, want)
	}
}

func (f *httpFollowupProof) assertDiscoverable(t *testing.T) {
	t.Helper()
	r, err := http.NewRequest(http.MethodGet, "http://"+f.host.service.Addresses().HTTP+"/v1/models", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer client-key-4b7e")
	response, err := (&http.Client{Timeout: 5 * time.Second}).Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(response.Body).Decode(&list); err != nil || response.StatusCode != http.StatusOK || len(list.Data) != 1 || list.Data[0].ID != "http-followup-role" {
		t.Fatalf("public discoverable Combo missing: HTTP %d %#v err=%v", response.StatusCode, list, err)
	}
}
