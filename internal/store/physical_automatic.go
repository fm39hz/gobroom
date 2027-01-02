package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/modelgraph"
)

const qualifiedIdentityPrefix = "modelgraph:identity-rule:qualified-upstream-id@"

// routeNames resolves canonical identities against the whole catalog, because a
// bare ID such as "glm-5.3" names a model only when exactly one vendor does.
type routeNames struct{ vendors map[string]map[string]bool }

func newRouteNames(routes []DiscoveredRoute) routeNames {
	names := routeNames{vendors: make(map[string]map[string]bool)}
	for _, route := range routes {
		name, ok := modelgraph.ParseUpstreamName(modelgraph.UpstreamModelID(route.ExternalID))
		if !ok || name.Vendor == "" || name.Dynamic {
			continue
		}
		if names.vendors[name.Model] == nil {
			names.vendors[name.Model] = make(map[string]bool)
		}
		names.vendors[name.Model][name.Vendor] = true
	}
	return names
}

func (n routeNames) canonical(route DiscoveredRoute) string {
	name, ok := modelgraph.ParseUpstreamName(modelgraph.UpstreamModelID(route.ExternalID))
	if !ok {
		return ""
	}
	if vendors := n.vendors[name.Model]; name.Vendor == "" && len(vendors) == 1 {
		for vendor := range vendors {
			name.Vendor = vendor
		}
	}
	return name.Canonical()
}

func (n routeNames) skip(route DiscoveredRoute) bool {
	if physicalRouteMissing(route) {
		return true
	}
	name, ok := modelgraph.ParseUpstreamName(modelgraph.UpstreamModelID(route.ExternalID))
	return ok && route.Kind == "discovered" && (!name.Interactive() || name.Router())
}

// refreshAutomaticModels brings models that only reconciliation has ever written
// up to the current rule. Unused ones are deleted, so the same pass can derive
// them again; ones a Combo or transform refers to keep their ID and sources and
// are only renamed. Anything an operator edited or exposed is left alone.
func refreshAutomaticModels(tx *sql.Tx, routes []DiscoveredRoute, names routeNames) (int, error) {
	byID := make(map[string]DiscoveredRoute, len(routes))
	for _, route := range routes {
		byID[route.ID] = route
	}
	models, edited, err := automaticModels(tx)
	if err != nil {
		return 0, err
	}
	retired := 0
	var rename []PhysicalModel
	for _, model := range models {
		outdated, useful := false, false
		for _, source := range model.Sources {
			marker := source.Evidence[0].Source
			route, present := byID[source.RouteID]
			useful = useful || present && !names.skip(route)
			outdated = outdated || marker != qualifiedIdentitySource && marker != currentSingletonEvidence
			if marker == currentSingletonEvidence && present {
				// A bare ID gains an identity once its vendor is cataloged, unless
				// an operator edited that group and may have removed this route.
				canonical := names.canonical(route)
				outdated = outdated || canonical != "" && !edited[canonical]
			}
		}
		if !outdated && useful {
			continue
		}
		result, err := tx.Exec(`DELETE FROM physical_models WHERE id=?
			AND NOT EXISTS (SELECT 1 FROM combo_model_members WHERE ref_kind='physical' AND ref_id IN (?,?))
			AND NOT EXISTS (SELECT 1 FROM transform_bindings WHERE scope_id IN (?,?))
			AND NOT EXISTS (SELECT 1 FROM model_pins WHERE physical_id=?)`,
			model.ID, model.ID, model.Name, model.ID, model.Name, model.ID)
		if err != nil {
			return 0, err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return 0, err
		}
		if count == 1 {
			retired++
		} else if outdated {
			rename = append(rename, model)
		}
	}
	for _, model := range rename {
		if err := renameAutomaticModel(tx, model, byID, names); err != nil {
			return 0, fmt.Errorf("rename automatic model %q: %w", model.Name, err)
		}
	}
	return retired, nil
}

// automaticModels returns the private models untouched since reconciliation
// wrote them, and the identities whose group an operator has edited.
func automaticModels(tx *sql.Tx) ([]PhysicalModel, map[string]bool, error) {
	stamps, err := physicalStamps(tx)
	if err != nil {
		return nil, nil, err
	}
	all, err := readPhysicalModels(tx, ``)
	if err != nil {
		return nil, nil, err
	}
	var models []PhysicalModel
	edited := make(map[string]bool)
	for _, model := range all {
		if !model.Discoverable && model.Enabled && untouchedAutomatic(model, stamps[model.ID]) {
			models = append(models, model)
			continue
		}
		for _, source := range model.Sources {
			if canonical := qualifiedIdentityEvidence(source.Evidence); canonical != "" {
				edited[canonical] = true
			}
		}
	}
	return models, edited, nil
}

func physicalStamps(tx *sql.Tx) (map[string]string, error) {
	rows, err := tx.Query(`SELECT id,updated_at FROM physical_models`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	stamps := map[string]string{}
	for rows.Next() {
		var id, stamp string
		if err := rows.Scan(&id, &stamp); err != nil {
			return nil, err
		}
		stamps[id] = stamp
	}
	return stamps, rows.Err()
}

// untouchedAutomatic relies on ordinary upserts replacing the high-resolution
// stamp that reconciliation shares between a model and its newest evidence.
func untouchedAutomatic(model PhysicalModel, stamp string) bool {
	stamped := false
	for _, source := range model.Sources {
		if len(source.Evidence) == 0 {
			return false
		}
		marker := source.Evidence[0]
		if !strings.HasPrefix(marker.Source, qualifiedIdentityPrefix) && !hasSingletonEvidence(source.Evidence[:1]) {
			return false
		}
		stamped = stamped || marker.ObservedAt.Format(time.RFC3339Nano) == stamp
	}
	return stamped
}

func renameAutomaticModel(tx *sql.Tx, model PhysicalModel, routes map[string]DiscoveredRoute, names routeNames) error {
	route, ok := routes[model.Sources[0].RouteID]
	if !ok {
		return nil
	}
	if plain := displayName(route.ExternalID); plain != model.Name {
		name, err := availableModelName(tx, plain, model.Name)
		if err != nil {
			return err
		}
		if name == plain {
			model.Name = name
		}
	}
	canonical := names.canonical(route)
	if canonical == "" {
		model.Identity.CanonicalName = model.Name
		marker := &model.Sources[0].Evidence[0]
		marker.Source, marker.Note = currentSingletonEvidence, string(modelgraph.IdentityReasonSingleton)
		return createProvisionalPhysical(tx, model)
	}
	now := time.Now().UTC()
	model.Identity.CanonicalName = canonical
	for index := range model.Sources {
		model.Sources[index].Fidelity = kernel.FidelityAlias
		model.Sources[index].Evidence = []kernel.Evidence{{Source: qualifiedIdentitySource, ObservedAt: now, Note: canonical}}
	}
	if err := upsertPhysicalModelTx(tx, model); err != nil {
		return err
	}
	return stampAutomaticModel(tx, model.ID, now)
}

// AutomaticModelIDs returns the private models that only reconciliation has
// ever written. Everything else was made, edited or exposed by a person.
func (s *Store) AutomaticModelIDs() (map[string]bool, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	models, _, err := automaticModels(tx)
	if err != nil {
		return nil, err
	}
	result := make(map[string]bool, len(models))
	for _, model := range models {
		result[model.ID] = true
	}
	return result, nil
}
