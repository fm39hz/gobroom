package codex_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/fm39hz/gobroom/pkg/provider"
	"github.com/fm39hz/gobroom/providers/codex"
	"golang.org/x/oauth2"
)

const (
	testClientID  = "codex-fixture-client"
	accessMarker  = "fixture-access-secret"
	refreshMarker = "fixture-refresh-secret"
	accountMarker = "fixture-account-private"
)

func fixtureAuthOptions(issuer string) provider.AuthOptions {
	return provider.AuthOptions{OAuth: &provider.OAuthFlowOptions{
		ClientID:    testClientID,
		AuthURL:     issuer + "/authorize",
		TokenURL:    issuer + "/token",
		RedirectURL: "http://127.0.0.1:0/callback",
	}}
}

func newFixtureFlow(t *testing.T, issuer string) (provider.AuthFlow, provider.AuthorizationFlow) {
	t.Helper()
	flow, err := codex.NewAuthFlow(fixtureAuthOptions(issuer))
	if err != nil {
		t.Fatalf("create Codex auth flow: %v", err)
	}
	authorization, ok := flow.(provider.AuthorizationFlow)
	if !ok {
		t.Fatal("Codex auth flow does not expose the public authorization contract")
	}
	return flow, authorization
}

func testIDToken(t *testing.T, accountID string) string {
	t.Helper()
	header, _ := json.Marshal(map[string]string{"alg": "none", "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{"https://api.openai.com/auth": map[string]string{"chatgpt_account_id": accountID}})
	return base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(claims) + ".fixture-signature"
}

func writeOAuthJSON(w http.ResponseWriter, tokenResponse string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(tokenResponse))
}

func completeAuthorization(t *testing.T, authorization provider.AuthorizationFlow, port, code string) provider.CredentialState {
	t.Helper()
	started, err := authorization.BeginAuthorization(context.Background(), provider.AuthInput{})
	if err != nil || !started.PrepareCallbacks || len(started.Callbacks) != 1 {
		t.Fatalf("begin authorization: err=%v", err)
	}
	callbackURL := "http://127.0.0.1:" + port + "/callback"
	ready, err := authorization.AdvanceAuthorization(context.Background(), started.State, provider.AuthorizationEvent{
		Kind:      provider.AuthorizationCallbacksReady,
		Callbacks: []provider.AuthorizationCallbackResource{{ActionID: "callback", URL: callbackURL, Mode: provider.AuthorizationCallbackLoopback}},
	})
	if err != nil {
		t.Fatalf("prepare callback: %v", err)
	}
	var consentURL string
	for _, action := range ready.Actions {
		if action.ID == "consent" {
			consentURL = action.URL
		}
	}
	consent, err := url.Parse(consentURL)
	if err != nil || consent == nil {
		t.Fatalf("missing consent URL: %v", err)
	}
	state := consent.Query().Get("state")
	completed, err := authorization.AdvanceAuthorization(context.Background(), ready.State, provider.AuthorizationEvent{
		Kind: provider.AuthorizationSubmit, ActionID: "callback",
		Value: json.RawMessage(`{"url":"` + callbackURL + `?code=` + url.QueryEscape(code) + `&state=` + url.QueryEscape(state) + `"}`),
	})
	if err != nil || completed.Credential == nil {
		t.Fatalf("exchange authorization code: err=%v", err)
	}
	return *completed.Credential
}

func TestCodexPKCEAuthorization(t *testing.T) {
	var tokenRequests int
	var challenge string
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" {
			http.NotFound(w, r)
			return
		}
		tokenRequests++
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse exchange form: %v", err)
			return
		}
		if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("client_id") != testClientID ||
			r.Form.Get("code") != "fixture-code" || r.Form.Get("code_verifier") == "" || r.Form.Get("redirect_uri") == "" {
			t.Errorf("authorization exchange omitted required PKCE fields")
		}
		if oauth2.S256ChallengeFromVerifier(r.Form.Get("code_verifier")) != challenge {
			t.Errorf("authorization code verifier does not match the advertised S256 challenge")
		}
		writeOAuthJSON(w, `{"access_token":"`+accessMarker+`","refresh_token":"`+refreshMarker+`","id_token":"`+testIDToken(t, accountMarker)+`","expires_in":3600}`)
	}))
	defer issuer.Close()

	flow, authorization := newFixtureFlow(t, issuer.URL)
	started, err := authorization.BeginAuthorization(context.Background(), provider.AuthInput{})
	if err != nil || !started.PrepareCallbacks || len(started.Callbacks) != 1 {
		t.Fatalf("begin authorization: transition=%#v err=%v", started, err)
	}
	ready, err := authorization.AdvanceAuthorization(context.Background(), started.State, provider.AuthorizationEvent{
		Kind:      provider.AuthorizationCallbacksReady,
		Callbacks: []provider.AuthorizationCallbackResource{{ActionID: "callback", URL: "http://127.0.0.1:43129/callback", Mode: provider.AuthorizationCallbackLoopback}},
	})
	if err != nil {
		t.Fatalf("complete callback preparation: %v", err)
	}
	var consent string
	for _, action := range ready.Actions {
		if action.ID == "consent" {
			consent = action.URL
		}
	}
	parsed, err := url.Parse(consent)
	if err != nil || parsed == nil {
		t.Fatalf("authorization URL missing: %v", err)
	}
	query := parsed.Query()
	if query.Get("client_id") != testClientID || query.Get("response_type") != "code" || query.Get("code_challenge_method") != "S256" ||
		query.Get("code_challenge") == "" || query.Get("state") == "" || query.Get("redirect_uri") != "http://127.0.0.1:43129/callback" {
		t.Fatalf("authorization request did not bind client, PKCE, state, and callback")
	}
	challenge = query.Get("code_challenge")
	completed, err := authorization.AdvanceAuthorization(context.Background(), ready.State, provider.AuthorizationEvent{
		Kind: provider.AuthorizationSubmit, ActionID: "callback",
		Value: json.RawMessage(`{"url":"http://127.0.0.1:43129/callback?code=fixture-code&state=` + query.Get("state") + `"}`),
	})
	if err != nil || completed.Credential == nil || tokenRequests != 1 {
		t.Fatalf("complete authorization: credential=%v requests=%d err=%v", completed.Credential != nil, tokenRequests, err)
	}
	resolved, err := flow.Resolve(context.Background(), provider.AuthInput{ConnectionID: "connection-a", Type: "oauth2", Secret: completed.Credential.Encoded()})
	if err != nil || resolved.Secret != accessMarker || resolved.AuthContext["codex.account_id"] != accountMarker {
		t.Fatalf("resolved Codex credential lost access/account binding (err=%v)", err)
	}
}

