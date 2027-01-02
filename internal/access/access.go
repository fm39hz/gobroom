// Package access says what a request through one route costs its account and
// whether the account can make it. Ability belongs to a model; cost belongs to
// a route. The result decides how lists are sorted and what they hide. Routing
// never reads it.
package access

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"time"
)

// Class is what one more request costs.
type Class string

const (
	Free    Class = "free"
	Plan    Class = "plan"    // covered by a subscription
	Metered Class = "metered" // paid per token
	Unknown Class = "unknown" // the provider publishes no price
	Locked  Class = "locked"  // paid, and the account cannot pay
)

// Billing is how an account pays, as declared by its owner.
type Billing string

const (
	BillingAuto       Billing = ""
	BillingFree       Billing = "free"        // everything on the account is free
	BillingFreeModels Billing = "free_models" // the owner uses only models priced at zero
	BillingPlan       Billing = "plan"
	BillingMetered    Billing = "metered"
)

// ParseBilling reads a declaration. "auto" withdraws one.
func ParseBilling(value string) (Billing, error) {
	if value == "" || value == "auto" {
		return BillingAuto, nil
	}
	billing := Billing(value)
	if slices.Contains([]Billing{BillingFree, BillingFreeModels, BillingPlan, BillingMetered}, billing) {
		return billing, nil
	}
	return "", fmt.Errorf("billing must be auto, free, free_models, plan or metered")
}

// Account is what is known about the connection behind a route.
type Account struct {
	Billing        Billing
	CredentialType string
	DefinitionID   string
	Report         *Report // nil when the provider was never asked
}

// subscriptions are definitions that only ever sign in to a paid plan.
var subscriptions = []string{"codex", "opencode-go"}

func (a Account) billing() Billing {
	switch {
	case a.Billing != BillingAuto:
		return a.Billing
	case a.CredentialType == "none":
		return BillingFree // nobody can be charged
	case slices.Contains(subscriptions, a.DefinitionID):
		return BillingPlan
	}
	return BillingAuto
}

// Offer is one route as its account can use it.
type Offer struct {
	RouteID      string     `json:"routeId"`
	ConnectionID string     `json:"connectionId"`
	Class        Class      `json:"class"`
	Price        *Price     `json:"price,omitempty"`
	Reason       string     `json:"reason"`
	Waiting      bool       `json:"waiting,omitempty"` // out of quota for now
	Until        *time.Time `json:"until,omitempty"`
}

// Classify decides what a route costs. Stronger evidence comes first: what the
// owner declared, what the provider says about the account, then its prices.
func Classify(price *Price, account Account) Offer {
	offer := Offer{Price: price}
	offer.Class, offer.Reason = classify(price, account)
	if offer.Class == Metered && account.Report != nil {
		able, why := account.Report.canPay()
		switch {
		case why == "":
		case able:
			offer.Reason = why
		case account.Report.keySpent() && account.Report.KeyResets != "":
			offer.Waiting, offer.Reason = true, why+", it resets "+account.Report.KeyResets
		default:
			offer.Class, offer.Reason = Locked, why
		}
	}
	return offer
}

func classify(price *Price, account Account) (Class, string) {
	zero, declared := price != nil && price.Zero(), account.Billing != BillingAuto
	switch account.billing() {
	case BillingFree:
		if declared {
			return Free, "you declared this account free"
		}
		return Free, "the provider needs no account"
	case BillingPlan:
		if declared {
			return Plan, "you declared this account a subscription"
		}
		return Plan, "subscription account"
	case BillingFreeModels:
		if price != nil && !zero {
			return Locked, "you use only free models on this account"
		}
	case BillingMetered:
		if !zero {
			return Metered, "you declared this account paid per token"
		}
	}
	if zero {
		return Free, "priced at zero"
	}
	if price == nil {
		return Unknown, "the provider publishes no price"
	}
	return Metered, "the account's balance is not known"
}

// Summary is the cheapest way a model can be used.
type Summary struct {
	// Class is empty when no account offers the model.
	Class   Class      `json:"class,omitempty"`
	Price   *Price     `json:"price,omitempty"`
	Waiting bool       `json:"waiting,omitempty"`
	Until   *time.Time `json:"until,omitempty"`
	Offers  []Offer    `json:"offers,omitempty"`
}

// Usable reports whether some account can serve the model, now or after its
// quota resets.
func (s Summary) Usable() bool { return s.Class != "" && s.Class != Locked }

// Summarize picks the cheapest usable offer. Waiting does not change the class,
// so a model keeps its place in a list while its quota resets.
func Summarize(offers []Offer) Summary {
	offers = slices.Clone(offers)
	slices.SortStableFunc(offers, func(a, b Offer) int { return Compare(a.Class, a.Price, b.Class, b.Price) })
	summary := Summary{Offers: offers}
	if len(offers) == 0 {
		return summary
	}
	summary.Class, summary.Price = offers[0].Class, offers[0].Price
	if !summary.Usable() {
		return summary
	}
	summary.Waiting = true
	for _, offer := range offers {
		if offer.Class == Locked {
			continue
		}
		if !offer.Waiting {
			summary.Waiting, summary.Until = false, nil
			break
		}
		if offer.Until != nil && (summary.Until == nil || offer.Until.Before(*summary.Until)) {
			summary.Until = offer.Until
		}
	}
	return summary
}

// Rank orders classes from cheapest to unusable. One more request costs
// nothing on a free account and on a plan alike.
func (c Class) Rank() int {
	switch c {
	case Free, Plan:
		return 0
	case Metered:
		return 1
	case Unknown:
		return 2
	}
	return 3
}

// Compare orders by cost: class first, then price.
func Compare(a Class, aPrice *Price, b Class, bPrice *Price) int {
	if result := cmp.Compare(a.Rank(), b.Rank()); result != 0 || a.Rank() == 0 {
		return result
	}
	return cmp.Compare(aPrice.Typical(), bPrice.Typical())
}

// Price is in USD per million tokens.
type Price struct {
	Input  float64 `json:"input"`
	Output float64 `json:"output"`
	// Extra marks a charge besides tokens, such as per request or per image.
	Extra bool `json:"extra,omitempty"`
}

func (p Price) Zero() bool { return p.Input == 0 && p.Output == 0 && !p.Extra }

// Typical weighs three input tokens for each output token, as public price
// comparisons do. A missing price sorts after every known one.
func (p *Price) Typical() float64 {
	if p == nil {
		return math.Inf(1)
	}
	return (3*p.Input + p.Output) / 4
}
