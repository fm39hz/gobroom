package kernel

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/net/http/httpguts"
)

// HTTPFollowupPolicy admits bounded HTTP reads after an operation is submitted.
// Zero limits select 64 requests and 1 MiB per response. Header forwarding is
// opt-in, including for credentials on the original origin.
type HTTPFollowupPolicy struct {
	AllowedOrigins   []string `json:"allowedOrigins,omitempty"`
	ForwardHeaders   []string `json:"forwardHeaders,omitempty"`
	MaxRequests      int      `json:"maxRequests,omitempty"`
	MaxResponseBytes int64    `json:"maxResponseBytes,omitempty"`
}

// HTTPFollowups is an opaque, response-scoped read capability. Copies and
// capabilities returned by Execute retain the same authority and request budget.
type HTTPFollowups struct {
	state *httpFollowupState
}

type httpFollowupState struct {
	owner            context.Context
	client           *http.Client
	origins          map[string]struct{}
	headers          http.Header
	maxResponseBytes int64
	remaining        atomic.Int64
}

func (HTTPFollowups) String() string               { return "HTTPFollowups{<redacted>}" }
func (f HTTPFollowups) GoString() string           { return f.String() }
func (HTTPFollowups) MarshalJSON() ([]byte, error) { return []byte(`"<redacted HTTP followups>"`), nil }

func newHTTPFollowups(ctx context.Context, client *http.Client, initial UpstreamRequest, policy HTTPFollowupPolicy) (*HTTPFollowups, error) {
	if ctx == nil {
		return nil, errors.New("HTTP followups require an owner context")
	}
	authority, ok := ctx.Value(credentialHTTPAuthorityKey{}).(credentialHTTPAuthority)
	if !ok {
		return nil, errors.New("HTTP followups require credential authority")
	}
	if err := authority.lease.validateLocal(ctx, authority.scope); err != nil {
		return nil, err
	}
	if policy.MaxRequests < 0 || policy.MaxRequests > 1024 || policy.MaxResponseBytes < 0 || policy.MaxResponseBytes > 8*1024*1024 || len(policy.AllowedOrigins) > 32 || len(policy.ForwardHeaders) > 32 {
		return nil, errors.New("HTTP followup policy exceeds supported limits")
	}
	if policy.MaxRequests == 0 {
		policy.MaxRequests = 64
	}
	if policy.MaxResponseBytes == 0 {
		policy.MaxResponseBytes = 1024 * 1024
	}
	origin, scheme, err := httpFollowupOrigin(initial.URL, false)
	if err != nil {
		return nil, err
	}
	origins := map[string]struct{}{origin: {}}
	for _, raw := range policy.AllowedOrigins {
		allowed, allowedScheme, err := httpFollowupOrigin(raw, true)
		if err != nil {
			return nil, err
		}
		if scheme == "https" && allowedScheme == "http" {
			return nil, errors.New("HTTP followups cannot downgrade HTTPS")
		}
		origins[allowed] = struct{}{}
	}
	selected := make(map[string]struct{}, len(policy.ForwardHeaders))
	for _, name := range policy.ForwardHeaders {
		if !httpFollowupHeaderName(name) {
			return nil, errors.New("invalid HTTP followup header selection")
		}
		canonical := http.CanonicalHeaderKey(name)
		if _, exists := selected[canonical]; exists {
			return nil, errors.New("duplicate HTTP followup header selection")
		}
		selected[canonical] = struct{}{}
	}
	headers := make(http.Header, len(selected))
	for name, values := range initial.Headers {
		canonical := http.CanonicalHeaderKey(name)
		if _, keep := selected[canonical]; !keep {
			continue
		}
		if _, duplicate := headers[canonical]; duplicate || !httpFollowupHeaderValues(values) {
			return nil, errors.New("invalid selected HTTP followup headers")
		}
		headers[canonical] = append([]string(nil), values...)
	}
	if client == nil {
		client = http.DefaultClient
	}
	// GuardHTTPClient copies client settings, fences every RoundTrip, and refuses
	// redirects. Drop only its ambient cookie authority, not the submit client's.
	guarded := authority.lease.GuardHTTPClient(authority.scope, client)
	guarded.Jar = nil
	state := &httpFollowupState{owner: ctx, client: guarded, origins: origins, headers: headers, maxResponseBytes: policy.MaxResponseBytes}
	state.remaining.Store(int64(policy.MaxRequests))
	return &HTTPFollowups{state: state}, nil
}

