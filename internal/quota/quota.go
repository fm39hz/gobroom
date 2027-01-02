package quota

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/fm39hz/gobroom/internal/extensions"
)

type EvidenceAuthority uint8

const localRetryDelay = time.Minute

func LocalRetryAtFor(observedAt time.Time) *time.Time {
	if observedAt.IsZero() {
		observedAt = time.Now()
	}
	deadline := observedAt.Add(localRetryDelay)
	return &deadline
}

type RoutingEffect string

const (
	RoutingEffectEnforce RoutingEffect = "enforce"
	RoutingEffectObserve RoutingEffect = "observe"
)

const (
	AuthorityUnknown EvidenceAuthority = iota
	AuthorityInferred
	AuthorityQuotaAPI
	AuthorityErrorBody
	AuthoritySuccessBody
	AuthorityResponseHeader
	AuthorityExplicit
)

// Snapshot holds normalized provider budget evidence. By default, a zero
// Remaining gates the route until ResetAt; RoutingEffectObserve retains a
// balance/usage observation without treating it as an entitlement limit.
type Snapshot struct {
	OperationRef   extensions.Ref    `json:"operationRef,omitzero"`
	ProviderNodeID string            `json:"providerNodeId"`
	ConnectionID   string            `json:"connectionId"`
	ModelRef       string            `json:"modelRef"`
	WindowName     string            `json:"windowName"`
	Generation     string            `json:"-"`
	Authority      EvidenceAuthority `json:"authority,omitempty"`
	ObservedAt     time.Time         `json:"observedAt,omitempty"`
	Used           float64           `json:"used"`
	Limit          *float64          `json:"limit"`
	Remaining      *float64          `json:"remaining"`
	ResetAt        *time.Time        `json:"resetAt"`
	LocalRetryAt   *time.Time        `json:"localRetryAt,omitempty"`
	Source         string            `json:"source"`
	RoutingEffect  RoutingEffect     `json:"routingEffect,omitempty"`
	// Constraint is host-admitted shared ownership. It is never inferred from
	// provider output; nil retains the ordinary origin-scoped identity.
	Constraint    *ConstraintRef `json:"constraint,omitempty"`
	OriginRouteID string         `json:"originRouteId,omitempty"`
}

// Identity is shared by in-memory state, write coalescing and durable spools.
// OperationRef is zero only for explicitly operation-independent evidence.
type Identity struct {
	Provider, Connection, Model, Window string
	Operation                           extensions.Ref `json:"operation,omitzero"`
	Constraint                          ConstraintRef  `json:"constraint,omitzero"`
}

func (s Snapshot) Identity() Identity {
	identity := Identity{Provider: s.ProviderNodeID, Connection: s.ConnectionID, Model: s.ModelRef, Window: s.WindowName, Operation: s.OperationRef}
	if s.Constraint != nil {
		// Shared ownership, not the reporting connection, defines the merge
		// key. Origin fields remain provenance on the stored observation.
		identity.Provider, identity.Connection, identity.Model = "", "", ""
		identity.Constraint = *s.Constraint
	}
	return identity
}

func (i Identity) MarshalText() ([]byte, error) {
	type wire Identity
	return json.Marshal(wire(i))
}

func (i *Identity) UnmarshalText(text []byte) error {
	type wire Identity
	return json.Unmarshal(text, (*wire)(i))
}

func (s Snapshot) ValidateOperation() error {
	if s.Constraint != nil {
		if err := s.Constraint.Validate(); err != nil {
			return fmt.Errorf("invalid quota constraint: %w", err)
		}
		if s.OriginRouteID == "" {
			return fmt.Errorf("shared quota requires origin route provenance")
		}
		if s.Generation != s.Constraint.Subject.Generation {
			return fmt.Errorf("shared quota generation does not match subject")
		}
	}
	if s.OperationRef == (extensions.Ref{}) {
		return nil
	}
	if s.OperationRef.Kind != "operation" || s.OperationRef.Validate() != nil {
		return fmt.Errorf("quota requires an exact operation ref or an operation-independent scope")
	}
	return nil
}

