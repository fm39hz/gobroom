package kernel

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/fm39hz/gobroom/internal/netpolicy"
	"github.com/fm39hz/gobroom/internal/normalize"
)

type consumerNetworkAdapter struct {
	*issuerReplayAdapter
	transport    HTTPTransport
	renderError  error
	prepareError error
}

func (a *consumerNetworkAdapter) Prepare(ctx context.Context, request NormalizedRequest, route Route, credential Credential) (UpstreamRequest, error) {
	if a.prepareError != nil {
		return UpstreamRequest{}, a.prepareError
	}
	upstream, err := a.issuerReplayAdapter.Prepare(ctx, request, route, credential)
	upstream.URL = "http://kernel-origin.invalid/inference"
	return upstream, err
}

func (a *consumerNetworkAdapter) Execute(ctx context.Context, request UpstreamRequest) (UpstreamResponse, error) {
	a.calls++
	return a.transport.Execute(ctx, request)
}

func (a *consumerNetworkAdapter) RenderResponse(ctx context.Context, response UpstreamResponse, writer http.ResponseWriter, format normalize.Format, hooks StreamHooks) error {
	if a.renderError != nil {
		// Real decoders can notify the observer before returning their error.
		// Wrapping as provider-origin must not turn local admission into health.
		err := WrapResponseFailure(ResponseFailureProvider, a.renderError)
		if hooks.OnError != nil {
			hooks.OnError(err)
		}
		return err
	}
	decoded, err := a.transport.Execute(ctx, UpstreamRequest{Method: http.MethodGet, URL: "http://kernel-origin.invalid/decoder"})
	if err != nil {
		return err
	}
	_ = decoded.Body.Close()
	return a.issuerReplayAdapter.RenderResponse(ctx, response, writer, format, hooks)
}

