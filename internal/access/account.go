package access

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"time"
)

// Report is what a provider says about one account.
type Report struct {
	Source    string    `json:"source"`
	FetchedAt time.Time `json:"fetchedAt"`
	// Credit is the remaining prepaid balance in USD.
	Credit *float64 `json:"credit,omitempty"`
	// KeyRemaining is what this key may still spend, when it has a limit.
	KeyRemaining *float64 `json:"keyRemaining,omitempty"`
	// KeyResets names the period after which the key's limit starts over.
	KeyResets string `json:"keyResets,omitempty"`
	// NeverPaid is set when the provider calls the account free.
	NeverPaid bool `json:"neverPaid,omitempty"`
}

// canPay reports whether paid models can be used. The reason is empty when the
// report does not settle it.
func (r Report) canPay() (bool, string) {
	switch {
	case r.keySpent():
		return false, "the key's spending limit is used up"
	case r.Credit != nil && *r.Credit <= 0:
		return false, "the account has no credit"
	case r.Credit != nil:
		return true, fmt.Sprintf("the account has $%.2f left", *r.Credit)
	case r.NeverPaid:
		return false, "the account is on the free tier"
	}
	return false, ""
}

func (r Report) keySpent() bool { return r.KeyRemaining != nil && *r.KeyRemaining <= 0 }

// Reader asks one provider about an account. The paths are resolved against the
// provider's own base URL, so a credential never leaves the host it belongs to.
type Reader interface {
	Matches(baseURL string) bool
	Read(ctx context.Context, get func(ctx context.Context, path string) ([]byte, error)) (Report, error)
}

func Readers() []Reader { return []Reader{OpenRouter{}} }

// OpenRouter is recognised by its host because many people configure it as a
// generic OpenAI-compatible provider.
type OpenRouter struct{}

func (OpenRouter) Matches(baseURL string) bool {
	parsed, err := url.Parse(baseURL)
	return err == nil && parsed.Scheme == "https" && parsed.Host == "openrouter.ai"
}

func (OpenRouter) Read(ctx context.Context, get func(context.Context, string) ([]byte, error)) (Report, error) {
	report := Report{Source: "openrouter", FetchedAt: time.Now().UTC()}
	var key struct {
		Data *struct {
			FreeTier  bool     `json:"is_free_tier"`
			Remaining *float64 `json:"limit_remaining"`
			Resets    string   `json:"limit_reset"`
		} `json:"data"`
	}
	keyErr := decode(ctx, get, "/key", &key)
	if keyErr == nil && key.Data == nil {
		keyErr = errors.New("the answer describes no key")
	}
	if keyErr == nil {
		report.NeverPaid, report.KeyRemaining, report.KeyResets = key.Data.FreeTier, key.Data.Remaining, key.Data.Resets
	}
	var credits struct {
		Data *struct {
			Total      *float64 `json:"total_credits"`
			Used       float64  `json:"total_usage"`
			GrantTotal float64  `json:"grant_credits"`
			GrantUsed  float64  `json:"grant_usage"`
		} `json:"data"`
	}
	// Some keys may not read the balance; the key's own facts still help.
	creditsErr := decode(ctx, get, "/credits", &credits)
	if creditsErr == nil && credits.Data != nil && credits.Data.Total != nil {
		left := max(*credits.Data.Total-credits.Data.Used, credits.Data.GrantTotal-credits.Data.GrantUsed)
		report.Credit = &left
	}
	if keyErr != nil && report.Credit == nil {
		return Report{}, keyErr
	}
	return report, nil
}

func decode(ctx context.Context, get func(context.Context, string) ([]byte, error), path string, target any) error {
	body, err := get(ctx, path)
	if err != nil {
		return err
	}
	if json.Unmarshal(body, target) != nil {
		return errors.New("unreadable account report")
	}
	return nil
}
