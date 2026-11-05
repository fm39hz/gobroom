package codex

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/fm39hz/gobroom/pkg/provider"
	"golang.org/x/oauth2"
)

const (
	defaultClientID     = "app_EMoamEEZ73f0CkXaXp7hrann"
	defaultAuthURL      = "https://auth.openai.com/oauth/authorize"
	defaultTokenURL     = "https://auth.openai.com/oauth/token"
	defaultRedirect     = "http://localhost:1455/auth/callback"
	accountContextKey   = "codex.account_id"
	oauthRequestTimeout = 30 * time.Second
)

type authFlow struct {
	config oauth2.Config
}

// NewAuthFlow builds an independent Codex OAuth authorization-code flow.
// OAuth endpoint/client values may be overridden in the provider's
// AuthOptions, which also permits isolated local fixtures.
func NewAuthFlow(options provider.AuthOptions) (provider.AuthFlow, error) {
	oauthOptions := provider.OAuthFlowOptions{}
	if options.OAuth != nil {
		oauthOptions = *options.OAuth
	}
	if oauthOptions.ClientID == "" {
		oauthOptions.ClientID = defaultClientID
	}
	if oauthOptions.AuthURL == "" {
		oauthOptions.AuthURL = defaultAuthURL
	}
	if oauthOptions.TokenURL == "" {
		oauthOptions.TokenURL = defaultTokenURL
	}
	if oauthOptions.RedirectURL == "" {
		oauthOptions.RedirectURL = defaultRedirect
	}
	if len(oauthOptions.Scopes) == 0 {
		oauthOptions.Scopes = []string{"openid", "email", "profile", "offline_access"}
	}
	if strings.TrimSpace(oauthOptions.ClientID) != oauthOptions.ClientID || oauthOptions.ClientID == "" {
		return nil, fmt.Errorf("Codex OAuth options are invalid")
	}
	if err := validateOAuthEndpoint(oauthOptions.AuthURL); err != nil {
		return nil, fmt.Errorf("Codex OAuth options are invalid")
	}
	if err := validateOAuthEndpoint(oauthOptions.TokenURL); err != nil {
		return nil, fmt.Errorf("Codex OAuth options are invalid")
	}
	if !strings.Contains(oauthOptions.RedirectURL, "://") {
		return nil, fmt.Errorf("Codex OAuth options are invalid")
	}
	if err := validateRedirectTarget(oauthOptions.RedirectURL); err != nil {
		return nil, fmt.Errorf("Codex OAuth options are invalid")
	}
	config := oauth2.Config{
		ClientID: oauthOptions.ClientID,
		Endpoint: oauth2.Endpoint{
			AuthURL:   oauthOptions.AuthURL,
			TokenURL:  oauthOptions.TokenURL,
			AuthStyle: oauth2.AuthStyleInParams,
		},
		Scopes:      append([]string(nil), oauthOptions.Scopes...),
		RedirectURL: oauthOptions.RedirectURL,
	}
	base := authFlow{config: config}
	driver, err := provider.NewAuthorizationCodeDriver(base, provider.AuthorizationCodeOptions{
		RedirectURL:      oauthOptions.RedirectURL,
		CallbackRequired: false,
	}, base.authorizationURL, base.exchangeCode)
	if err != nil {
		return nil, fmt.Errorf("Codex authorization setup is invalid")
	}
	return driver, nil
}

func validateOAuthEndpoint(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() || u.Host == "" || u.User != nil || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return fmt.Errorf("invalid OAuth endpoint")
	}
	if u.Scheme == "http" {
		host := strings.Trim(u.Hostname(), "[]")
		ip := net.ParseIP(host)
		if !strings.EqualFold(host, "localhost") && (ip == nil || !ip.IsLoopback()) {
			return fmt.Errorf("unencrypted OAuth endpoints must use loopback")
		}
	}
	return nil
}

func validateRedirectTarget(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() || u.Scheme != "http" || u.Host == "" || u.User != nil || u.Fragment != "" || u.Path == "" {
		return fmt.Errorf("invalid Codex redirect target")
	}
	host := strings.Trim(u.Hostname(), "[]")
	ip := net.ParseIP(host)
	if !strings.EqualFold(host, "localhost") && (ip == nil || !ip.IsLoopback()) {
		return fmt.Errorf("Codex redirects must use loopback")
	}
	return nil
}

func (authFlow) ID() string { return "codex-oauth" }

func (authFlow) SetupSchema() provider.SetupSchema { return provider.SetupSchema{} }

func (authFlow) Resolve(_ context.Context, input provider.AuthInput) (provider.Credential, error) {
	envelope, err := decodeCredential(input.Secret)
	if err != nil {
		return provider.Credential{}, fmt.Errorf("Codex credential requires authorization")
	}
	credential := provider.Credential{
		ConnectionID:   input.ConnectionID,
		Type:           input.Type,
		Secret:         envelope.AccessToken,
		ExpiresAt:      envelope.ExpiresAt,
		RequestHeaders: make(http.Header),
		AuthContext:    provider.AuthContext{accountContextKey: envelope.AccountID},
	}
	credential.RequestHeaders.Set("ChatGPT-Account-ID", envelope.AccountID)
	if err := credential.ValidateAuthContext(); err != nil {
		return provider.Credential{}, fmt.Errorf("Codex credential requires authorization")
	}
	return credential, nil
}