func (s Snapshot) Exhausted(now time.Time) bool {
	if s.RoutingEffect == RoutingEffectObserve {
		return false
	}
	if s.Remaining == nil || *s.Remaining > 0 {
		return false
	}
	if s.ResetAt != nil {
		return s.ResetAt.After(now)
	}
	return s.LocalRetryAt != nil && s.LocalRetryAt.After(now)
}

func (s Snapshot) Usable(now time.Time) bool { return !s.Exhausted(now) }

func (a EvidenceAuthority) String() string {
	switch a {
	case AuthorityInferred:
		return "inferred"
	case AuthorityQuotaAPI:
		return "quota_api"
	case AuthorityErrorBody:
		return "error_body"
	case AuthoritySuccessBody:
		return "success_body"
	case AuthorityResponseHeader:
		return "response_header"
	case AuthorityExplicit:
		return "explicit"
	default:
		return "unknown"
	}
}

func (a EvidenceAuthority) MarshalJSON() ([]byte, error) { return json.Marshal(a.String()) }

func (a *EvidenceAuthority) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	switch value {
	case "unknown":
		*a = AuthorityUnknown
	case "inferred":
		*a = AuthorityInferred
	case "quota_api":
		*a = AuthorityQuotaAPI
	case "error_body":
		*a = AuthorityErrorBody
	case "success_body":
		*a = AuthoritySuccessBody
	case "response_header":
		*a = AuthorityResponseHeader
	case "explicit":
		*a = AuthorityExplicit
	default:
		return fmt.Errorf("unknown quota evidence authority %q", value)
	}
	return nil
}

func AuthorityFromSource(source string) EvidenceAuthority {
	switch source {
	case "response_header":
		return AuthorityResponseHeader
	case "success_body":
		return AuthoritySuccessBody
	case "error_body":
		return AuthorityErrorBody
	case "inferred":
		return AuthorityInferred
	case "quota_api", "http-json-quota":
		return AuthorityQuotaAPI
	default:
		return AuthorityUnknown
	}
}

// MergeSnapshot resolves competing observations for the same typed window.
// Freshness is primary; authority provides deterministic tie-breaking.
func MergeSnapshot(current, incoming Snapshot) Snapshot {
	if incoming.ObservedAt.After(current.ObservedAt) {
		return mergeKnownWindowFields(current, incoming)
	}
	if incoming.ObservedAt.Before(current.ObservedAt) {
		return current
	}
	if incoming.Authority > current.Authority {
		return mergeKnownWindowFields(current, incoming)
	}
	if incoming.Authority < current.Authority {
		return current
	}
	if incoming.Source >= current.Source {
		return mergeKnownWindowFields(current, incoming)
	}
	return current
}

func mergeKnownWindowFields(current, incoming Snapshot) Snapshot {
	hadRemaining := incoming.Remaining != nil
	hadReset := incoming.ResetAt != nil
	hadLocalRetry := incoming.LocalRetryAt != nil
	if incoming.Limit == nil {
		incoming.Limit = current.Limit
	}
	if !hadRemaining {
		incoming.Remaining = current.Remaining
	}
	if !hadReset {
		if !hadRemaining {
			incoming.ResetAt = current.ResetAt
		} else if current.ResetAt != nil && current.ResetAt.After(incoming.ObservedAt) {
			incoming.ResetAt = current.ResetAt
		}
	}
	if !hadLocalRetry {
		switch {
		case !hadRemaining && !hadReset:
			incoming.LocalRetryAt = current.LocalRetryAt
		case hadRemaining && incoming.Remaining != nil && *incoming.Remaining <= 0 && incoming.ResetAt == nil:
			incoming.LocalRetryAt = LocalRetryAtFor(incoming.ObservedAt)
		}
	}
	return incoming
}

// Gate is intentionally small so provider-specific quota APIs can feed the
// scheduler without coupling the scheduler to a provider implementation.
type Gate interface {
	Snapshot(Identity) (Snapshot, bool)
	Record(snapshot Snapshot)
}
