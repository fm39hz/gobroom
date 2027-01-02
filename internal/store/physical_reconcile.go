package store

import (
	"database/sql"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/modelgraph"
)

type PhysicalReconcileResult struct {
	Created    int `json:"created"`
	Assigned   int `json:"assigned"`
	Retired    int `json:"retired"`
	Unresolved int `json:"unresolved"`
	Missing    int `json:"missing"`
	// Skipped counts unbound routes that stay in the catalog without a Physical
	// model: delisted ones, batch and TEE tiers, router targets, and further
	// offers of a model name that another Physical already has.
	Skipped            int      `json:"skipped"`
	Total              int      `json:"total"`
	UnresolvedRouteIDs []string `json:"unresolvedRouteIds,omitempty"`
	MissingRouteIDs    []string `json:"missingRouteIds,omitempty"`
}

// ReconcilePhysicalModels reconciles catalog route IDs in a single snapshot.
// A route can have multiple account observations and multiple manual owners.
func (s *Store) ReconcilePhysicalModels() (PhysicalReconcileResult, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return PhysicalReconcileResult{}, err
	}
	defer tx.Rollback()

	result, err := reconcilePhysicalModelsTx(tx)
	if err != nil {
		return PhysicalReconcileResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return PhysicalReconcileResult{}, err
	}
	return result, nil
}

func reconcilePhysicalModelsTx(tx *sql.Tx) (PhysicalReconcileResult, error) {
	var result PhysicalReconcileResult
	routes, err := discoveredRoutes(tx)
	if err != nil {
		return result, err
	}
	result.Total = len(routes)
	names := newRouteNames(routes)
	// The order of discovery is the order of sources. A server somebody runs
	// behind an aggregator comes after the providers that offer the model.
	behindServer := func(route DiscoveredRoute) bool { return names.name(route).Host != "" }
	direct := slices.DeleteFunc(slices.Clone(routes), behindServer)
	routes = append(direct, slices.DeleteFunc(routes, func(route DiscoveredRoute) bool { return !behindServer(route) })...)
	if result.Retired, err = refreshAutomaticModels(tx, routes, names); err != nil {
		return result, err
	}
	bound := make(map[string]bool)
	provisional := make(map[string][]string)
	confirmed := make(map[string]bool)
	groups := make(map[string][]string)
	rows, err := tx.Query(`SELECT route_id,physical_name,fidelity,evidence_json FROM physical_model_sources`)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, raw string
		var fidelity kernel.SourceFidelity
		if err := rows.Scan(&id, &name, &fidelity, &raw); err != nil {
			return result, err
		}
		var evidence []kernel.Evidence
		if err := decodeJSON(raw, &evidence); err != nil {
			return result, fmt.Errorf("route %q evidence: %w", id, err)
		}
		if canonical := qualifiedIdentityEvidence(evidence); canonical != "" && !slices.Contains(groups[canonical], name) {
			groups[canonical] = append(groups[canonical], name)
		}
		if hasSingletonEvidence(evidence) {
			provisional[id] = append(provisional[id], name)
		} else if fidelity == kernel.FidelityExact || (fidelity == kernel.FidelityAlias && len(evidence) > 0) {
			confirmed[id] = true
		}
		bound[id] = true
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	if err := rows.Close(); err != nil {
		return result, err
	}
	present := make(map[string]bool, len(routes))
	for _, route := range routes {
		present[route.ID] = true
		if physicalRouteMissing(route) {
			result.MissingRouteIDs = append(result.MissingRouteIDs, route.ID)
		}
	}
	for id := range bound {
		if !present[id] {
			result.MissingRouteIDs = append(result.MissingRouteIDs, id)
		}
	}
	sort.Strings(result.MissingRouteIDs)
	result.Missing = len(result.MissingRouteIDs)

	// Groups are named before singletons, so the shared model gets the plain name.
	grouped := make(map[string]bool)
	for _, route := range routes {
		if bound[route.ID] || strings.TrimSpace(route.ProviderNodeID) == "" {
			continue
		}
		canonical := names.canonical(route)
		skip := names.skip(route)
		if !skip && canonical != "" && len(groups[canonical]) == 0 {
			if skip, err = physicalNameTaken(tx, names.display(route)); err != nil {
				return result, err
			}
		}
		if skip {
			grouped[route.ID] = true
			result.Skipped++
			continue
		}
		assigned, created, err := assignQualifiedRoute(tx, route, names.display(route), canonical, groups)
		if err != nil {
			return result, fmt.Errorf("reconcile route %q: %w", route.ID, err)
		}
		if assigned {
			grouped[route.ID] = true
			result.Assigned++
			if created {
				result.Created++
			}
		}
	}
	for _, route := range routes {
		if grouped[route.ID] {
			continue
		}
		if !bound[route.ID] && strings.TrimSpace(route.ExternalID) != "" && strings.TrimSpace(route.ProviderNodeID) != "" {
			taken, err := physicalNameTaken(tx, names.display(route))
			if err != nil {
				return result, err
			}
			if taken {
				result.Skipped++
				continue
			}
		}
		unresolved := !bound[route.ID]
		for _, name := range provisional[route.ID] {
			if confirmed[route.ID] {
				retired, err := retireProvisionalPhysical(tx, name)
				if err != nil {
					return result, err
				}
				if retired {
					result.Retired++
					continue
				}
			}
			unresolved = true
		}
		if unresolved {
			result.UnresolvedRouteIDs = append(result.UnresolvedRouteIDs, route.ID)
		}
		if bound[route.ID] || strings.TrimSpace(route.ExternalID) == "" || strings.TrimSpace(route.ProviderNodeID) == "" {
			continue
		}
		name, err := availablePhysicalName(tx, route, names.display(route))
		if err != nil {
			return result, err
		}
		source, err := singletonPhysicalSource(route)
		if err != nil {
			return result, err
		}
		model := PhysicalModel{
			ID:       string(modelgraph.NewPhysicalID()),
			Name:     name,
			Identity: kernel.PhysicalIdentity{CanonicalName: name},
			Sources:  []RouteReference{source},
			Policy:   StrategySpec{Ref: kernel.StrategyRef("priority-fallback", 1)},
			Enabled:  true,
		}
		if err := createProvisionalPhysical(tx, model); err != nil {
			return result, fmt.Errorf("reconcile route %q: %w", route.ID, err)
		}
		result.Created++
		result.Assigned++
	}
	sort.Strings(result.UnresolvedRouteIDs)
	result.Unresolved = len(result.UnresolvedRouteIDs)
	return result, nil
}