func TestCodexAccountBinding(t *testing.T) {
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" {
			http.NotFound(w, r)
			return
		}
		writeOAuthJSON(w, `{"access_token":"`+accessMarker+`","refresh_token":"`+refreshMarker+`","id_token":"`+testIDToken(t, accountMarker)+`","expires_in":3600}`)
	}))
	defer issuer.Close()
	flow, _ := newFixtureFlow(t, issuer.URL)
	state := completeAuthorization(t, flow.(provider.AuthorizationFlow), "43132", "fixture-code")
	resolved, err := flow.Resolve(context.Background(), provider.AuthInput{ConnectionID: "connection-a", Type: "oauth2", Secret: state.Encoded()})
	if err != nil {
		t.Fatalf("resolve fixture credential: %v", err)
	}
	if resolved.ConnectionID != "connection-a" || resolved.Secret != accessMarker || resolved.RequestHeaders.Get("ChatGPT-Account-ID") != accountMarker {
		t.Fatal("Codex credential did not bind request to its account")
	}
	if resolved.AuthContext["codex.account_id"] != accountMarker {
		t.Fatalf("runtime account context missing: %v", resolved.AuthContext)
	}
	if strings.Contains(resolved.AuthContext["codex.account_id"], accessMarker) {
		t.Fatal("access token leaked into provider runtime metadata")
	}
}

func TestCodexRefreshRotationAndCAS(t *testing.T) {
	var refreshTokens []string
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse refresh form: %v", err)
			return
		}
		if r.Form.Get("grant_type") == "authorization_code" {
			writeOAuthJSON(w, `{"access_token":"`+accessMarker+`","refresh_token":"`+refreshMarker+`","id_token":"`+testIDToken(t, accountMarker)+`","expires_in":3600}`)
			return
		}
		refreshTokens = append(refreshTokens, r.Form.Get("refresh_token"))
		writeOAuthJSON(w, `{"access_token":"rotated-access","id_token":"`+testIDToken(t, accountMarker)+`","expires_in":1800}`)
	}))
	defer issuer.Close()
	flow, authorization := newFixtureFlow(t, issuer.URL)
	current := completeAuthorization(t, authorization, "43133", "fixture-code")
	next, err := flow.Refresh(context.Background(), provider.AuthInput{ConnectionID: "connection-a", Type: "oauth2", Secret: current.Encoded()}, provider.Credential{ConnectionID: "connection-a", Type: "oauth2", Secret: accessMarker})
	if err != nil {
		t.Fatalf("refresh credential: %v", err)
	}
	if len(refreshTokens) != 1 || refreshTokens[0] != refreshMarker {
		t.Fatal("refresh did not use the current envelope refresh token")
	}
	resolved, err := flow.Resolve(context.Background(), provider.AuthInput{ConnectionID: "connection-a", Type: "oauth2", Secret: next.Encoded()})
	if err != nil || resolved.Secret != "rotated-access" || resolved.AuthContext["codex.account_id"] != accountMarker {
		t.Fatalf("rotation lost access/account binding (err=%v)", err)
	}
	if _, err := flow.Refresh(context.Background(), provider.AuthInput{ConnectionID: "connection-a", Type: "oauth2", Secret: next.Encoded()}, resolved); err != nil {
		t.Fatalf("refresh rotated credential again: %v", err)
	}
	if len(refreshTokens) != 2 || refreshTokens[1] != refreshMarker {
		t.Fatal("refresh response without a replacement token did not preserve the prior refresh token")
	}
}

