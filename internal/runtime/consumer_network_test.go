package runtime

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/netpolicy"
	"github.com/fm39hz/gobroom/internal/provider"
	"github.com/fm39hz/gobroom/internal/quota"
)

func TestQuotaConsumersSelectNetworkBeforeLeaseAndRetainItThroughHTTP(t *testing.T) {
	for _, detached := range []bool{false, true} {
		t.Run(map[bool]string{false: "poller", true: "opportunistic"}[detached], func(t *testing.T) {
			var calls atomic.Int32
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.Host != "quota-origin.invalid" {
					t.Errorf("unexpected quota target %s", r.URL)
				}
				_, _ = io.WriteString(w, `{}`)
			}))
			defer proxy.Close()
			manager := netpolicy.NewManager()
			defer manager.Close()
			plan, err := netpolicy.ProxyPlan(netpolicy.Policy{Mode: netpolicy.ModeProxy, ProxyURL: proxy.URL})
			if err != nil {
				t.Fatal(err)
			}
			if err := manager.Replace(map[string]netpolicy.Assignment{"connection": {Key: "selected", Plan: plan, Enabled: true}}); err != nil {
				t.Fatal(err)
			}
			qref := extensions.Ref{Kind: "quota_source", ID: "network", ContractVersion: 1}
			eref := extensions.Ref{Kind: "endpoint", ID: "http-json", ContractVersion: 1}
			tref := extensions.Ref{Kind: "transport", ID: "http", ContractVersion: 1}
			route := kernel.Route{ID: "route", NodeID: "provider", CredentialID: "connection", CredentialType: "api_key", QuotaSourceRef: qref, QuotaEndpointRef: eref, QuotaTransportRef: tref}
			transport := kernel.HTTPTransport{Client: proxy.Client()}
			acquire := func(ctx context.Context, route kernel.Route) (*kernel.CredentialLease, error) {
				// An actual outbound request at credential acquisition proves selection
				// happened before the lease, rather than only at the quota source.
				response, err := transport.Execute(ctx, kernel.UpstreamRequest{Method: http.MethodGet, URL: "http://quota-origin.invalid/credential"})
				if err != nil {
					return nil, err
				}
				_ = response.Body.Close()
				return quotaTestAcquirer("secret", nil)(ctx, route)
			}
			source := quotaFuncSource(func(ctx context.Context, input provider.QuotaRequest) ([]quota.Snapshot, error) {
				response, err := input.Transport.Execute(ctx, kernel.UpstreamRequest{Method: http.MethodGet, URL: "http://quota-origin.invalid/quota"})
				if err != nil {
					return nil, err
				}
				_ = response.Body.Close()
				return []quota.Snapshot{{WindowName: "selected-network"}}, nil
			})
			recorded := make(chan quota.Snapshot, 1)
			sources := map[extensions.Ref]provider.QuotaSource{qref: source}
			endpoints := map[extensions.Ref]kernel.Endpoint{eref: kernel.HTTPJSONEndpoint{}}
			transports := map[extensions.Ref]kernel.Transport{tref: transport}
			if detached {
				q := &OpportunisticQuota{Sources: sources, Endpoints: endpoints, Transports: transports, NetworkContext: manager.Context, AcquireCredential: acquire, Record: func(s quota.Snapshot) { recorded <- s }}
				defer q.Close()
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				q.Trigger(ctx, route)
			} else {
				p := QuotaPoller{Sources: sources, Endpoints: endpoints, Transports: transports, NetworkContext: manager.Context, AcquireCredential: acquire, Record: func(s quota.Snapshot) { recorded <- s }, Snapshot: func() kernel.Snapshot { return kernel.Snapshot{Routes: map[string]kernel.Route{route.ID: route}} }}
				p.poll(t.Context())
			}
			select {
			case snapshot := <-recorded:
				if snapshot.WindowName != "selected-network" || snapshot.ConnectionID != "connection" || calls.Load() != 2 {
					t.Fatalf("snapshot=%#v selected proxy calls=%d", snapshot, calls.Load())
				}
			case <-time.After(3 * time.Second):
				t.Fatalf("no selected-network quota snapshot; proxy calls=%d", calls.Load())
			}
		})
	}
}