// qualifiedIdentitySource marks sources grouped by the versioned identity rule.
var qualifiedIdentitySource = "modelgraph:identity-rule:" + modelgraph.QualifiedIDRule.ID + "@" + modelgraph.QualifiedIDRule.Version

func qualifiedIdentityEvidence(evidence []kernel.Evidence) string {
	for _, item := range evidence {
		if strings.HasPrefix(item.Source, qualifiedIdentityPrefix) {
			return item.Note
		}
	}
	return ""
}

// assignQualifiedRoute joins an unbound route to the automatic Physical model
// for its canonical identity, creating that model when none exists. It declines,
// leaving the route to the singleton path, when the ID resolves to no identity, when a split left several candidates, or when an operator
// edited the model after the route was cataloged and so may have removed it.
func assignQualifiedRoute(tx *sql.Tx, route DiscoveredRoute, display, canonical string, groups map[string][]string) (assigned, created bool, err error) {
	if canonical == "" || len(groups[canonical]) > 1 {
		return false, false, nil
	}
	now := time.Now().UTC()
	source := RouteReference{RouteID: route.ID, Fidelity: kernel.FidelityAlias, Evidence: []kernel.Evidence{{
		Source: qualifiedIdentitySource, ObservedAt: now, Note: canonical,
	}}}
	if len(groups[canonical]) == 0 {
		name, err := availableModelName(tx, display, canonical)
		if err != nil {
			return false, false, err
		}
		model := PhysicalModel{
			ID: string(modelgraph.NewPhysicalID()), Name: name,
			Identity: kernel.PhysicalIdentity{CanonicalName: canonical},
			Sources:  []RouteReference{source},
			Policy:   StrategySpec{Ref: kernel.StrategyRef("priority-fallback", 1)},
			Enabled:  true,
		}
		if err := upsertPhysicalModelTx(tx, model); err != nil {
			return false, false, err
		}
		groups[canonical] = []string{name}
		return true, true, stampAutomaticModel(tx, model.ID, now)
	}
	model, err := readPhysicalModel(tx, groups[canonical][0])
	if err != nil {
		return false, false, err
	}
	var updatedAt string
	var routeIsNewer bool
	if err := tx.QueryRow(`SELECT p.updated_at, datetime(m.created_at) > datetime(p.updated_at)
		FROM physical_models p, model_catalog m WHERE p.id=? AND m.id=?`, model.ID, route.ID).Scan(&updatedAt, &routeIsNewer); err != nil {
		return false, false, err
	}
	// Ordinary upserts replace the high-resolution stamp written below.
	untouched := false
	for _, item := range model.Sources {
		for _, evidence := range item.Evidence {
			untouched = untouched || evidence.Source == qualifiedIdentitySource && evidence.ObservedAt.Format(time.RFC3339Nano) == updatedAt
		}
	}
	if !untouched && !routeIsNewer {
		return false, false, nil
	}
	model.Sources = append(model.Sources, source)
	if err := upsertPhysicalModelTx(tx, model); err != nil {
		return false, false, err
	}
	if untouched {
		return true, false, stampAutomaticModel(tx, model.ID, now)
	}
	return true, false, nil
}

