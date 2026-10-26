package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/netpolicy"
	"github.com/fm39hz/gobroom/internal/provider"
	"github.com/fm39hz/gobroom/internal/store"
	"golang.org/x/oauth2"
)

// Keep the actual OAuth implementation and HTTP exchanges. These gates model
// a driver returning a successful result concurrently with a network update.
type networkOAuthFlow struct {
	provider.AuthFlow
	beforeAwait  func()
	afterBegin   func()
	resolveHTTP  bool
	beforeCommit func()
}

func (f *networkOAuthFlow) BeginAuthorization(ctx context.Context, input provider.AuthInput) (provider.AuthorizationTransition, error) {
	next, err := f.AuthFlow.(provider.AuthorizationFlow).BeginAuthorization(ctx, input)
	if err == nil && f.afterBegin != nil {
		f.afterBegin()
	}
	return next, err
}

func (f *networkOAuthFlow) AdvanceAuthorization(ctx context.Context, state provider.AuthorizationState, event provider.AuthorizationEvent) (provider.AuthorizationTransition, error) {
	if event.Kind == provider.AuthorizationAwait && f.beforeAwait != nil {
		f.beforeAwait()
	}
	return f.AuthFlow.(provider.AuthorizationFlow).AdvanceAuthorization(ctx, state, event)
}

func (f *networkOAuthFlow) Resolve(ctx context.Context, input provider.AuthInput) (kernel.Credential, error) {
	if f.resolveHTTP {
		client, ok := ctx.Value(oauth2.HTTPClient).(*http.Client)
		if !ok || client == nil {
			return kernel.Credential{}, fmt.Errorf("resolve did not receive an OAuth HTTP client")
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://oauth-network.invalid/resolve", nil)
		if err != nil {
			return kernel.Credential{}, err
		}
		response, err := client.Do(request)
		if err != nil {
			return kernel.Credential{}, err
		}
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return kernel.Credential{}, fmt.Errorf("resolve endpoint rejected request")
		}
	}
	resolved, err := f.AuthFlow.Resolve(ctx, input)
	if err == nil && f.beforeCommit != nil && strings.Contains(input.Secret, "network-access") {
		f.beforeCommit() // Return late success even when the binding was retired.
	}
	return resolved, err
}

type networkOAuthProxy struct {
	server                                *httptest.Server
	code, device, await, refresh, resolve atomic.Int32
}

func newNetworkOAuthProxy(t *testing.T) *networkOAuthProxy {
	t.Helper()
	p := &networkOAuthProxy{}
	p.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host != "oauth-network.invalid" {
			t.Errorf("unexpected OAuth proxy target: %s", r.URL.Host)
			http.Error(w, "unexpected target", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/resolve" && r.Method == http.MethodGet {
			p.resolve.Add(1)
			_, _ = io.WriteString(w, `{}`)
			return
		}
		if r.Method != http.MethodPost || r.ParseForm() != nil {
			http.Error(w, "expected OAuth form", http.StatusBadRequest)
			return
		}
		if r.URL.Path == "/device" {
			p.device.Add(1)
			if r.Form.Get("client_id") != "network-client" {
				t.Error("device begin lost client ID")
			}
			_, _ = io.WriteString(w, `{"device_code":"network-device","user_code":"PUBLIC-CODE","verification_uri":"https://oauth-network.invalid/verify","expires_in":60,"interval":1}`)
			return
		}
		if r.URL.Path != "/token" {
			http.NotFound(w, r)
			return
		}
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			p.code.Add(1)
			if r.Form.Get("code") != "network-code" || r.Form.Get("code_verifier") == "" || r.Form.Get("redirect_uri") == "" {
				t.Error("code exchange lost code, PKCE or redirect URI")
			}
		case "urn:ietf:params:oauth:grant-type:device_code":
			p.await.Add(1)
			if r.Form.Get("device_code") != "network-device" {
				t.Error("device await lost private device code")
			}
		case "refresh_token":
			p.refresh.Add(1)
			if r.Form.Get("refresh_token") != "original-refresh" {
				t.Error("refresh lost stored refresh token")
			}
		default:
			t.Error("unexpected OAuth grant")
			http.Error(w, "unexpected grant", http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `{"access_token":"network-access","refresh_token":"network-refresh","token_type":"Bearer","expires_in":3600}`)
	}))
	t.Cleanup(p.server.Close)
	return p
}

func (p *networkOAuthProxy) calls() int32 {
	return p.code.Load() + p.device.Load() + p.await.Load() + p.refresh.Load() + p.resolve.Load()
}