func TestQuotaLocalAdmissionErrorsNeverBecomeProviderObservations(t *testing.T) {
	for _, cause := range []error{netpolicy.ErrStale, netpolicy.ErrUnavailable, netpolicy.ErrUnsupportedTransport} {
		for _, stage := range []string{"acquire", "fetch", "report"} {
			t.Run(cause.Error()+"/"+stage, func(t *testing.T) {
				route := kernel.Route{ID: "route", CredentialID: "connection", QuotaSourceRef: extensions.Ref{Kind: "quota_source", ID: "network", ContractVersion: 1}}
				observations := 0
				acquire := quotaTestAcquirer("secret", nil)
				if stage == "acquire" {
					acquire = func(context.Context, kernel.Route) (*kernel.CredentialLease, error) { return nil, cause }
				}
				source := quotaFuncSource(func(_ context.Context, input provider.QuotaRequest) ([]quota.Snapshot, error) {
					if stage == "report" {
						input.ReportFailure(cause)
					}
					return nil, cause
				})
				_, _, err := fetchQuotaWithLease(t.Context(), route, source, kernel.HTTPJSONEndpoint{}, kernel.HTTPTransport{}, acquire, func(string, string) { observations++ })
				if !errors.Is(err, cause) || observations != 0 {
					t.Fatalf("local admission err=%v provider observations=%d", err, observations)
				}
			})
		}
	}
}

func TestQuotaConsumersDoNotReportLocalAdmissionAsQuotaFailure(t *testing.T) {
	for _, detached := range []bool{false, true} {
		for _, rejectSelection := range []bool{false, true} {
			t.Run(map[bool]string{false: "poller", true: "opportunistic"}[detached]+map[bool]string{false: "/fetch", true: "/selection"}[rejectSelection], func(t *testing.T) {
				ref := extensions.Ref{Kind: "quota_source", ID: "network", ContractVersion: 1}
				ep := extensions.Ref{Kind: "endpoint", ID: "http-json", ContractVersion: 1}
				tx := extensions.Ref{Kind: "transport", ID: "http", ContractVersion: 1}
				route := kernel.Route{ID: "route", CredentialID: "connection", QuotaSourceRef: ref, QuotaEndpointRef: ep, QuotaTransportRef: tx}
				var acquired, reported, recorded atomic.Int32
				finished := make(chan struct{}, 1)
				selectNetwork := func(ctx context.Context, id string) (context.Context, error) {
					if id != "connection" {
						t.Errorf("selected connection=%q", id)
					}
					if rejectSelection {
						finished <- struct{}{}
						return nil, netpolicy.ErrUnavailable
					}
					return ctx, nil
				}
				sources := map[extensions.Ref]provider.QuotaSource{ref: quotaFuncSource(func(context.Context, provider.QuotaRequest) ([]quota.Snapshot, error) {
					finished <- struct{}{}
					return nil, netpolicy.ErrStale
				})}
				endpoints := map[extensions.Ref]kernel.Endpoint{ep: kernel.HTTPJSONEndpoint{}}
				transports := map[extensions.Ref]kernel.Transport{tx: kernel.HTTPTransport{}}
				acquire := func(ctx context.Context, route kernel.Route) (*kernel.CredentialLease, error) {
					acquired.Add(1)
					return quotaTestAcquirer("secret", nil)(ctx, route)
				}
				onError := func(kernel.Route, string, string) { reported.Add(1) }
				record := func(quota.Snapshot) { recorded.Add(1) }
				if detached {
					q := &OpportunisticQuota{Sources: sources, Endpoints: endpoints, Transports: transports, NetworkContext: selectNetwork, AcquireCredential: acquire, Record: record, OnError: onError}
					defer q.Close()
					q.Trigger(t.Context(), route)
					select {
					case <-finished:
					case <-time.After(3 * time.Second):
						t.Fatal("quota work did not reach network admission")
					}
					q.Close()
				} else {
					p := QuotaPoller{Sources: sources, Endpoints: endpoints, Transports: transports, NetworkContext: selectNetwork, AcquireCredential: acquire, Record: record, OnError: onError, Snapshot: func() kernel.Snapshot { return kernel.Snapshot{Routes: map[string]kernel.Route{route.ID: route}} }}
					p.poll(t.Context())
				}
				if reported.Load() != 0 || recorded.Load() != 0 || (rejectSelection && acquired.Load() != 0) {
					t.Fatalf("local admission affected quota: acquired=%d reported=%d recorded=%d", acquired.Load(), reported.Load(), recorded.Load())
				}
			})
		}
	}
}