func stampAutomaticModel(tx *sql.Tx, id string, at time.Time) error {
	_, err := tx.Exec(`UPDATE physical_models SET updated_at=? WHERE id=?`, at.Format(time.RFC3339Nano), id)
	return err
}

func physicalRouteMissing(route DiscoveredRoute) bool {
	if route.Kind != "discovered" || len(route.ConnectionAvailability) == 0 {
		return false
	}
	for _, account := range route.ConnectionAvailability {
		if account.Status != EntitlementNotListed {
			return false
		}
	}
	return true
}

func availablePhysicalName(tx *sql.Tx, route DiscoveredRoute, display string) (string, error) {
	prefix := strings.TrimSpace(route.ProviderPrefix)
	if prefix == "" {
		prefix = route.ProviderNodeID
	}
	return availableModelName(tx, display, prefix+"/"+display)
}

// physicalNameTaken guards the rule that one model name has one Physical model.
// Whether a further offer belongs to it is the operator's call: the route is
// suggested as a source there instead of becoming a vendor-prefixed twin.
func physicalNameTaken(tx *sql.Tx, name string) (taken bool, err error) {
	err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM physical_models WHERE name=?)`, name).Scan(&taken)
	return taken, err
}

// availableModelName prefers the plain name and falls back to the qualified one,
// numbered if necessary, when a Combo or an ID already uses it.
func availableModelName(tx *sql.Tx, plain, qualified string) (string, error) {
	name, base := plain, qualified
	for suffix := 1; ; suffix++ {
		var taken bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM physical_models WHERE name=? OR id=?
			UNION ALL SELECT 1 FROM combo_models WHERE name=? OR id=?)`, name, name, name, name).Scan(&taken)
		if err != nil || !taken {
			return name, err
		}
		if name = base; suffix > 1 {
			name = fmt.Sprintf("%s-%d", base, suffix)
		}
	}
}

// The unversioned marker predates versioned naming.
const singletonIdentityEvidence = "modelgraph:unresolved-singleton"

var currentSingletonEvidence = singletonIdentityEvidence + "@" + modelgraph.QualifiedIDRule.Version

