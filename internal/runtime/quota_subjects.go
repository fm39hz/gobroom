package runtime

import (
	"errors"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/quota"
)

const maxQuotaSubjectBindings = 65536

// QuotaSubjectBinding is trusted host configuration. Providers cannot add
// members via an outcome or a quota report. Build and replace an entire index
// at the serving-snapshot boundary; readers require no locks or network I/O.
type QuotaSubjectBinding struct {
	RouteID    string
	Constraint quota.ConstraintRef
}

type quotaBoundRoute struct {
	node, connection, model, generation string
}

type quotaSubjectEntry struct {
	route       quotaBoundRoute
	constraints map[quotaBindingKey]quota.ConstraintRef
}

type quotaBindingKey struct {
	group     string
	operation extensions.Ref
}

type QuotaSubjectIndex struct{ routes map[string]quotaSubjectEntry }

func quotaRouteIdentity(route kernel.Route) quotaBoundRoute {
	return quotaBoundRoute{route.NodeID, route.CredentialID, route.ExternalModel, route.HealthGeneration.For(kernel.ScopeRoute)}
}

func NewQuotaSubjectIndex(routes []kernel.Route, bindings []QuotaSubjectBinding) (*QuotaSubjectIndex, error) {
	if len(routes) > maxQuotaSubjectBindings || len(bindings) > maxQuotaSubjectBindings {
		return nil, errors.New("quota subject bindings exceed entry limit")
	}
	index := &QuotaSubjectIndex{routes: make(map[string]quotaSubjectEntry, len(routes))}
	for _, route := range routes {
		if route.ID == "" || len(route.ID) > 128 {
			return nil, errors.New("quota binding requires a bounded route ID")
		}
		if _, exists := index.routes[route.ID]; exists {
			return nil, errors.New("quota binding routes must be unique")
		}
		index.routes[route.ID] = quotaSubjectEntry{route: quotaRouteIdentity(route), constraints: map[quotaBindingKey]quota.ConstraintRef{}}
	}
	for _, binding := range bindings {
		entry, exists := index.routes[binding.RouteID]
		if !exists {
			return nil, errors.New("quota binding references an unknown route")
		}
		if err := binding.Constraint.Validate(); err != nil {
			return nil, err
		}
		key := quotaBindingKey{binding.Constraint.Group, binding.Constraint.Operation}
		if _, exists := entry.constraints[key]; exists {
			return nil, errors.New("duplicate quota subject binding")
		}
		entry.constraints[key] = binding.Constraint
	}
	return index, nil
}

func (i *QuotaSubjectIndex) admits(route kernel.Route, constraint quota.ConstraintRef) bool {
	if i == nil {
		return false
	}
	entry, exists := i.routes[route.ID]
	if !exists || entry.route != quotaRouteIdentity(route) {
		return false
	}
	if constraint.Operation.ID != "" && constraint.Operation != route.SessionOperationRef {
		return false
	}
	bound, exists := entry.constraints[quotaBindingKey{constraint.Group, constraint.Operation}]
	return exists && bound == constraint
}

// Shares requires both the observation origin and candidate to be explicitly
// admitted. A valid-looking foreign subject is not proof of membership.
func (i *QuotaSubjectIndex) Shares(origin, candidate kernel.Route, constraint quota.ConstraintRef) bool {
	return i.admits(origin, constraint) && i.admits(candidate, constraint)
}