// Execute performs one approved GET/HEAD. It never submits a new operation,
// follows a redirect, refreshes credentials, or retries a failed dispatch.
func (f *HTTPFollowups) Execute(ctx context.Context, request UpstreamRequest) (UpstreamResponse, error) {
	reject := func(err error) (UpstreamResponse, error) {
		if body, ok := request.Body.(io.Closer); ok {
			_ = body.Close()
		}
		return UpstreamResponse{}, err
	}
	if f == nil || f.state == nil {
		return reject(errors.New("HTTP followup capability is unavailable"))
	}
	s := f.state
	if ctx == nil {
		return reject(errors.New("HTTP followups require a caller context"))
	}
	if err := ctx.Err(); err != nil {
		return reject(err)
	}
	if err := s.owner.Err(); err != nil {
		return reject(err)
	}
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		return reject(errors.New("HTTP followups permit GET and HEAD only"))
	}
	origin, _, err := httpFollowupOrigin(request.URL, false)
	if err != nil {
		return reject(err)
	}
	if _, allowed := s.origins[origin]; !allowed {
		return reject(errors.New("HTTP followup origin is not approved"))
	}
	headers := s.headers.Clone()
	seen := make(map[string]struct{}, len(request.Headers))
	for name, values := range request.Headers {
		if !httpFollowupHeaderName(name) || !httpFollowupHeaderValues(values) {
			return reject(errors.New("invalid HTTP followup caller headers"))
		}
		canonical := http.CanonicalHeaderKey(name)
		if _, duplicate := seen[canonical]; duplicate {
			return reject(errors.New("duplicate HTTP followup caller headers"))
		}
		seen[canonical] = struct{}{}
		headers[canonical] = append([]string(nil), values...)
	}
	// Keep both parents active through response consumption, even when a decoder
	// supplies Background. Closing one body must not cancel the shared owner.
	var derived context.Context
	var cancel context.CancelFunc
	if deadline, ok := s.owner.Deadline(); ok {
		derived, cancel = context.WithDeadline(ctx, deadline)
	} else {
		derived, cancel = context.WithCancel(ctx)
	}
	stopOwner := context.AfterFunc(s.owner, cancel)
	cleanup := func() { stopOwner(); cancel() }
	if err := s.owner.Err(); err != nil {
		cleanup()
		return reject(err)
	}
	req, err := http.NewRequestWithContext(derived, request.Method, request.URL, request.Body)
	if err != nil {
		cleanup()
		return reject(httpFollowupError{cause: err})
	}
	req.Header = headers
	req.GetBody = nil
	// Prevent net/http's reused-connection replay even for an empty GET: the
	// shared request budget authorizes this dispatch, not an implicit retry.
	if req.Body == nil || req.Body == http.NoBody {
		req.Body = io.NopCloser(strings.NewReader(""))
	}
	for {
		remaining := s.remaining.Load()
		if remaining <= 0 {
			cleanup()
			return reject(errors.New("HTTP followup request budget exhausted"))
		}
		if s.remaining.CompareAndSwap(remaining, remaining-1) {
			break
		}
	}
	response, err := s.client.Do(req)
	if err != nil {
		cleanup()
		// net/http and the guarded RoundTripper own request-body closure after
		// Do. Preserve parent deadline/cancellation when their hook won a race.
		if ownerErr := s.owner.Err(); ownerErr != nil {
			return UpstreamResponse{}, ownerErr
		}
		if callerErr := ctx.Err(); callerErr != nil {
			return UpstreamResponse{}, callerErr
		}
		return UpstreamResponse{}, httpFollowupError{cause: err}
	}
	body := &httpFollowupBody{ReadCloser: http.MaxBytesReader(nil, response.Body, s.maxResponseBytes), cleanup: cleanup}
	return UpstreamResponse{Status: response.StatusCode, Headers: response.Header, Body: body, Followups: f}, nil
}

// Transport errors can include presigned URLs. Keep their identity available
// for errors.Is/As without disclosing the URL through ordinary formatting.
type httpFollowupError struct{ cause error }

func (httpFollowupError) Error() string      { return "HTTP followup request failed" }
func (e httpFollowupError) Unwrap() error    { return e.cause }
func (e httpFollowupError) String() string   { return e.Error() }
func (e httpFollowupError) GoString() string { return e.Error() }

type httpFollowupBody struct {
	io.ReadCloser
	cleanup  func()
	once     sync.Once
	closeErr error
}

func (b *httpFollowupBody) Close() error {
	b.once.Do(func() {
		b.cleanup()
		b.closeErr = b.ReadCloser.Close()
	})
	return b.closeErr
}

// Canonicalize only the origin; paths/queries remain meaningful request data.
// Explicit origins cannot smuggle credentials, a path, a query or a fragment.
func httpFollowupOrigin(raw string, originOnly bool) (string, string, error) {
	invalid := errors.New("invalid HTTP followup origin")
	u, err := url.Parse(raw)
	if err != nil || u == nil {
		return "", "", invalid
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Opaque != "" || u.Host == "" || !httpguts.ValidHostHeader(u.Host) || u.User != nil || strings.Contains(raw, "#") || strings.HasSuffix(u.Host, ":") {
		return "", "", invalid
	}
	if originOnly && (u.Path != "" || u.RawQuery != "" || u.ForceQuery) {
		return "", "", invalid
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || strings.Contains(host, "%") {
		return "", "", invalid
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Is6() != strings.HasPrefix(u.Host, "[") {
			return "", "", invalid
		}
		host = ip.String()
	} else {
		if strings.Contains(host, ":") || strings.HasPrefix(u.Host, "[") {
			return "", "", invalid
		}
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if scheme == "https" {
			port = "443"
		}
	} else {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", "", invalid
		}
		port = strconv.Itoa(n)
	}
	return scheme + "://" + net.JoinHostPort(host, port), scheme, nil
}

func httpFollowupHeaderName(name string) bool {
	if !httpguts.ValidHeaderFieldName(name) {
		return false
	}
	switch strings.ToLower(name) {
	case "host", "content-length", "transfer-encoding", "set-cookie", "connection", "proxy-connection", "keep-alive", "proxy-authenticate", "proxy-authorization", "te", "trailer", "upgrade":
		return false
	}
	return true
}

func httpFollowupHeaderValues(values []string) bool {
	for _, value := range values {
		if !httpguts.ValidHeaderFieldValue(value) {
			return false
		}
	}
	return true
}
