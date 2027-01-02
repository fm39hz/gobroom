package provider

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/kernel"
)

func TestAnthropicModelSourcePaginatesWithAPIKeyHeaders(t *testing.T) {
	page := 0
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Skipf("network listener unavailable: %v", err)
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "anthropic-secret" || r.Header.Get("anthropic-version") != "2023-06-01" {
			t.Errorf("Anthropic auth headers missing: %#v", r.Header)
		}
		if r.URL.Query().Get("limit") != "1000" {
			t.Errorf("limit=%q", r.URL.Query().Get("limit"))
		}
		page++
		if page == 1 {
			if got := r.URL.Query().Get("after_id"); got != "" {
				t.Errorf("first cursor=%q", got)
			}
			_, _ = fmt.Fprint(w, `{"data":[{"id":"claude-a","display_name":"Claude A"}],"has_more":true,"last_id":"claude-a"}`)
			return
		}
		if got := r.URL.Query().Get("after_id"); got != "claude-a" {
			t.Errorf("next cursor=%q", got)
		}
		_, _ = fmt.Fprint(w, `{"data":[{"id":"claude-b","display_name":"Claude B"}],"has_more":false,"last_id":"claude-b"}`)
	}))
	server.Listener = listener
	server.Start()
	defer server.Close()
	snapshot, err := (AnthropicModelSource{}).ListSnapshot(t.Context(), ModelSourceInput{URL: server.URL, Credential: kernel.Credential{Secret: "anthropic-secret"}, Presentation: kernel.CredentialPresentation{Header: "x-api-key"}, Client: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if !snapshot.Complete || len(snapshot.Models) != 2 || snapshot.Models[0].DisplayName != "Claude A" || snapshot.Models[1].ID != "claude-b" || page != 2 {
		t.Fatalf("snapshot=%#v pages=%d", snapshot, page)
	}
}

func TestHTTPJSONErrorClassifierExtractsQuotaResetFromStructuredBody(t *testing.T) {
	reset := time.Now().Add(4 * time.Minute).UTC().Truncate(time.Second)
	body := []byte(`{"error":{"type":"insufficient_quota","code":"insufficient_quota","message":"You exceeded your current quota","reset_at":"` + reset.Format(time.RFC3339) + `"}}`)
	outcome := (HTTPJSONErrorClassifier{}).ClassifyOutcome(http.StatusTooManyRequests, http.Header{}, body)
	if outcome.Class != kernel.ErrorCooldown || outcome.Cause != kernel.CauseQuotaExhausted || outcome.Retry != kernel.RetryAfter || outcome.Effect != kernel.EffectRejected {
		t.Fatalf("quota outcome=%#v", outcome)
	}
	if delta := outcome.RetryAt.Sub(reset); delta < -time.Second || delta > time.Second {
		t.Fatalf("reset deadline lost: got=%s want=%s", outcome.RetryAt, reset)
	}
	if len(outcome.Limits) != 1 {
		t.Fatalf("quota windows=%#v", outcome.Limits)
	}
	window := outcome.Limits[0]
	if window.Name != "quota" || window.Remaining == nil || *window.Remaining != 0 || window.ResetAt == nil || !window.ResetAt.Equal(reset) || window.Source != kernel.EvidenceErrorBody {
		t.Fatalf("quota window=%#v", window)
	}
	stringError := (HTTPJSONErrorClassifier{}).ClassifyOutcome(http.StatusTooManyRequests, nil, []byte(`{"error":"quota exceeded"}`))
	if stringError.Cause != kernel.CauseQuotaExhausted || len(stringError.Limits) != 1 || stringError.Limits[0].Remaining == nil || *stringError.Limits[0].Remaining != 0 {
		t.Fatalf("string error envelope lost quota evidence: %#v", stringError)
	}
}

func TestHTTPJSONErrorClassifierMergesRootAndNestedErrorEvidence(t *testing.T) {
	reset := time.Now().Add(3 * time.Minute).UTC().Truncate(time.Second)
	body := []byte(`{"type":"insufficient_quota","reset_at":"` + reset.Format(time.RFC3339) + `","error":{"message":"balance unavailable"}}`)
	outcome := (HTTPJSONErrorClassifier{}).ClassifyOutcome(http.StatusConflict, nil, body)
	if outcome.Class != kernel.ErrorCooldown || outcome.Cause != kernel.CauseQuotaExhausted || outcome.Retry != kernel.RetryAfter || !outcome.RetryAt.Equal(reset) {
		t.Fatalf("outer quota/reset fields were dropped by nested error object: %#v", outcome)
	}
	if len(outcome.Limits) != 1 || outcome.Limits[0].Remaining == nil || *outcome.Limits[0].Remaining != 0 || outcome.Limits[0].ResetAt == nil || !outcome.Limits[0].ResetAt.Equal(reset) {
		t.Fatalf("merged quota window=%#v", outcome.Limits)
	}
	arrayEnvelope := []byte(`{"type":"insufficient_quota","reset_at":"` + reset.Format(time.RFC3339) + `","error":[{"message":"balance unavailable"}]}`)
	arrayOutcome := (HTTPJSONErrorClassifier{}).ClassifyOutcome(http.StatusPaymentRequired, nil, arrayEnvelope)
	if arrayOutcome.Cause != kernel.CauseQuotaExhausted || !arrayOutcome.RetryAt.Equal(reset) {
		t.Fatalf("unrecognized nested error shape discarded root evidence: %#v", arrayOutcome)
	}

	outerRetry := []byte(`{"type":"rate_limit_error","details":[{"retryDelay":"47s"}],"error":{"message":"temporarily unavailable","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"RATE_LIMITED"}]}}`)
	retryOutcome := (HTTPJSONErrorClassifier{}).ClassifyOutcome(http.StatusTooManyRequests, nil, outerRetry)
	if retryOutcome.Cause != kernel.CauseRateLimited {
		t.Fatalf("outer/nested evidence changed rate-limit cause: %#v", retryOutcome)
	}
	if remaining := time.Until(retryOutcome.RetryAt); remaining < 46*time.Second || remaining > 48*time.Second {
		t.Fatalf("outer RetryInfo was discarded by nested details: %s", remaining)
	}
}

func TestDecodeModelCatalogSnapshotTracksWhetherAbsenceIsAuthoritative(t *testing.T) {
	complete, err := DecodeModelCatalogSnapshot([]byte(`{"data":[{"id":"a"},{"id":"b"}]}`))
	if err != nil || !complete.Complete || len(complete.Models) != 2 {
		t.Fatalf("complete catalog=%#v err=%v", complete, err)
	}
	for _, body := range []string{
		`{"data":[{"id":"a"}],"has_more":true}`,
		`{"data":[{"id":"a"}],"next_cursor":"cursor"}`,
	} {
		snapshot, err := DecodeModelCatalogSnapshot([]byte(body))
		if err != nil || snapshot.Complete {
			t.Fatalf("paginated catalog treated as complete: %#v err=%v", snapshot, err)
		}
	}
	if _, err := DecodeModelCatalogSnapshot([]byte(`{"ok":true}`)); err == nil {
		t.Fatal("unrecognized model-list shape must not be treated as an empty complete catalog")
	}
}

func TestHTTPJSONErrorClassifierExtractsGeminiRetryDelayWithoutCallingItQuota(t *testing.T) {
	body := []byte(`{"error":{"status":"RESOURCE_EXHAUSTED","message":"The service is temporarily overloaded","details":[{"retryDelay":"45s"}]}}`)
	outcome := (HTTPJSONErrorClassifier{}).ClassifyOutcome(http.StatusTooManyRequests, http.Header{}, body)
	if outcome.Cause != kernel.CauseRateLimited || outcome.Cause == kernel.CauseQuotaExhausted {
		t.Fatalf("non-quota exhaustion was misclassified: %#v", outcome)
	}
	if remaining := time.Until(outcome.RetryAt); remaining < 44*time.Second || remaining > 46*time.Second {
		t.Fatalf("structured retry delay not applied: %s", remaining)
	}
	if len(outcome.Limits) > 0 && outcome.Limits[0].Name == "quota" {
		t.Fatalf("ambiguous resource exhaustion was recorded as quota: %#v", outcome.Limits[0])
	}
}

func TestHTTPJSONErrorClassifierKeeps429RateLimitAndRetryAfterHeader(t *testing.T) {
	reset := time.Now().Add(3 * time.Minute).UTC().Truncate(time.Second)
	headers := make(http.Header)
	headers.Set("Retry-After", reset.Format(http.TimeFormat))
	headers.Set("X-RateLimit-Remaining", "0")
	headers.Set("X-RateLimit-Reset", strconv.FormatInt(reset.Unix(), 10))
	body := []byte(`{"error":{"type":"rate_limit_error","message":"Too many requests"}}`)
	outcome := (HTTPJSONErrorClassifier{}).ClassifyOutcome(http.StatusTooManyRequests, headers, body)
	if outcome.Cause != kernel.CauseRateLimited || outcome.Effect != kernel.EffectRejected || len(outcome.Limits) != 1 || outcome.Limits[0].Name != "rate_limit" {
		t.Fatalf("rate limit outcome=%#v", outcome)
	}
	if delta := outcome.RetryAt.Sub(reset); delta < -time.Second || delta > time.Second {
		t.Fatalf("HTTP-date Retry-After not parsed: got=%s want=%s", outcome.RetryAt, reset)
	}
}

func TestHTTPJSONErrorClassifierExtractsConfiguredLimitHeaderWindows(t *testing.T) {
	options := ErrorClassifierOptions{HTTPJSON: &HTTPJSONErrorClassifierOptions{LimitHeaders: []HTTPHeaderLimitSignal{
		{Name: "requests", Kind: "requests", LimitHeader: "x-provider-request-limit", RemainingHeader: "x-provider-request-remaining", ResetHeader: "x-provider-request-reset"},
		{Name: "tokens", Kind: "tokens", UsedHeader: "x-provider-token-used", RemainingHeader: "x-provider-token-remaining", ResetHeader: "x-provider-token-reset"},
	}}}
	classifier, err := (HTTPJSONErrorClassifier{}).WithOptions(options)
	if err != nil {
		t.Fatal(err)
	}
	requestReset := time.Now().Add(2 * time.Minute).UTC().Truncate(time.Second)
	tokenReset := time.Now().Add(4 * time.Minute).UTC().Truncate(time.Second)
	headers := make(http.Header)
	headers.Set("X-Provider-Request-Limit", "120")
	headers.Set("X-Provider-Request-Remaining", "0")
	headers.Set("X-Provider-Request-Reset", "2m")
	headers.Set("X-Provider-Token-Used", "9000")
	headers.Set("X-Provider-Token-Remaining", "1000")
	headers.Set("X-Provider-Token-Reset", tokenReset.Format(time.RFC3339))
	headers.Set("X-RateLimit-Remaining", "NaN")
	outcome := classifier.(HTTPJSONErrorClassifier).ClassifyOutcome(http.StatusTooManyRequests, headers, []byte(`{"error":{"message":"too many requests"}}`))
	if outcome.Cause != kernel.CauseRateLimited || outcome.RetryAt.Sub(requestReset) < -time.Second || outcome.RetryAt.Sub(requestReset) > time.Second {
		t.Fatalf("a non-exhausted token window extended the request cooldown: %#v want=%s", outcome, requestReset)
	}
	if len(outcome.Limits) != 2 {
		t.Fatalf("configured independent windows not retained: %#v", outcome.Limits)
	}
	requestWindow, tokenWindow := outcome.Limits[0], outcome.Limits[1]
	if requestWindow.Name != "requests" || requestWindow.Kind != "requests" || requestWindow.Limit == nil || *requestWindow.Limit != 120 || requestWindow.Remaining == nil || *requestWindow.Remaining != 0 || requestWindow.ResetAt == nil {
		t.Fatalf("request limit window=%#v", requestWindow)
	}
	if tokenWindow.Name != "tokens" || tokenWindow.Kind != "tokens" || tokenWindow.Used == nil || *tokenWindow.Used != 9000 || tokenWindow.Remaining == nil || *tokenWindow.Remaining != 1000 || tokenWindow.ResetAt == nil || !tokenWindow.ResetAt.Equal(tokenReset) {
		t.Fatalf("token limit window=%#v", tokenWindow)
	}
	if _, err := (HTTPJSONErrorClassifier{}).WithOptions(ErrorClassifierOptions{HTTPJSON: &HTTPJSONErrorClassifierOptions{LimitHeaders: []HTTPHeaderLimitSignal{{Name: "requests", RemainingHeader: "bad header"}}}}); err == nil {
		t.Fatal("invalid configured HTTP header name was accepted")
	}
}

func TestParseHeaderResetUsesObservedAbsoluteAndRelativeForms(t *testing.T) {
	now := time.Unix(1_787_000_000, 0).UTC()
	for _, fixture := range []struct {
		value string
		want  time.Time
	}{
		{value: "1787000000.5", want: time.Unix(1_787_000_000, 500_000_000).UTC()},
		{value: "1787000000500", want: time.UnixMilli(1_787_000_000_500).UTC()},
		{value: "6m0s", want: now.Add(6 * time.Minute)},
		{value: "180", want: now.Add(3 * time.Minute)},
	} {
		if got := parseHeaderReset(fixture.value, now); !got.Equal(fixture.want) {
			t.Errorf("parseHeaderReset(%q)=%s want=%s", fixture.value, got, fixture.want)
		}
	}
	if got := parseHeaderReset("1787000000.5", now.Add(time.Second)); !got.IsZero() {
		t.Fatalf("expired Unix reset was reinterpreted as a relative delay: %s", got)
	}
}

func TestHTTPJSONErrorClassifierUsesResetOnlyForRejectedStatusWindow(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	fiveHourReset := now.Add(5 * time.Hour)
	sevenDayReset := now.Add(7 * 24 * time.Hour)
	classifier := HTTPJSONErrorClassifier{Options: &HTTPJSONErrorClassifierOptions{LimitHeaders: []HTTPHeaderLimitSignal{
		{Name: "5h", Kind: "requests", ExhaustedStatusHeader: "anthropic-ratelimit-unified-5h-status", ExhaustedStatusValues: []string{"rejected"}, ResetHeader: "anthropic-ratelimit-unified-5h-reset"},
		{Name: "7d", Kind: "requests", ExhaustedStatusHeader: "anthropic-ratelimit-unified-7d-status", ExhaustedStatusValues: []string{"rejected"}, ResetHeader: "anthropic-ratelimit-unified-7d-reset"},
	}}}
	headers := make(http.Header)
	headers.Set("Anthropic-Ratelimit-Unified-5h-Status", "rejected")
	headers.Set("Anthropic-Ratelimit-Unified-5h-Reset", strconv.FormatInt(fiveHourReset.Unix(), 10))
	headers.Set("Anthropic-Ratelimit-Unified-7d-Status", "allowed")
	headers.Set("Anthropic-Ratelimit-Unified-7d-Reset", strconv.FormatInt(sevenDayReset.Unix(), 10))
	outcome := classifier.ClassifyOutcome(http.StatusTooManyRequests, headers, []byte(`{"error":{"message":"rate limited"}}`))
	if outcome.RetryAt.Sub(fiveHourReset) < -time.Second || outcome.RetryAt.Sub(fiveHourReset) > time.Second {
		t.Fatalf("allowed 7d window reset incorrectly extended 5h rejection cooldown: %#v", outcome)
	}
	if len(outcome.Limits) != 2 || outcome.Limits[0].Name != "5h" || outcome.Limits[0].Remaining == nil || *outcome.Limits[0].Remaining != 0 || outcome.Limits[0].ResetAt == nil || !outcome.Limits[0].ResetAt.Equal(fiveHourReset) {
		t.Fatalf("rejected status window was not normalized into exhausted quota evidence: %#v", outcome.Limits)
	}
	if outcome.Limits[1].Name != "7d" || outcome.Limits[1].Remaining != nil || outcome.Limits[1].ResetAt == nil || !outcome.Limits[1].ResetAt.Equal(sevenDayReset) {
		t.Fatalf("allowed status window evidence was not preserved without marking it exhausted: %#v", outcome.Limits[1])
	}
}

func TestHTTPJSONErrorClassifierUsesRateLimitResetAndDeterministicDeadlinePrecedence(t *testing.T) {
	classifier := HTTPJSONErrorClassifier{}
	resetHeader := time.Now().Add(5 * time.Minute).UTC().Truncate(time.Second)
	resetBody := time.Now().Add(9 * time.Minute).UTC().Truncate(time.Second)
	retryHeader := time.Now().Add(2 * time.Minute).UTC().Truncate(time.Second)
	body := []byte(`{"error":{"type":"rate_limit_error","message":"Too many requests"}}`)

	resetOnly := make(http.Header)
	resetOnly.Set("X-RateLimit-Remaining", "0")
	resetOnly.Set("X-RateLimit-Reset", strconv.FormatInt(resetHeader.Unix(), 10))
	outcome := classifier.ClassifyOutcome(http.StatusTooManyRequests, resetOnly, body)
	if !outcome.RetryAt.Equal(resetHeader) {
		t.Fatalf("X-RateLimit-Reset did not drive route cooldown: got=%s want=%s", outcome.RetryAt, resetHeader)
	}
	if len(outcome.Limits) != 1 || outcome.Limits[0].Remaining == nil || *outcome.Limits[0].Remaining != 0 || outcome.Limits[0].ResetAt == nil || !outcome.Limits[0].ResetAt.Equal(resetHeader) {
		t.Fatalf("rate limit window lost reset/remaining evidence: %#v", outcome.Limits)
	}

	conflicting := make(http.Header)
	conflicting.Set("Retry-After", retryHeader.Format(http.TimeFormat))
	conflicting.Set("X-RateLimit-Reset", strconv.FormatInt(resetHeader.Unix(), 10))
	outcome = classifier.ClassifyOutcome(http.StatusTooManyRequests, conflicting, body)
	if delta := outcome.RetryAt.Sub(retryHeader); delta < -time.Second || delta > time.Second {
		t.Fatalf("Retry-After must outrank reset header: got=%s want=%s", outcome.RetryAt, retryHeader)
	}

	conflictingBody := []byte(`{"error":{"type":"rate_limit_error","message":"Too many requests","reset_at":"` + resetBody.Format(time.RFC3339) + `","retry_after":"75s"}}`)
	outcome = classifier.ClassifyOutcome(http.StatusTooManyRequests, conflicting, conflictingBody)
	if delta := outcome.RetryAt.Sub(resetBody); delta < -time.Second || delta > time.Second {
		t.Fatalf("provider error reset must outrank response retry signals: got=%s want=%s", outcome.RetryAt, resetBody)
	}

	bodyRetryOnly := []byte(`{"error":{"type":"rate_limit_error","message":"Too many requests","retry_after":"75s"}}`)
	outcome = classifier.ClassifyOutcome(http.StatusTooManyRequests, resetOnly, bodyRetryOnly)
	if delta := outcome.RetryAt.Sub(resetHeader); delta < -time.Second || delta > time.Second {
		t.Fatalf("reset header must outrank provider retry delay: got=%s want=%s", outcome.RetryAt, resetHeader)
	}
	invalidRequest := classifier.ClassifyOutcome(http.StatusBadRequest, resetOnly, []byte(`{"error":{"message":"invalid request"}}`))
	if invalidRequest.Retry != kernel.RetryNever || !invalidRequest.RetryAt.IsZero() {
		t.Fatalf("non-retryable request error inherited a retry deadline: %#v", invalidRequest)
	}
}

func TestHTTPJSONErrorClassifierKeepsCoarseClassAlignedWithRichCause(t *testing.T) {
	classifier := HTTPJSONErrorClassifier{}
	invalidQuotaMention := []byte(`{"error":{"message":"quota parameter is invalid for this request"}}`)
	class := classifier.Classify(http.StatusBadRequest, invalidQuotaMention)
	outcome := classifier.ClassifyOutcome(http.StatusBadRequest, nil, invalidQuotaMention)
	if class != kernel.ErrorTerminal || outcome.Class != class || outcome.Cause != kernel.CauseRequestInvalid {
		t.Fatalf("invalid request was misclassified as quota retry: class=%s outcome=%#v", class, outcome)
	}

	exhaustedQuota := []byte(`{"error":{"code":"insufficient_quota","message":"quota exceeded"}}`)
	class = classifier.Classify(http.StatusPaymentRequired, exhaustedQuota)
	outcome = classifier.ClassifyOutcome(http.StatusPaymentRequired, nil, exhaustedQuota)
	if class != kernel.ErrorCooldown || outcome.Class != class || outcome.Cause != kernel.CauseQuotaExhausted {
		t.Fatalf("explicit quota exhaustion was not retryable: class=%s outcome=%#v", class, outcome)
	}

	authOutcome := classifier.ClassifyOutcome(http.StatusUnauthorized, nil, []byte(`{"error":{"message":"invalid api key"}}`))
	if authOutcome.Cause != kernel.CauseAuth || authOutcome.Scope != kernel.ScopeConnection || authOutcome.Retry != kernel.RetryNever || authOutcome.Effect != kernel.EffectRejected {
		t.Fatalf("authentication failure did not carry permanent connection-scoped evidence: %#v", authOutcome)
	}
	for _, fixture := range []struct {
		status int
		body   string
		cause  kernel.OutcomeCause
		class  kernel.ErrorClass
	}{
		{status: http.StatusNotFound, body: `{"error":"invalid api key"}`, cause: kernel.CauseModelNotFound, class: kernel.ErrorTerminal},
		{status: http.StatusInternalServerError, body: `{"error":"unauthorized"}`, cause: kernel.CauseCapacity, class: kernel.ErrorCooldown},
		{status: http.StatusBadRequest, body: `{"error":"authentication parameter invalid"}`, cause: kernel.CauseRequestInvalid, class: kernel.ErrorTerminal},
	} {
		outcome := classifier.ClassifyOutcome(fixture.status, nil, []byte(fixture.body))
		if outcome.Class != fixture.class || outcome.Cause != fixture.cause {
			t.Fatalf("HTTP status/body precedence mismatch: status=%d class=%s/%s cause=%s/%s", fixture.status, outcome.Class, fixture.class, outcome.Cause, fixture.cause)
		}
	}
}

func TestHTTPJSONErrorClassifierHandlesTypedQuotaStatusesAndGenericConflict(t *testing.T) {
	classifier := HTTPJSONErrorClassifier{}
	reset := time.Now().Add(2 * time.Minute).UTC().Truncate(time.Second)
	quotaBody := []byte(`{"error":{"code":"PLAN_EXHAUSTED","message":"weekly quota exhausted","reset_at":"` + reset.Format(time.RFC3339) + `"}}`)
	for _, status := range []int{http.StatusConflict, http.StatusForbidden} {
		class := classifier.Classify(status, quotaBody)
		outcome := classifier.ClassifyOutcome(status, nil, quotaBody)
		if class != kernel.ErrorCooldown || outcome.Class != class || outcome.Cause != kernel.CauseQuotaExhausted || outcome.Retry != kernel.RetryAfter {
			t.Fatalf("typed quota evidence did not override HTTP %d default: class=%s outcome=%#v", status, class, outcome)
		}
	}

	custom := HTTPJSONErrorClassifier{Options: &HTTPJSONErrorClassifierOptions{QuotaHTTPStatuses: []int{418}, CodePath: "/error/code", QuotaCodes: []string{"ACCOUNT_DRY"}, ResetAtPath: "/error/reset_at"}}
	customBody := []byte(`{"error":{"code":"ACCOUNT_DRY","message":"balance exhausted","reset_at":"` + reset.Format(time.RFC3339) + `"}}`)
	class := custom.Classify(http.StatusTeapot, customBody)
	outcome := custom.ClassifyOutcome(http.StatusTeapot, nil, customBody)
	if class != kernel.ErrorCooldown || outcome.Class != class || outcome.Cause != kernel.CauseQuotaExhausted || !outcome.RetryAt.Equal(reset) {
		t.Fatalf("manifest quota HTTP status was not honored: class=%s outcome=%#v", class, outcome)
	}

	conflict := classifier.ClassifyOutcome(http.StatusConflict, nil, []byte(`{"error":{"message":"resource conflict"}}`))
	if conflict.Class != kernel.ErrorCooldown || conflict.Cause != kernel.CauseOverloaded || conflict.Retry != kernel.RetryAfter || conflict.Effect != kernel.EffectUnknown {
		t.Fatalf("generic 409 outcome disagrees with coarse cooldown: %#v", conflict)
	}
	scoped := HTTPJSONErrorClassifier{Options: &HTTPJSONErrorClassifierOptions{CapacityScope: kernel.ScopeProvider}}
	conflict = scoped.ClassifyOutcome(http.StatusConflict, nil, []byte(`{"error":{"message":"resource conflict"}}`))
	if conflict.Cause != kernel.CauseOverloaded || conflict.Scope != kernel.ScopeProvider {
		t.Fatalf("configured capacity scope was not applied to overloaded conflict: %#v", conflict)
	}
	if _, err := (HTTPJSONErrorClassifier{}).WithOptions(ErrorClassifierOptions{HTTPJSON: &HTTPJSONErrorClassifierOptions{QuotaHTTPStatuses: []int{399}}}); err == nil {
		t.Fatal("invalid quota HTTP status was accepted")
	}
}

func TestHTTPJSONErrorClassifierAppliesOrderedTypedScopeSignals(t *testing.T) {
	classifier := HTTPJSONErrorClassifier{Options: &HTTPJSONErrorClassifierOptions{
		DefaultScope: kernel.ScopeRoute, CapacityScope: kernel.ScopeConnection,
		ScopeSignals: []HTTPJSONScopeSignal{
			{Cause: kernel.CauseOverloaded, Codes: []string{"region_capacity"}, Scope: kernel.ScopeProvider},
			{Cause: kernel.CauseOverloaded, Types: []string{"resource_exhausted"}, Scope: kernel.ScopeConnection},
		},
	}}
	body := []byte(`{"error":{"code":"REGION_CAPACITY","status":"RESOURCE_EXHAUSTED","message":"regional capacity exhausted"}}`)
	outcome := classifier.ClassifyOutcome(http.StatusConflict, nil, body)
	if outcome.Cause != kernel.CauseOverloaded || outcome.Scope != kernel.ScopeProvider {
		t.Fatalf("first matching typed scope signal did not win: %#v", outcome)
	}
	other := classifier.ClassifyOutcome(http.StatusConflict, nil, []byte(`{"error":{"status":"RESOURCE_EXHAUSTED","message":"regional capacity exhausted"}}`))
	if other.Cause != kernel.CauseOverloaded || other.Scope != kernel.ScopeConnection {
		t.Fatalf("secondary typed scope signal did not match its envelope: %#v", other)
	}
	if _, err := (HTTPJSONErrorClassifier{}).WithOptions(ErrorClassifierOptions{HTTPJSON: &HTTPJSONErrorClassifierOptions{ScopeSignals: []HTTPJSONScopeSignal{{Scope: kernel.ScopeProvider}}}}); err == nil {
		t.Fatal("unconditional scope signal was accepted")
	}

	fieldClassifier := HTTPJSONErrorClassifier{Options: &HTTPJSONErrorClassifierOptions{
		ScopeSignals: []HTTPJSONScopeSignal{{
			Cause: kernel.CauseOverloaded,
			Fields: []HTTPJSONFieldMatch{
				{Path: "/error/details/owner", Contains: []string{"account"}},
				{Path: "/error/details/region", Equals: []string{"EU-WEST"}},
			},
			Scope: kernel.ScopeConnection,
		}},
	}}
	fieldBody := []byte(`{"error":{"message":"resource conflict","details":{"owner":"organization/account-7","region":"eu-west"}}}`)
	fieldOutcome := fieldClassifier.ClassifyOutcome(http.StatusConflict, nil, fieldBody)
	if fieldOutcome.Cause != kernel.CauseOverloaded || fieldOutcome.Scope != kernel.ScopeConnection {
		t.Fatalf("provider-specific JSON fields did not map to typed connection scope: %#v", fieldOutcome)
	}

	options := ErrorClassifierOptions{HTTPJSON: &HTTPJSONErrorClassifierOptions{ScopeSignals: []HTTPJSONScopeSignal{{
		Fields: []HTTPJSONFieldMatch{{Path: "/error/details/owner", Equals: []string{"organization/account-7"}}}, Scope: kernel.ScopeProvider,
	}}}}
	bound, err := (HTTPJSONErrorClassifier{}).WithOptions(options)
	if err != nil {
		t.Fatal(err)
	}
	options.HTTPJSON.ScopeSignals[0].Fields[0].Equals[0] = "changed"
	boundOutcome := bound.(HTTPJSONErrorClassifier).ClassifyOutcome(http.StatusConflict, nil, fieldBody)
	if boundOutcome.Scope != kernel.ScopeProvider {
		t.Fatalf("bound classifier retained mutable caller-owned matcher slices: %#v", boundOutcome)
	}
}

func TestHTTPJSONErrorClassifierSeparatesOversizedFromInvalidRequests(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		class  kernel.ErrorClass
		cause  kernel.OutcomeCause
	}{
		{400, `{"error":{"message":"This prompt is longer than the free tier allows for a single request.","type":"invalid_request_error","code":"free_rate_limited"}}`, kernel.ErrorCapability, kernel.CauseCapability},
		{400, `{"error":{"message":"Too big","code":"context_length_exceeded"}}`, kernel.ErrorCapability, kernel.CauseCapability},
		{400, `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 210000 tokens > 200000 maximum"}}`, kernel.ErrorCapability, kernel.CauseCapability},
		{400, `{"error":{"code":400,"message":"The input token count (1200000) exceeds the maximum number of tokens allowed (1048576).","status":"INVALID_ARGUMENT"}}`, kernel.ErrorCapability, kernel.CauseCapability},
		{413, `<html>too large</html>`, kernel.ErrorCapability, kernel.CauseCapability},
		{400, `{"error":{"message":"messages: at least one message is required","type":"invalid_request_error"}}`, kernel.ErrorTerminal, kernel.CauseRequestInvalid},
		{429, `{"error":{"message":"quota exceeded, prompt is too long","code":"insufficient_quota"}}`, kernel.ErrorCooldown, kernel.CauseQuotaExhausted},
		{400, `{"error":{"message":"credit insufficient balance: balance=0 required=568","type":"api_error","code":"insufficient_user_quota"}}`, kernel.ErrorCooldown, kernel.CauseQuotaExhausted},
		{400, `{"error":{"message":"tool text mentions quota exceeded","type":"invalid_request_error"}}`, kernel.ErrorTerminal, kernel.CauseRequestInvalid},
		{429, `{"error":{"message":"slow down","code":"free_rate_limited"}}`, kernel.ErrorCooldown, kernel.CauseRateLimited},
		{500, `{"error":{"message":"prompt is too long"}}`, kernel.ErrorCooldown, kernel.CauseCapacity},
	} {
		outcome := HTTPJSONErrorClassifier{}.ClassifyOutcome(tc.status, nil, []byte(tc.body))
		if outcome.Class != tc.class || outcome.Cause != tc.cause {
			t.Errorf("%d %s: class=%s cause=%s, want %s %s", tc.status, tc.body, outcome.Class, outcome.Cause, tc.class, tc.cause)
		}
		if tc.cause == kernel.CauseCapability && (outcome.Scope != kernel.ScopeRequest || outcome.Effect != kernel.EffectRejected || outcome.Retry != kernel.RetryNever) {
			t.Errorf("%d %s: outcome=%+v", tc.status, tc.body, outcome)
		}
	}
}