func hasSingletonEvidence(evidence []kernel.Evidence) bool {
	for _, item := range evidence {
		if item.Source == singletonIdentityEvidence || strings.HasPrefix(item.Source, singletonIdentityEvidence+"@") {
			return true
		}
	}
	return false
}

// Record the original configuration, including the stable ID and account
// evidence. Ordinary upserts also replace the high-resolution creation stamp,
// so even a later edit that restores the original values protects the model.
func createProvisionalPhysical(tx *sql.Tx, model PhysicalModel) error {
	marker := &model.Sources[0].Evidence[0]
	marker.ObservedAt = time.Now().UTC()
	revision, err := physicalConfigRevision(model)
	if err != nil {
		return err
	}
	marker.Note += ":" + revision
	if err := upsertPhysicalModelTx(tx, model); err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE physical_models SET updated_at=? WHERE id=?`, marker.ObservedAt.Format(time.RFC3339Nano), model.ID)
	return err
}

func retireProvisionalPhysical(tx *sql.Tx, name string) (bool, error) {
	model, err := readPhysicalModel(tx, name)
	if err != nil {
		return false, err
	}
	if model.Name != name || model.Discoverable || !model.Enabled || len(model.Sources) != 1 {
		return false, nil
	}
	source := model.Sources[0]
	if source.Fidelity != kernel.FidelityExact || len(source.Evidence) == 0 {
		return false, nil
	}
	marker := &source.Evidence[0]
	reason := string(modelgraph.IdentityReasonSingleton)
	original, ok := strings.CutPrefix(marker.Note, reason+":")
	if !hasSingletonEvidence(source.Evidence[:1]) || !ok || marker.ObservedAt.IsZero() {
		return false, nil
	}
	marker.Note = reason
	revision, err := physicalConfigRevision(model)
	if err != nil || revision != original {
		return false, err
	}
	result, err := tx.Exec(`DELETE FROM physical_models WHERE id=? AND name=? AND updated_at=?
		AND NOT EXISTS (SELECT 1 FROM combo_model_members WHERE ref_kind='physical' AND ref_id IN (?,?))
		AND NOT EXISTS (SELECT 1 FROM transform_bindings WHERE scope_id IN (?,?))
			AND NOT EXISTS (SELECT 1 FROM model_pins WHERE physical_id=?)`,
		model.ID, model.Name, marker.ObservedAt.Format(time.RFC3339Nano),
		model.ID, model.Name, model.ID, model.Name, model.ID)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

// Exact fidelity applies only to the route itself. Account availability does
// not establish equivalence to another route or a provider-declared identity.
func singletonPhysicalSource(route DiscoveredRoute) (RouteReference, error) {
	source := RouteReference{
		RouteID: route.ID, Fidelity: kernel.FidelityExact,
		Evidence: []kernel.Evidence{{Source: currentSingletonEvidence, Note: string(modelgraph.IdentityReasonSingleton)}},
	}
	key := modelgraph.ProviderModelKey{
		ProviderID: modelgraph.ProviderID(route.ProviderNodeID),
		UpstreamID: modelgraph.UpstreamModelID(route.ExternalID),
	}
	for _, account := range route.ConnectionAvailability {
		if !account.Enabled || (account.Status != EntitlementAvailable && account.Status != "assigned") {
			continue
		}
		resolution, err := (modelgraph.DefaultIdentityResolver{}).Resolve(modelgraph.IdentityInput{
			Source: modelgraph.SourceKey{Model: key, ConnectionID: modelgraph.ConnectionID(account.ConnectionID)},
		})
		if err != nil {
			return RouteReference{}, err
		}
		observed, err := time.Parse(time.RFC3339, account.ObservedAt)
		if err != nil {
			observed, _ = time.Parse(time.DateTime, account.ObservedAt)
		}
		source.Evidence = append(source.Evidence, kernel.Evidence{
			Source: account.ConnectionID, ObservedAt: observed,
			Note: fmt.Sprintf("%s (%s): %s", account.Status, account.Source, resolution.Reason),
		})
	}
	return source, nil
}