func networkOAuthGate(t *testing.T) (func(), <-chan struct{}, func()) {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	var enteredOnce, releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	return func() { enteredOnce.Do(func() { close(entered) }); <-release }, entered, unblock
}

func newNetworkOAuthDaemon(t *testing.T, mode provider.OAuthSetupMode, proxy *networkOAuthProxy) (*Daemon, string, context.Context, *networkOAuthFlow) {
	t.Helper()
	base, err := provider.OAuthAuthFactory(provider.AuthOptions{OAuth: &provider.OAuthFlowOptions{
		ClientID: "network-client", AuthURL: "https://oauth-network.invalid/authorize",
		TokenURL: "http://oauth-network.invalid/token", DeviceAuthURL: "http://oauth-network.invalid/device",
		RedirectURL: "http://127.0.0.1:0/callback", SetupMode: mode,
	}})
	if err != nil {
		t.Fatal(err)
	}
	flow := &networkOAuthFlow{AuthFlow: base}
	d, id := cancellationAuthDaemon(t, flow)
	registry, err := provider.NewRuntimeRegistry()
	if err != nil {
		t.Fatal(err)
	}
	d.providerRegistry = registry
	d.setupSchemas, err = registry.FreezeCatalog()
	if err != nil {
		t.Fatal(err)
	}
	d.networks = netpolicy.NewManager()
	t.Cleanup(d.networks.Close)
	t.Cleanup(d.closeAuthorizationCallbacks)
	// A real transport permits only local fake proxies. Missing composition
	// fails promptly instead of reaching DNS, environment proxies or a vendor.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(address)
		if err != nil || host != "127.0.0.1" {
			return nil, fmt.Errorf("unselected OAuth network")
		}
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}
	t.Cleanup(transport.CloseIdleConnections)
	ctx := context.WithValue(t.Context(), oauth2.HTTPClient, &http.Client{Transport: transport, Timeout: 2 * time.Second})
	d.runCtx = ctx
	setNetworkOAuthProxy(t, d, proxy)
	response := networkControlCall(t, d, "network_assignments.set", map[string]any{"connectionID": id, "profileID": "oauth-network"})
	if !response.OK {
		t.Fatalf("assign OAuth network: %s", response.Error)
	}
	return d, id, ctx, flow
}

func setNetworkOAuthProxy(t *testing.T, d *Daemon, proxy *networkOAuthProxy) {
	t.Helper()
	options, err := json.Marshal(netpolicy.Policy{Mode: netpolicy.ModeProxy, ProxyURL: proxy.server.URL})
	if err != nil {
		t.Fatal(err)
	}
	profile := netpolicy.Profile{
		ID: "oauth-network", Name: "OAuth network", Transport: netpolicy.HTTPProxyTransportRef, Options: options, Enabled: true,
	}
	data, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	var params map[string]any
	if err := json.Unmarshal(data, &params); err != nil {
		t.Fatal(err)
	}
	result := make(chan IPCResponse, 1)
	go func() {
		result <- d.handleIPC(t.Context(), IPCRequest{Method: "network_profiles.upsert", Params: params})
	}()
	var response IPCResponse
	select {
	case response = <-result:
	case <-time.After(3 * time.Second):
		t.Fatal("profile update blocked behind an OAuth driver call")
	}
	if !response.OK {
		t.Fatalf("upsert OAuth network: %s", response.Error)
	}
}

func networkOAuthPublicView(t *testing.T, d *Daemon, ctx context.Context, method string, params map[string]any) AuthorizationSetupView {
	t.Helper()
	response := d.handleIPC(ctx, IPCRequest{Method: method, Params: params})
	if !response.OK {
		t.Fatalf("%s: %s", method, response.Error)
	}
	data, err := json.Marshal(response.Result)
	if err != nil {
		t.Fatal(err)
	}
	var view AuthorizationSetupView
	if err := json.Unmarshal(data, &view); err != nil {
		t.Fatal(err)
	}
	return view
}

func networkOAuthAdvanceParams(t *testing.T, view AuthorizationSetupView) map[string]any {
	t.Helper()
	event := codeSubmitEvent(t, view, "network-code")
	return map[string]any{"sessionID": view.SessionID, "revision": view.Revision, "actionID": event.ActionID, "value": event.Value}
}

func awaitNetworkOAuthDrain(t *testing.T, d *Daemon) {
	t.Helper()
	done := make(chan struct{})
	go func() { d.authWG.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("OAuth network step did not drain")
	}
}

