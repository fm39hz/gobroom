package access

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func usd(value float64) *float64 { return &value }

func TestPublishedPrice(t *testing.T) {
	for _, test := range []struct {
		name, pricing, billing string
		want                   *Price
	}{
		{"per token as text", `{"prompt":"0.0000014","completion":"0.0000044"}`, "", &Price{Input: 1.4, Output: 4.4}},
		{"zero", `{"prompt":"0","completion":"0"}`, "", &Price{}},
		{"zero tokens but paid per request", `{"prompt":"0","completion":"0","request":"0.01"}`, "", &Price{Extra: true}},
		{"price depends on the routed model", `{"prompt":"-1","completion":"-1"}`, "", nil},
		{"per million", `{"input":0.5,"output":2,"currency":"USD","unit":"per_1m_tokens"}`, "free", &Price{Input: 0.5, Output: 2}},
		{"zero because a plan includes it", `{"input":0,"output":0,"unit":"per_1m_tokens"}`, "plan", nil},
		{"another currency", `{"input":5,"output":9,"currency":"CNY","unit":"per_1m_tokens"}`, "", nil},
		{"unknown unit", `{"input":5,"output":9}`, "", nil},
		{"half a price", `{"prompt":"0"}`, "", nil},
		{"nothing", ``, "", nil},
	} {
		got := PublishedPrice(test.pricing, test.billing)
		if (got == nil) != (test.want == nil) || got != nil && *got != *test.want {
			t.Errorf("%s: %+v, want %+v", test.name, got, test.want)
		}
	}
}

func TestClassify(t *testing.T) {
	zero, paid := &Price{}, &Price{Input: 1, Output: 4}
	broke, rich := &Report{Credit: usd(0)}, &Report{Credit: usd(5)}
	for _, test := range []struct {
		name    string
		price   *Price
		account Account
		want    Class
		waiting bool
	}{
		{"no sign-in", nil, Account{CredentialType: "none"}, Free, false},
		{"subscription", nil, Account{DefinitionID: "codex"}, Plan, false},
		{"zero price", zero, Account{Report: broke}, Free, false},
		{"paid, balance unknown", paid, Account{}, Metered, false},
		{"paid, no credit", paid, Account{Report: broke}, Locked, false},
		{"paid, credit", paid, Account{Report: rich}, Metered, false},
		{"paid, free tier", paid, Account{Report: &Report{NeverPaid: true}}, Locked, false},
		{"key limit that resets", paid, Account{Report: &Report{Credit: usd(5), KeyRemaining: usd(0), KeyResets: "daily"}}, Metered, true},
		{"key limit for good", paid, Account{Report: &Report{Credit: usd(5), KeyRemaining: usd(0)}}, Locked, false},
		{"no price", nil, Account{Report: rich}, Unknown, false},
		{"declared free", paid, Account{Billing: BillingFree}, Free, false},
		{"declared plan", paid, Account{Billing: BillingPlan, Report: broke}, Plan, false},
		{"declared free models: paid", paid, Account{Billing: BillingFreeModels, Report: rich}, Locked, false},
		{"declared free models: zero", zero, Account{Billing: BillingFreeModels}, Free, false},
		{"declared free models: no price", nil, Account{Billing: BillingFreeModels}, Unknown, false},
		{"declared metered: no price", nil, Account{Billing: BillingMetered}, Metered, false},
		{"declared metered: zero price", zero, Account{Billing: BillingMetered}, Free, false},
	} {
		offer := Classify(test.price, test.account)
		if offer.Class != test.want || offer.Waiting != test.waiting || offer.Reason == "" {
			t.Errorf("%s: %+v, want %s waiting=%v", test.name, offer, test.want, test.waiting)
		}
	}
}

func TestSummaryKeepsItsClassWhileQuotaResets(t *testing.T) {
	soon, later := time.Now().Add(time.Hour), time.Now().Add(5*time.Hour)
	locked := Offer{Class: Locked, Price: &Price{Input: 1}}
	plan := Offer{Class: Plan, Waiting: true, Until: &later}
	paid := Offer{Class: Metered, Price: &Price{Input: 2}}
	if got := Summarize(nil); got.Usable() || got.Class != "" {
		t.Errorf("no offer: %+v", got)
	}
	if got := Summarize([]Offer{locked}); got.Usable() || got.Waiting {
		t.Errorf("locked only: %+v", got)
	}
	if got := Summarize([]Offer{locked, paid, plan}); got.Class != Plan || got.Waiting || got.Until != nil {
		t.Errorf("another account still answers: %+v", got)
	}
	paid.Waiting, paid.Until = true, &soon
	if got := Summarize([]Offer{locked, paid, plan}); got.Class != Plan || !got.Waiting || got.Until == nil || !got.Until.Equal(soon) {
		t.Errorf("everything waits: %+v", got)
	}
}

func TestOpenRouterAccount(t *testing.T) {
	if (OpenRouter{}).Matches("https://openrouter.ai.evil.test/api/v1") || (OpenRouter{}).Matches("http://openrouter.ai/api/v1") || !(OpenRouter{}).Matches("https://openrouter.ai/api/v1") {
		t.Error("the host is not matched exactly")
	}
	read := func(answers map[string]string) (Report, error) {
		return OpenRouter{}.Read(context.Background(), func(_ context.Context, path string) ([]byte, error) {
			if answer, ok := answers[path]; ok {
				return []byte(answer), nil
			}
			return nil, errors.New("account endpoint returned HTTP 403")
		})
	}
	const key = `{"data":{"is_free_tier":true,"limit_remaining":null,"limit_reset":null}}`
	full, err := read(map[string]string{"/key": key, "/credits": `{"data":{"total_credits":10,"total_usage":7.5}}`})
	if err != nil || full.Credit == nil || *full.Credit != 2.5 || !full.NeverPaid || full.KeyRemaining != nil {
		t.Errorf("full report: %+v, %v", full, err)
	}
	if granted, err := read(map[string]string{"/key": key, "/credits": `{"data":{"total_credits":0,"total_usage":0,"grant_credits":3,"grant_usage":1}}`}); err != nil || *granted.Credit != 2 {
		t.Errorf("grants: %+v, %v", granted, err)
	}
	if partial, err := read(map[string]string{"/key": key}); err != nil || partial.Credit != nil || !partial.NeverPaid {
		t.Errorf("without the balance: %+v, %v", partial, err)
	}
	if _, err := read(nil); err == nil || !strings.Contains(err.Error(), "403") {
		t.Errorf("no answer: %v", err)
	}
	if _, err := read(map[string]string{"/key": `{}`}); err == nil {
		t.Error("an empty answer was taken for a report")
	}
}