func TestCodexCancelAndReplacement(t *testing.T) {
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer issuer.Close()
	_, authorization := newFixtureFlow(t, issuer.URL)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := authorization.BeginAuthorization(ctx, provider.AuthInput{}); err == nil {
		t.Fatal("authorization started after its owner was canceled")
	}

	started, err := authorization.BeginAuthorization(context.Background(), provider.AuthInput{})
	if err != nil {
		t.Fatal(err)
	}
	ready, err := authorization.AdvanceAuthorization(context.Background(), started.State, provider.AuthorizationEvent{
		Kind:      provider.AuthorizationCallbacksReady,
		Callbacks: []provider.AuthorizationCallbackResource{{ActionID: "callback", URL: "http://127.0.0.1:43130/callback", Mode: provider.AuthorizationCallbackLoopback}},
	})
	if err != nil {
		t.Fatal(err)
	}
	badTarget := `{"url":"http://127.0.0.2:43130/callback?code=late&state=state-value"}`
	if _, err := authorization.AdvanceAuthorization(context.Background(), ready.State, provider.AuthorizationEvent{Kind: provider.AuthorizationSubmit, ActionID: "callback", Value: json.RawMessage(badTarget)}); err == nil {
		t.Fatal("callback for a different loopback target was accepted")
	}
}

func TestCodexProxyAndSecretPrivacy(t *testing.T) {
	var requests int
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != "/token" {
			http.NotFound(w, r)
			return
		}
		writeOAuthJSON(w, `{"access_token":"`+accessMarker+`","refresh_token":"`+refreshMarker+`","id_token":"`+testIDToken(t, accountMarker)+`","expires_in":3600}`)
	}))
	defer issuer.Close()
	flow, authorization := newFixtureFlow(t, issuer.URL)
	input := provider.AuthInput{ConnectionID: "connection-a", Type: "oauth2"}
	started, err := authorization.BeginAuthorization(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	ready, err := authorization.AdvanceAuthorization(context.Background(), started.State, provider.AuthorizationEvent{
		Kind:      provider.AuthorizationCallbacksReady,
		Callbacks: []provider.AuthorizationCallbackResource{{ActionID: "callback", URL: "http://127.0.0.1:43131/callback", Mode: provider.AuthorizationCallbackLoopback}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var consentState string
	for _, action := range ready.Actions {
		if action.ID == "consent" {
			parsed, _ := url.Parse(action.URL)
			consentState = parsed.Query().Get("state")
		}
	}
	completed, err := authorization.AdvanceAuthorization(context.Background(), ready.State, provider.AuthorizationEvent{
		Kind: provider.AuthorizationSubmit, ActionID: "callback",
		Value: json.RawMessage(`{"url":"http://127.0.0.1:43131/callback?code=fixture-code&state=` + consentState + `"}`),
	})
	if err != nil || completed.Credential == nil {
		t.Fatalf("complete fixture authorization: %v", err)
	}
	for _, text := range []string{completed.Credential.String(), completed.Credential.GoString(), string(mustJSON(t, *completed.Credential))} {
		if strings.Contains(text, accessMarker) || strings.Contains(text, refreshMarker) || strings.Contains(text, accountMarker) {
			t.Fatal("credential state stringified or serialized private material")
		}
	}
	if _, err := flow.Resolve(context.Background(), provider.AuthInput{ConnectionID: "connection-a", Type: "oauth2", Secret: completed.Credential.Encoded()}); err != nil {
		t.Fatal("fixture credential could not be resolved")
	}
	if requests != 1 {
		t.Fatalf("unexpected OAuth HTTP request count: %d", requests)
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}