func TestNetworkOAuthPublicCodeExchangeSurvivesFrontendCancellation(t *testing.T) {
	proxy := newNetworkOAuthProxy(t)
	d, id, ctx, _ := newNetworkOAuthDaemon(t, provider.OAuthSetupCode, proxy)
	frontend, cancel := context.WithCancel(ctx)
	view := networkOAuthPublicView(t, d, frontend, "auth.setup.start", map[string]any{"connectionID": id})
	cancel()
	view = networkOAuthPublicView(t, d, ctx, "auth.setup.advance", networkOAuthAdvanceParams(t, view))
	if view.Status != "completed" || view.Activation == nil || !view.Activation.CredentialCommitted {
		t.Fatalf("code credential did not commit: status=%s", view.Status)
	}
	stored, ok := d.store.ConnectionCredentialByID(id)
	if !ok || !strings.Contains(stored.Secret, `"access_token":"network-access"`) || proxy.code.Load() != 1 {
		t.Fatal("public code exchange did not persist the selected proxy's token")
	}
}

func TestNetworkOAuthPublicDeviceAwaitReparentsSelectedClient(t *testing.T) {
	proxy := newNetworkOAuthProxy(t)
	d, id, ctx, flow := newNetworkOAuthDaemon(t, provider.OAuthSetupDevice, proxy)
	gate, entered, release := networkOAuthGate(t)
	flow.beforeAwait = gate
	frontend, cancel := context.WithCancel(ctx)
	defer cancel()
	view := networkOAuthPublicView(t, d, frontend, "auth.setup.start", map[string]any{"connectionID": id})
	awaitAuthorizationSignal(t, entered)
	cancel()
	release()
	awaitNetworkOAuthDrain(t, d)
	view = networkOAuthPublicView(t, d, ctx, "auth.setup.get", map[string]any{"sessionID": view.SessionID})
	if view.Status != "completed" || view.Activation == nil || !view.Activation.CredentialCommitted || proxy.device.Load() != 1 || proxy.await.Load() != 1 {
		t.Fatalf("device lifecycle lost selected client: status=%s begin=%d await=%d", view.Status, proxy.device.Load(), proxy.await.Load())
	}
}

func TestNetworkOAuthPublicCodeCannotRebindAfterProfileABA(t *testing.T) {
	first, replacement := newNetworkOAuthProxy(t), newNetworkOAuthProxy(t)
	d, id, ctx, _ := newNetworkOAuthDaemon(t, provider.OAuthSetupCode, first)
	view := networkOAuthPublicView(t, d, ctx, "auth.setup.start", map[string]any{"connectionID": id})
	params := networkOAuthAdvanceParams(t, view)
	setNetworkOAuthProxy(t, d, replacement)
	setNetworkOAuthProxy(t, d, first)
	response := d.handleIPC(ctx, IPCRequest{Method: "auth.setup.advance", Params: params})
	stored, _ := d.store.ConnectionCredentialByID(id)
	if response.OK || stored.Secret != "original-secret" || first.calls() != 0 || replacement.calls() != 0 {
		t.Fatal("old code session acquired a replacement binding after profile ABA")
	}
}

func TestNetworkOAuthPublicDeviceAwaitCannotRebindAfterProfileChange(t *testing.T) {
	first, replacement := newNetworkOAuthProxy(t), newNetworkOAuthProxy(t)
	d, id, ctx, flow := newNetworkOAuthDaemon(t, provider.OAuthSetupDevice, first)
	gate, entered, release := networkOAuthGate(t)
	flow.beforeAwait = gate
	view := networkOAuthPublicView(t, d, ctx, "auth.setup.start", map[string]any{"connectionID": id})
	awaitAuthorizationSignal(t, entered)
	setNetworkOAuthProxy(t, d, replacement)
	release()
	awaitNetworkOAuthDrain(t, d)
	view = networkOAuthPublicView(t, d, ctx, "auth.setup.get", map[string]any{"sessionID": view.SessionID})
	stored, _ := d.store.ConnectionCredentialByID(id)
	if stored.Secret != "original-secret" || view.Status == "completed" || view.Status == "awaiting_user" || first.device.Load() != 1 || first.await.Load() != 0 || replacement.calls() != 0 {
		t.Fatal("retired device session dispatched or committed using a new network")
	}
}