func (auth authFlow) Refresh(ctx context.Context, input provider.AuthInput, current provider.Credential) (provider.CredentialState, error) {
	envelope, err := decodeCredential(input.Secret)
	if err != nil || envelope.RefreshToken == "" {
		return provider.CredentialState{}, fmt.Errorf("Codex credential requires authorization")
	}
	if current.ConnectionID != "" && input.ConnectionID != current.ConnectionID {
		return provider.CredentialState{}, fmt.Errorf("Codex credential requires authorization")
	}
	if boundAccount := current.AuthContext[accountContextKey]; boundAccount != "" && boundAccount != envelope.AccountID {
		return provider.CredentialState{}, fmt.Errorf("Codex credential requires authorization")
	}
	client, requestContext, err := oauthHTTPClient(ctx)
	if err != nil {
		return provider.CredentialState{}, fmt.Errorf("Codex token refresh failed")
	}
	requestContext = context.WithValue(requestContext, oauth2.HTTPClient, client)
	seed := &oauth2.Token{RefreshToken: envelope.RefreshToken, Expiry: time.Unix(1, 0)}
	token, err := auth.config.TokenSource(requestContext, seed).Token()
	if err != nil || !validToken(token) {
		return provider.CredentialState{}, fmt.Errorf("Codex token refresh failed")
	}
	accountID, idToken, metadataErr := tokenAccountMetadata(token)
	if metadataErr != nil {
		return provider.CredentialState{}, fmt.Errorf("Codex token refresh failed")
	}
	if accountID == "" {
		accountID = envelope.AccountID
	}
	if accountID != envelope.AccountID {
		return provider.CredentialState{}, fmt.Errorf("Codex token refresh failed")
	}
	refreshToken := token.RefreshToken
	if refreshToken == "" {
		refreshToken = envelope.RefreshToken
	}
	if idToken == "" {
		idToken = envelope.IDToken
	}
	return encodeCredential(credentialEnvelope{
		Version:      credentialEnvelopeVersion,
		AccessToken:  token.AccessToken,
		RefreshToken: refreshToken,
		IDToken:      idToken,
		AccountID:    envelope.AccountID,
		ExpiresAt:    token.Expiry,
	})
}

func (auth authFlow) authorizationURL(_ context.Context, request provider.AuthorizationCodeRequest) (string, error) {
	if request.State == "" || request.Verifier == "" || request.RedirectURL == "" {
		return "", fmt.Errorf("Codex authorization setup is invalid")
	}
	config := auth.config
	config.RedirectURL = request.RedirectURL
	return config.AuthCodeURL(request.State, oauth2.S256ChallengeOption(request.Verifier),
		oauth2.SetAuthURLParam("prompt", "login"),
		oauth2.SetAuthURLParam("id_token_add_organizations", "true"),
		oauth2.SetAuthURLParam("codex_cli_simplified_flow", "true")), nil
}

func (auth authFlow) exchangeCode(ctx context.Context, request provider.AuthorizationCodeExchange) (provider.CredentialState, error) {
	if strings.TrimSpace(request.Code) == "" || request.Verifier == "" || request.RedirectURL == "" {
		return provider.CredentialState{}, fmt.Errorf("Codex authorization exchange failed")
	}
	client, requestContext, err := oauthHTTPClient(ctx)
	if err != nil {
		return provider.CredentialState{}, fmt.Errorf("Codex authorization exchange failed")
	}
	requestContext = context.WithValue(requestContext, oauth2.HTTPClient, client)
	config := auth.config
	config.RedirectURL = request.RedirectURL
	token, err := config.Exchange(requestContext, request.Code, oauth2.VerifierOption(request.Verifier))
	if err != nil || !validToken(token) {
		return provider.CredentialState{}, fmt.Errorf("Codex authorization exchange failed")
	}
	accountID, idToken, err := tokenAccountMetadata(token)
	if err != nil || accountID == "" || token.RefreshToken == "" {
		return provider.CredentialState{}, fmt.Errorf("Codex authorization exchange failed")
	}
	return encodeCredential(credentialEnvelope{
		Version:      credentialEnvelopeVersion,
		AccessToken:  token.AccessToken,
		RefreshToken: token.RefreshToken,
		IDToken:      idToken,
		AccountID:    accountID,
		ExpiresAt:    token.Expiry,
	})
}

func oauthHTTPClient(ctx context.Context) (*http.Client, context.Context, error) {
	if ctx == nil {
		return nil, nil, fmt.Errorf("OAuth context is required")
	}
	fallback := &http.Client{Timeout: oauthRequestTimeout}
	client, err := provider.ResolveHTTPClient(ctx, fallback)
	if err != nil {
		return nil, nil, err
	}
	return client, ctx, nil
}

func validToken(token *oauth2.Token) bool {
	return token != nil && strings.TrimSpace(token.AccessToken) != "" && !token.Expiry.IsZero() && token.Expiry.After(time.Now())
}

func tokenAccountMetadata(token *oauth2.Token) (accountID, idToken string, err error) {
	if token == nil {
		return "", "", fmt.Errorf("OAuth token is missing")
	}
	if value, ok := token.Extra("account_id").(string); ok {
		accountID = strings.TrimSpace(value)
	}
	if value, ok := token.Extra("id_token").(string); ok {
		idToken = value
		if accountID == "" {
			accountID = accountIDFromIDToken(value)
		}
	}
	return accountID, idToken, nil
}

// accountIDFromIDToken reads an account identifier for request binding only.
// It deliberately does not validate a JWT signature or grant authorization.
func accountIDFromIDToken(raw string) string {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 || len(parts[1]) == 0 || len(parts[1]) > 32*1024 {
		return ""
	}
	claimsJSON, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims struct {
		Auth struct {
			AccountID string `json:"chatgpt_account_id"`
		} `json:"https://api.openai.com/auth"`
	}
	if json.Unmarshal(claimsJSON, &claims) != nil {
		return ""
	}
	return strings.TrimSpace(claims.Auth.AccountID)
}