func TestKernelConsumerSelectsNetworkBeforeCredentialAndUsesSelectedProxy(t *testing.T) {
	var calls atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Host != "kernel-origin.invalid" {
			t.Errorf("unexpected proxy target %s", r.URL)
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer proxy.Close()
	manager := netpolicy.NewManager()
	defer manager.Close()
	plan, err := netpolicy.ProxyPlan(netpolicy.Policy{Mode: netpolicy.ModeProxy, ProxyURL: proxy.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Replace(map[string]netpolicy.Assignment{"conn-a": {Key: "proxy", Plan: plan, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	first, second := &issuerReplayAdapter{id: "first"}, &issuerReplayAdapter{id: "second"}
	k := newReplayKeyKernel(t, first, second)
	k.NetworkContext = manager.Context
	transport := HTTPTransport{Client: proxy.Client()}
	k.Adapters[first.id] = &consumerNetworkAdapter{issuerReplayAdapter: first, transport: transport}
	k.AcquireCredential = func(ctx context.Context, route Route) (*CredentialLease, error) {
		response, err := transport.Execute(ctx, UpstreamRequest{Method: http.MethodGet, URL: "http://kernel-origin.invalid/credential"})
		if err != nil {
			return nil, err
		}
		_ = response.Body.Close()
		return leaseForRoute(t, route, Credential{ConnectionID: route.CredentialID, Secret: "secret"}, nil, nil), nil
	}
	if err := k.Execute(t.Context(), replayKeyRequest("network-selection"), Credential{}, httptest.NewRecorder()); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 || first.calls != 1 || second.calls != 0 {
		t.Fatalf("proxy=%d first=%d second=%d", calls.Load(), first.calls, second.calls)
	}
}

func TestKernelLocalNetworkFailureIsNeutralAndNeverReplaysAcceptedResponse(t *testing.T) {
	for _, cause := range []error{netpolicy.ErrStale, netpolicy.ErrUnavailable, netpolicy.ErrUnsupportedTransport} {
		for _, phase := range []string{"dispatch", "accepted"} {
			t.Run(cause.Error()+"/"+phase, func(t *testing.T) {
				first, second := &issuerReplayAdapter{id: "first"}, &issuerReplayAdapter{id: "second"}
				k := newReplayKeyKernel(t, first, second)
				gate := &responseFailureGate{}
				k.Scheduler.gate = gate
				var calls atomic.Int32
				proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					_, _ = io.WriteString(w, "accepted")
				}))
				defer proxy.Close()
				adapter := &consumerNetworkAdapter{issuerReplayAdapter: first}
				if phase == "dispatch" {
					// A selected custom transport rejects local admission before I/O.
					adapter.transport.Client = &http.Client{Transport: consumerNetworkRoundTripper(func(*http.Request) (*http.Response, error) { return nil, cause })}
				} else {
					manager := netpolicy.NewManager()
					defer manager.Close()
					plan, err := netpolicy.ProxyPlan(netpolicy.Policy{Mode: netpolicy.ModeProxy, ProxyURL: proxy.URL})
					if err != nil {
						t.Fatal(err)
					}
					if err := manager.Replace(map[string]netpolicy.Assignment{"conn-a": {Key: "proxy", Plan: plan, Enabled: true}}); err != nil {
						t.Fatal(err)
					}
					k.NetworkContext = manager.Context
					adapter.transport.Client = proxy.Client()
					adapter.renderError = cause
				}
				k.Adapters[first.id] = adapter
				err := k.Execute(t.Context(), replayKeyRequest("local-admission"), Credential{}, httptest.NewRecorder())
				if !errors.Is(err, cause) {
					t.Fatalf("error=%v, want local admission cause %v", err, cause)
				}
				if first.calls != 1 || second.calls != 0 || first.replayCalls != 0 {
					t.Fatalf("local failure replayed: first=%d second=%d replay=%d", first.calls, second.calls, first.replayCalls)
				}
				if phase == "accepted" && calls.Load() != 1 {
					t.Fatalf("accepted response proxy calls=%d", calls.Load())
				}
				if len(gate.outcomes) != 0 || len(gate.usage) != 0 {
					t.Fatalf("local failure poisoned provider state: outcomes=%#v usage=%#v", gate.outcomes, gate.usage)
				}
				if gate.acquired != gate.released {
					t.Fatalf("scheduler lease leaked: acquired=%d released=%d", gate.acquired, gate.released)
				}
			})
		}
	}
}

type consumerNetworkRoundTripper func(*http.Request) (*http.Response, error)

func (f consumerNetworkRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestKernelNetworkPreflightSkipsCandidateBeforeCredentialAcquisition(t *testing.T) {
	first, second := &issuerReplayAdapter{id: "first"}, &issuerReplayAdapter{id: "second"}
	k := newReplayKeyKernel(t, first, second)
	gate := &responseFailureGate{}
	k.Scheduler.gate = gate
	k.NetworkContext = func(ctx context.Context, connectionID string) (context.Context, error) {
		if connectionID == "conn-a" {
			return nil, netpolicy.ErrUnavailable
		}
		return ctx, nil
	}
	var acquired []string
	k.AcquireCredential = func(ctx context.Context, route Route) (*CredentialLease, error) {
		acquired = append(acquired, route.CredentialID)
		return leaseForRoute(t, route, Credential{ConnectionID: route.CredentialID, Secret: "secret"}, nil, nil), nil
	}
	if err := k.Execute(t.Context(), replayKeyRequest("preflight"), Credential{}, httptest.NewRecorder()); err != nil {
		t.Fatal(err)
	}
	if first.calls != 0 || second.calls != 1 || len(acquired) != 1 || acquired[0] != "conn-b" {
		t.Fatalf("preflight dispatched or acquired rejected candidate: first=%d second=%d credentials=%v", first.calls, second.calls, acquired)
	}
	for _, outcome := range gate.outcomes {
		if outcome.Cause != CauseSuccess {
			t.Fatalf("preflight poisoned health: %#v", outcome)
		}
	}
}