func TestNetworkOAuthResolveAndRefreshUseSelectedClient(t *testing.T) {
	proxy := newNetworkOAuthProxy(t)
	d, id, ctx, flow := newNetworkOAuthDaemon(t, provider.OAuthSetupCode, proxy)
	flow.resolveHTTP = true
	state, err := provider.EncodeOAuthTokenState(provider.OAuthTokenState{AccessToken: "original-access", RefreshToken: "original-refresh"})
	if err != nil {
		t.Fatal(err)
	}
	before, _ := d.store.ConnectionCredentialByID(id)
	// Seed fixture state before taking the route's credential revision.
	if _, err := d.store.CompareAndSwapConnectionCredential(ctx, before, state, store.PrincipalReplacement); err != nil {
		t.Fatal(err)
	}
	route := credentialRefreshRoute(t, d, id)
	current, err := d.resolveCredential(ctx, route)
	if err != nil || current.Secret != "original-access" || proxy.resolve.Load() != 1 {
		t.Fatalf("resolve did not use configured OAuth client: %v", err)
	}
	refreshed, err := d.refreshCredential(ctx, route, current)
	if err != nil || refreshed.Secret != "network-access" || proxy.refresh.Load() != 1 || proxy.resolve.Load() != 3 {
		t.Fatalf("refresh/replacement resolution lost selected client: err=%v refresh=%d resolve=%d", err, proxy.refresh.Load(), proxy.resolve.Load())
	}
	stored, _ := d.store.ConnectionCredentialByID(id)
	if !strings.Contains(stored.Secret, `"refresh_token":"network-refresh"`) || refreshed.Generation != stored.Revision {
		t.Fatal("selected-network refresh did not commit durable token state")
	}
}

func TestNetworkOAuthProfileChangeFencesPendingStateAndCredential(t *testing.T) {
	for _, stage := range []string{"device-begin", "code-commit", "device-commit", "refresh-commit"} {
		t.Run(stage, func(t *testing.T) {
			first, replacement := newNetworkOAuthProxy(t), newNetworkOAuthProxy(t)
			mode := provider.OAuthSetupCode
			if strings.HasPrefix(stage, "device-") {
				mode = provider.OAuthSetupDevice
			}
			d, id, ctx, flow := newNetworkOAuthDaemon(t, mode, first)
			gate, entered, release := networkOAuthGate(t)
			if stage == "device-begin" {
				flow.afterBegin = gate
			} else {
				flow.beforeCommit = gate
			}
			before, _ := d.store.ConnectionCredentialByID(id)
			var run func() bool
			switch stage {
			case "code-commit":
				view := networkOAuthPublicView(t, d, ctx, "auth.setup.start", map[string]any{"connectionID": id})
				params := networkOAuthAdvanceParams(t, view)
				run = func() bool { return d.handleIPC(ctx, IPCRequest{Method: "auth.setup.advance", Params: params}).OK }
			case "refresh-commit":
				state, err := provider.EncodeOAuthTokenState(provider.OAuthTokenState{AccessToken: "original-access", RefreshToken: "original-refresh"})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := d.store.CompareAndSwapConnectionCredential(ctx, before, state, store.PrincipalReplacement); err != nil {
					t.Fatal(err)
				}
				before, _ = d.store.ConnectionCredentialByID(id)
				route := credentialRefreshRoute(t, d, id)
				run = func() bool {
					_, err := d.refreshCredential(ctx, route, kernel.Credential{ConnectionID: id, Type: "oauth2", Secret: "original-access", Generation: before.Revision})
					return err == nil
				}
			default:
				run = func() bool {
					return d.handleIPC(ctx, IPCRequest{Method: "auth.setup.start", Params: map[string]any{"connectionID": id}}).OK
				}
			}
			result := make(chan bool, 1)
			go func() { result <- run() }()
			awaitAuthorizationSignal(t, entered)
			// The update must finish while provider I/O is still in flight.
			setNetworkOAuthProxy(t, d, replacement)
			release()
			select {
			case succeeded := <-result:
				if succeeded && stage != "device-commit" {
					t.Fatal("retired OAuth result was acknowledged as successful")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("retired OAuth call did not return")
			}
			awaitNetworkOAuthDrain(t, d)
			after, _ := d.store.ConnectionCredentialByID(id)
			if after.Secret != before.Secret || after.Revision != before.Revision || replacement.calls() != 0 {
				t.Fatal("late OAuth result crossed the network-change credential fence")
			}
			sessions := d.authorizationSessions()
			sessions.mu.Lock()
			for _, session := range sessions.byID {
				if session.status == "awaiting_user" || session.status == "completed" || session.setupState.Encoded() != "" {
					t.Error("retired network result published private setup state or completion")
				}
			}
			sessions.mu.Unlock()
		})
	}
}
