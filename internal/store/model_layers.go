package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/modelgraph"
	"github.com/fm39hz/gobroom/internal/normalize"
)

// ModelReference is a typed edge in the model graph. Route references are
// represented separately by RouteReference and always point at model_catalog.
type ModelReference struct {
	Kind   ModelReferenceKind `json:"kind"`
	ID     string             `json:"id"`
	Weight int                `json:"weight,omitempty"`
}

type ModelReferenceKind string

const (
	PhysicalReference ModelReferenceKind = "physical"
	ComboReference    ModelReferenceKind = "combo"
)

type RouteReference struct {
	RouteID  string                `json:"routeId"`
	Fidelity kernel.SourceFidelity `json:"fidelity,omitempty"`
	Evidence []kernel.Evidence     `json:"evidence,omitempty"`
}

// StrategySpec binds a registered strategy primitive to its typed JSON
// configuration. The store persists the whole value as JSON so primitive
// implementations can evolve without adding schema columns.
type StrategySpec struct {
	Ref    extensions.Ref `json:"ref"`
	Config map[string]any `json:"config,omitempty"`
}

type DiscoveredRoute struct {
	ID             string `json:"id"`
	ProviderNodeID string `json:"providerNodeId,omitempty"`
	ProviderPrefix string `json:"providerPrefix,omitempty"`
	Kind           string `json:"kind"`
	ExternalID     string `json:"externalId"`
	DisplayName    string `json:"displayName"`
	// ModelName is the model this route offers, without server, vendor or tier.
	// Routes with the same one are offers of the same model.
	ModelName string `json:"modelName,omitempty"`
	// Server is the address an aggregator puts before the model in ExternalID,
	// and ServerName who the aggregator says runs it.
	Server                 string                    `json:"server,omitempty"`
	ServerName             string                    `json:"serverName,omitempty"`
	Profile                kernel.CapabilityProfile  `json:"profile,omitempty"`
	Limits                 kernel.TokenLimits        `json:"limits,omitempty"`
	ConnectionAvailability []ConnectionModelEvidence `json:"connectionAvailability,omitempty"`
	Enabled                bool                      `json:"enabled"`
	LastSeenAt             string                    `json:"lastSeenAt,omitempty"`

	declaredName, declaredOwner string
}

type ConnectionModelEvidence struct {
	ConnectionID   string `json:"connectionId"`
	ConnectionName string `json:"connectionName"`
	Status         string `json:"status"`
	Source         string `json:"source,omitempty"`
	ObservedAt     string `json:"observedAt,omitempty"`
	Enabled        bool   `json:"enabled"`
}

type PhysicalModel struct {
	ID                     string                   `json:"id"`
	Name                   string                   `json:"name"`
	Identity               kernel.PhysicalIdentity  `json:"identity"`
	Sources                []RouteReference         `json:"sources"`
	Policy                 StrategySpec             `json:"policy"`
	Profile                kernel.CapabilityProfile `json:"profile,omitempty"`
	Limits                 kernel.TokenLimits       `json:"limits,omitempty"`
	Projection             kernel.ProfileProjection `json:"projection,omitempty"`
	Reasoning              normalize.ThinkingIntent `json:"reasoning,omitempty"`
	LossPolicy             kernel.LossPolicy        `json:"lossPolicy,omitempty"`
	AllowCompatibleSources bool                     `json:"allowCompatibleSources,omitempty"`
	AllowDynamicSources    bool                     `json:"allowDynamicSources,omitempty"`
	Discoverable           bool                     `json:"discoverable"`
	Enabled                bool                     `json:"enabled"`
}

type ComboModel struct {
	ID           string                   `json:"id"`
	Name         string                   `json:"name"`
	Members      []ModelReference         `json:"members"`
	Strategy     StrategySpec             `json:"strategy"`
	Discoverable bool                     `json:"discoverable"`
	Enabled      bool                     `json:"enabled"`
	Reasoning    normalize.ThinkingIntent `json:"reasoning,omitempty"`
	LossPolicy   kernel.LossPolicy        `json:"lossPolicy,omitempty"`
}

var ErrModelReferenced = errors.New("model is referenced by another model")

// DiscoveredRoutes returns the provider-backed route inventory already held
// in model_catalog. Custom provider routes are included alongside discovered
// routes; no duplicate catalog table or one-time data copy is needed.
func (s *Store) DiscoveredRoutes(providerNodeID string) ([]DiscoveredRoute, error) {
	// Names depend on the whole catalog, also when one provider is asked for.
	routes, err := discoveredRoutes(s.DB)
	if err != nil {
		return nil, err
	}
	names := newRouteNames(routes)
	var result []DiscoveredRoute
	for _, route := range routes {
		if providerNodeID != "" && route.ProviderNodeID != providerNodeID {
			continue
		}
		name := names.name(route)
		route.ModelName = strings.ToLower(name.Model) // opaque IDs keep their case
		if route.Server = name.Host; name.Host != "" && strings.IndexFunc(route.declaredOwner, unicode.IsControl) < 0 {
			route.ServerName = strings.TrimSpace(route.declaredOwner)
		}
		result = append(result, route)
	}
	return result, nil
}

func discoveredRoutes(db physicalModelReader) ([]DiscoveredRoute, error) {
	query := `SELECT m.id,COALESCE(m.provider_node_id,''),COALESCE(n.prefix,''),m.kind,m.external_id,m.display_name,m.capabilities_json,m.limits_json,m.overrides_json,m.enabled,COALESCE(m.last_seen_at,''),
CASE json_type(m.raw_json,'$.model') WHEN 'text' THEN json_extract(m.raw_json,'$.model') ELSE '' END,
CASE json_type(m.raw_json,'$.owned_by') WHEN 'text' THEN json_extract(m.raw_json,'$.owned_by') ELSE '' END
FROM model_catalog m LEFT JOIN provider_nodes n ON n.id=m.provider_node_id
WHERE m.provider_node_id IS NOT NULL AND m.kind IN ('discovered','custom')
ORDER BY n.prefix,m.display_name,m.external_id,m.id`
	rows, err := db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []DiscoveredRoute
	for rows.Next() {
		var item DiscoveredRoute
		var caps, limits, overrides string
		var enabled int
		if err := rows.Scan(&item.ID, &item.ProviderNodeID, &item.ProviderPrefix, &item.Kind, &item.ExternalID, &item.DisplayName, &caps, &limits, &overrides, &enabled, &item.LastSeenAt, &item.declaredName, &item.declaredOwner); err != nil {
			return nil, err
		}
		if err := decodeJSON(caps, &item.Profile); err != nil {
			return nil, fmt.Errorf("route %q profile: %w", item.ID, err)
		}
		item.Profile = withCapabilityOverrides(item.Profile, overrides)
		if err := decodeJSON(limits, &item.Limits); err != nil {
			return nil, fmt.Errorf("route %q limits: %w", item.ID, err)
		}
		item.Enabled = enabled != 0
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	connections, err := connectionsForNode(db, "")
	if err != nil {
		return nil, err
	}
	assignments := map[string]map[string]ModelAssignmentSource{}
	assignmentQuery := `SELECT assignment.model_id,assignment.connection_id,assignment.source FROM model_connection_assignments assignment JOIN model_catalog model ON model.id=assignment.model_id`
	assignmentRows, err := db.Query(assignmentQuery)
	if err != nil {
		return nil, err
	}
	for assignmentRows.Next() {
		var modelID, connectionID string
		var source ModelAssignmentSource
		if err := assignmentRows.Scan(&modelID, &connectionID, &source); err != nil {
			assignmentRows.Close()
			return nil, err
		}
		if assignments[modelID] == nil {
			assignments[modelID] = map[string]ModelAssignmentSource{}
		}
		assignments[modelID][connectionID] = source
	}
	if err := assignmentRows.Err(); err != nil {
		assignmentRows.Close()
		return nil, err
	}
	if err := assignmentRows.Close(); err != nil {
		return nil, err
	}
	entitlements, err := connectionModelEntitlements(db, "")
	if err != nil {
		return nil, err
	}
	byConnectionRoute := make(map[string]ConnectionModelEntitlement, len(entitlements))
	for _, item := range entitlements {
		byConnectionRoute[item.ConnectionID+"\x00"+item.ExternalModelID] = item
	}
	for index := range result {
		item := &result[index]
		if item.Kind == "custom" {
			for _, connection := range connections {
				if connection.ProviderNodeID != item.ProviderNodeID {
					continue
				}
				status := "not_assigned"
				source := ModelAssignmentUser
				if assignmentSource, ok := assignments[item.ID][connection.ID]; ok {
					status = "assigned"
					source = assignmentSource
				}
				item.ConnectionAvailability = append(item.ConnectionAvailability, ConnectionModelEvidence{ConnectionID: connection.ID, ConnectionName: connection.Name, Status: status, Source: string(source), Enabled: connection.Enabled})
			}
			continue
		}
		for _, connection := range connections {
			if !connection.Enabled || connection.ProviderNodeID != item.ProviderNodeID {
				continue
			}
			evidence := ConnectionModelEvidence{ConnectionID: connection.ID, ConnectionName: connection.Name, Status: "unknown", Enabled: connection.Enabled}
			if recorded, ok := byConnectionRoute[connection.ID+"\x00"+item.ExternalID]; ok {
				evidence.Status, evidence.Source, evidence.ObservedAt = recorded.Status, recorded.Source, recorded.ObservedAt
			} else if source, assigned := assignments[item.ID][connection.ID]; assigned {
				evidence.Status, evidence.Source = "assigned", string(source)
			}
			item.ConnectionAvailability = append(item.ConnectionAvailability, evidence)
		}
	}
	return result, nil
}

type physicalModelReader interface {
	QueryRow(query string, args ...any) *sql.Row
	Query(query string, args ...any) (*sql.Rows, error)
}

func (s *Store) PhysicalModels() ([]PhysicalModel, error) {
	return readPhysicalModels(s.DB, `WHERE enabled=1`)
}

const physicalColumns = `SELECT id,name,identity_json,reasoning_json,loss_policy_json,allow_compatible_sources,allow_dynamic_sources,policy_json,capabilities_json,limits_json,discoverable,enabled FROM physical_models `

// readPhysicalModels reads many models with two queries, however many there are.
func readPhysicalModels(reader physicalModelReader, where string) ([]PhysicalModel, error) {
	sources, err := allPhysicalSources(reader)
	if err != nil {
		return nil, err
	}
	rows, err := reader.Query(physicalColumns + where + ` ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []PhysicalModel
	for rows.Next() {
		item, err := scanPhysicalModel(rows)
		if err != nil {
			return nil, err
		}
		item.Sources = sources[item.Name]
		result = append(result, item)
	}
	return result, rows.Err()
}

func allPhysicalSources(reader physicalModelReader) (map[string][]RouteReference, error) {
	rows, err := reader.Query(`SELECT physical_name,route_id,fidelity,evidence_json FROM physical_model_sources ORDER BY physical_name,position`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string][]RouteReference{}
	for rows.Next() {
		var item RouteReference
		var model, evidence string
		if err := rows.Scan(&model, &item.RouteID, &item.Fidelity, &evidence); err != nil {
			return nil, err
		}
		if err := decodeJSON(evidence, &item.Evidence); err != nil {
			return nil, err
		}
		result[model] = append(result[model], item)
	}
	return result, rows.Err()
}

func (s *Store) PhysicalModel(name string) (PhysicalModel, error) {
	return readPhysicalModel(s.DB, name)
}

func readPhysicalModel(reader physicalModelReader, name string) (PhysicalModel, error) {
	item, err := scanPhysicalModel(reader.QueryRow(physicalColumns+`WHERE name=? OR id=?`, name, name))
	if err != nil {
		return item, err
	}
	item.Sources, err = physicalSources(reader, item.Name)
	return item, err
}

func scanPhysicalModel(row interface{ Scan(...any) error }) (PhysicalModel, error) {
	var item PhysicalModel
	var identity, reasoning, lossPolicy, policy, caps, limits string
	var discoverable, enabled int
	var allowCompatible, allowDynamic int
	if err := row.Scan(&item.ID, &item.Name, &identity, &reasoning, &lossPolicy, &allowCompatible, &allowDynamic, &policy, &caps, &limits, &discoverable, &enabled); err != nil {
		return item, err
	}
	if err := decodeJSON(policy, &item.Policy); err != nil {
		return item, fmt.Errorf("physical model %q policy: %w", item.Name, err)
	}
	if err := decodeJSON(identity, &item.Identity); err != nil {
		return item, fmt.Errorf("physical model %q identity: %w", item.Name, err)
	}
	if err := decodeJSON(reasoning, &item.Reasoning); err != nil {
		return item, fmt.Errorf("physical model %q reasoning: %w", item.Name, err)
	}
	if err := decodeJSON(lossPolicy, &item.LossPolicy); err != nil {
		return item, fmt.Errorf("physical model %q loss policy: %w", item.Name, err)
	}
	if err := decodeJSON(caps, &item.Profile); err != nil {
		return item, fmt.Errorf("physical model %q profile: %w", item.Name, err)
	}
	if err := decodeJSON(limits, &item.Limits); err != nil {
		return item, fmt.Errorf("physical model %q limits: %w", item.Name, err)
	}
	item.Discoverable, item.Enabled = discoverable != 0, enabled != 0
	item.AllowCompatibleSources, item.AllowDynamicSources = allowCompatible != 0, allowDynamic != 0
	return item, nil
}

func physicalSources(reader physicalModelReader, name string) ([]RouteReference, error) {
	rows, err := reader.Query(`SELECT route_id,fidelity,evidence_json FROM physical_model_sources WHERE physical_name=? ORDER BY position`, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []RouteReference
	for rows.Next() {
		var item RouteReference
		var evidence string
		if err := rows.Scan(&item.RouteID, &item.Fidelity, &evidence); err != nil {
			return nil, err
		}
		if err := decodeJSON(evidence, &item.Evidence); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (s *Store) UpsertPhysicalModel(item PhysicalModel) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := upsertPhysicalModelTx(tx, item); err != nil {
		return err
	}
	return tx.Commit()
}

type physicalModelExecutor interface {
	physicalModelReader
	Exec(query string, args ...any) (sql.Result, error)
}

func upsertPhysicalModelTx(tx physicalModelExecutor, item PhysicalModel) error {
	if item.Name == "" {
		return fmt.Errorf("physical model name is required")
	}
	if item.ID == "" {
		_ = tx.QueryRow(`SELECT id FROM physical_models WHERE name=?`, item.Name).Scan(&item.ID)
		if item.ID == "" {
			item.ID = string(modelgraph.NewPhysicalID())
		}
	}
	var priorName string
	if err := tx.QueryRow(`SELECT name FROM physical_models WHERE id=?`, item.ID).Scan(&priorName); err == nil && priorName != item.Name {
		if _, err := tx.Exec(`PRAGMA defer_foreign_keys=ON`); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE physical_models SET name=? WHERE id=?`, item.Name, item.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE physical_model_sources SET physical_name=? WHERE physical_name=?`, item.Name, priorName); err != nil {
			return err
		}
		if err := renameTransformModelScope(tx, priorName, item.Name); err != nil {
			return err
		}
	}
	if err := kernel.ValidateLossPolicy(item.LossPolicy); err != nil {
		return fmt.Errorf("physical model %q loss policy: %w", item.Name, err)
	}
	if item.Policy.Ref == (extensions.Ref{}) {
		item.Policy.Ref = kernel.StrategyRef("ordered-fallback", 1)
	}
	if err := validateStrategySpec(item.Policy); err != nil {
		return fmt.Errorf("physical model %q source policy: %w", item.Name, err)
	}
	if item.Identity.CanonicalName == "" {
		item.Identity.CanonicalName = item.Name
	}
	identity, err := json.Marshal(item.Identity)
	if err != nil {
		return fmt.Errorf("encode physical model identity: %w", err)
	}
	reasoning, err := json.Marshal(item.Reasoning)
	if err != nil {
		return fmt.Errorf("encode physical model reasoning: %w", err)
	}
	lossPolicy, err := json.Marshal(item.LossPolicy)
	if err != nil {
		return fmt.Errorf("encode physical model loss policy: %w", err)
	}
	policy, err := json.Marshal(item.Policy)
	if err != nil {
		return fmt.Errorf("encode physical model policy: %w", err)
	}
	caps, err := json.Marshal(item.Profile)
	if err != nil {
		return fmt.Errorf("encode physical model profile: %w", err)
	}
	limits, err := json.Marshal(item.Limits)
	if err != nil {
		return fmt.Errorf("encode physical model limits: %w", err)
	}
	if _, err = tx.Exec(`INSERT INTO physical_models(name,identity_json,reasoning_json,loss_policy_json,allow_compatible_sources,allow_dynamic_sources,policy_json,capabilities_json,limits_json,discoverable,enabled,updated_at,id) VALUES(?,?,?,?,?,?,?,?,?,?,?,CURRENT_TIMESTAMP,?)
ON CONFLICT(id) DO UPDATE SET name=excluded.name,identity_json=excluded.identity_json,reasoning_json=excluded.reasoning_json,loss_policy_json=excluded.loss_policy_json,allow_compatible_sources=excluded.allow_compatible_sources,allow_dynamic_sources=excluded.allow_dynamic_sources,policy_json=excluded.policy_json,capabilities_json=excluded.capabilities_json,limits_json=excluded.limits_json,discoverable=excluded.discoverable,enabled=excluded.enabled,updated_at=CURRENT_TIMESTAMP`, item.Name, string(identity), string(reasoning), string(lossPolicy), boolInt(item.AllowCompatibleSources), boolInt(item.AllowDynamicSources), string(policy), string(caps), string(limits), boolInt(item.Discoverable), boolInt(item.Enabled), item.ID); err != nil {
		return err
	}
	if _, err = tx.Exec(`DELETE FROM physical_model_sources WHERE physical_name=?`, item.Name); err != nil {
		return err
	}
	for position, source := range item.Sources {
		if source.RouteID == "" {
			return fmt.Errorf("physical model source %d has empty route ID", position)
		}
		switch source.Fidelity {
		case "", kernel.FidelityExact, kernel.FidelityAlias, kernel.FidelityCompatible, kernel.FidelityDynamic, kernel.FidelityUnknown:
		default:
			return fmt.Errorf("physical model source %d has invalid fidelity %q", position, source.Fidelity)
		}
		if source.Fidelity == kernel.FidelityAlias && len(source.Evidence) == 0 {
			return fmt.Errorf("physical model source %d alias fidelity requires evidence", position)
		}
		var count int
		if err = tx.QueryRow(`SELECT count(*) FROM model_catalog WHERE id=? AND provider_node_id IS NOT NULL AND kind IN ('discovered','custom')`, source.RouteID).Scan(&count); err != nil {
			return err
		}
		if count == 0 {
			return fmt.Errorf("route %q is not a discovered or custom provider route", source.RouteID)
		}
		if source.Fidelity == "" {
			source.Fidelity = kernel.FidelityUnknown
		}
		evidence, marshalErr := json.Marshal(source.Evidence)
		if marshalErr != nil {
			return marshalErr
		}
		if _, err = tx.Exec(`INSERT INTO physical_model_sources(physical_name,position,route_id,fidelity,evidence_json) VALUES(?,?,?,?,?)`, item.Name, position, source.RouteID, source.Fidelity, string(evidence)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) DeletePhysicalModel(name string) error {
	var id string
	if err := s.DB.QueryRow(`SELECT id FROM physical_models WHERE name=? OR id=?`, name, name).Scan(&id); err != nil {
		return err
	}
	var count int
	if err := s.DB.QueryRow(`SELECT count(*) FROM combo_model_members WHERE ref_kind='physical' AND ref_id=?`, id).Scan(&count); err != nil {
		return err
	}
	if count != 0 {
		return fmt.Errorf("physical model %q: %w", name, ErrModelReferenced)
	}
	result, err := s.DB.Exec(`DELETE FROM physical_models WHERE id=?`, id)
	if err != nil {
		return err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return notFoundf("physical model %q not found", name)
	}
	_, err = s.DB.Exec(`DELETE FROM model_pins WHERE physical_id=?`, id)
	return err
}

func (s *Store) ComboModels() ([]ComboModel, error) {
	rows, err := s.DB.Query(`SELECT id,name,reasoning_json,loss_policy_json,strategy_json,discoverable,enabled FROM combo_models WHERE enabled=1 ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []ComboModel
	for rows.Next() {
		var item ComboModel
		var reasoning, lossPolicy, strategy string
		var discoverable, enabled int
		if err := rows.Scan(&item.ID, &item.Name, &reasoning, &lossPolicy, &strategy, &discoverable, &enabled); err != nil {
			return nil, err
		}
		if err := decodeJSON(strategy, &item.Strategy); err != nil {
			return nil, fmt.Errorf("combo model %q strategy: %w", item.Name, err)
		}
		if err := decodeJSON(reasoning, &item.Reasoning); err != nil {
			return nil, fmt.Errorf("combo model %q reasoning: %w", item.Name, err)
		}
		if err := decodeJSON(lossPolicy, &item.LossPolicy); err != nil {
			return nil, fmt.Errorf("combo model %q loss policy: %w", item.Name, err)
		}
		item.Discoverable, item.Enabled = discoverable != 0, enabled != 0
		item.Members, err = s.comboMembers(item.Name)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (s *Store) ComboModel(name string) (ComboModel, error) {
	var item ComboModel
	var reasoning, lossPolicy, strategy string
	var discoverable, enabled int
	err := s.DB.QueryRow(`SELECT id,name,reasoning_json,loss_policy_json,strategy_json,discoverable,enabled FROM combo_models WHERE name=? OR id=?`, name, name).Scan(&item.ID, &item.Name, &reasoning, &lossPolicy, &strategy, &discoverable, &enabled)
	if err != nil {
		return item, err
	}
	if err := decodeJSON(strategy, &item.Strategy); err != nil {
		return item, fmt.Errorf("combo model %q strategy: %w", name, err)
	}
	if err := decodeJSON(reasoning, &item.Reasoning); err != nil {
		return item, fmt.Errorf("combo model %q reasoning: %w", name, err)
	}
	if err := decodeJSON(lossPolicy, &item.LossPolicy); err != nil {
		return item, fmt.Errorf("combo model %q loss policy: %w", name, err)
	}
	item.Discoverable, item.Enabled = discoverable != 0, enabled != 0
	item.Members, err = s.comboMembers(item.Name)
	return item, err
}

func (s *Store) comboMembers(name string) ([]ModelReference, error) {
	rows, err := s.DB.Query(`SELECT ref_kind,ref_id,options_json FROM combo_model_members WHERE combo_name=? ORDER BY position`, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []ModelReference
	for rows.Next() {
		var item ModelReference
		var options struct {
			Weight int `json:"weight,omitempty"`
		}
		var rawOptions string
		if err := rows.Scan(&item.Kind, &item.ID, &rawOptions); err != nil {
			return nil, err
		}
		if err := decodeJSON(rawOptions, &options); err != nil {
			return nil, fmt.Errorf("combo model %q member options: %w", name, err)
		}
		item.Weight = options.Weight
		result = append(result, item)
	}
	return result, rows.Err()
}

func (s *Store) UpsertComboModel(item ComboModel) error {
	if item.Name == "" {
		return fmt.Errorf("combo model name is required")
	}
	if item.ID == "" {
		_ = s.DB.QueryRow(`SELECT id FROM combo_models WHERE name=?`, item.Name).Scan(&item.ID)
		if item.ID == "" {
			item.ID = string(modelgraph.NewComboID())
		}
	}
	if err := kernel.ValidateLossPolicy(item.LossPolicy); err != nil {
		return fmt.Errorf("combo model %q loss policy: %w", item.Name, err)
	}
	if item.Strategy.Ref == (extensions.Ref{}) {
		item.Strategy.Ref = kernel.StrategyRef("ordered-fallback", 1)
	}
	if err := validateStrategySpec(item.Strategy); err != nil {
		return fmt.Errorf("combo model %q strategy: %w", item.Name, err)
	}
	strategy, err := json.Marshal(item.Strategy)
	if err != nil {
		return fmt.Errorf("encode combo strategy: %w", err)
	}
	reasoning, err := json.Marshal(item.Reasoning)
	if err != nil {
		return fmt.Errorf("encode combo reasoning: %w", err)
	}
	lossPolicy, err := json.Marshal(item.LossPolicy)
	if err != nil {
		return fmt.Errorf("encode combo model loss policy: %w", err)
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var priorName string
	if err := tx.QueryRow(`SELECT name FROM combo_models WHERE id=?`, item.ID).Scan(&priorName); err == nil && priorName != item.Name {
		if _, err := tx.Exec(`PRAGMA defer_foreign_keys=ON`); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE combo_models SET name=? WHERE id=?`, item.Name, item.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE combo_model_members SET combo_name=? WHERE combo_name=?`, item.Name, priorName); err != nil {
			return err
		}
		if err := renameTransformModelScope(tx, priorName, item.Name); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(`INSERT INTO combo_models(name,reasoning_json,loss_policy_json,strategy_json,discoverable,enabled,updated_at,id) VALUES(?,?,?,?,?,?,CURRENT_TIMESTAMP,?)
ON CONFLICT(id) DO UPDATE SET name=excluded.name,reasoning_json=excluded.reasoning_json,loss_policy_json=excluded.loss_policy_json,strategy_json=excluded.strategy_json,discoverable=excluded.discoverable,enabled=excluded.enabled,updated_at=CURRENT_TIMESTAMP`, item.Name, string(reasoning), string(lossPolicy), string(strategy), boolInt(item.Discoverable), boolInt(item.Enabled), item.ID); err != nil {
		return err
	}
	if _, err = tx.Exec(`DELETE FROM combo_model_members WHERE combo_name=?`, item.Name); err != nil {
		return err
	}
	for position, member := range item.Members {
		if member.ID == "" {
			return fmt.Errorf("combo member %d has empty reference ID", position)
		}
		if member.Kind != PhysicalReference && member.Kind != ComboReference {
			return fmt.Errorf("combo member %d has unsupported reference kind %q", position, member.Kind)
		}
		if member.Weight < 0 {
			return fmt.Errorf("combo member %d has negative weight", position)
		}
		if member.Kind == ComboReference && (member.ID == item.Name || member.ID == item.ID) {
			return fmt.Errorf("combo model %q cannot reference itself", item.Name)
		}
		var count int
		table := "physical_models"
		if member.Kind == ComboReference {
			table = "combo_models"
		}
		if err = tx.QueryRow(`SELECT count(*) FROM `+table+` WHERE (id=? OR name=?) AND enabled=1`, member.ID, member.ID).Scan(&count); err != nil {
			return err
		}
		if count == 0 {
			return fmt.Errorf("combo member %s %q does not exist or is disabled", member.Kind, member.ID)
		}
		if err = tx.QueryRow(`SELECT id FROM `+table+` WHERE (id=? OR name=?) AND enabled=1`, member.ID, member.ID).Scan(&member.ID); err != nil {
			return err
		}
		options, err := json.Marshal(struct {
			Weight int `json:"weight,omitempty"`
		}{Weight: member.Weight})
		if err != nil {
			return fmt.Errorf("encode combo member %d options: %w", position, err)
		}
		if _, err = tx.Exec(`INSERT INTO combo_model_members(combo_name,position,ref_kind,ref_id,options_json) VALUES(?,?,?,?,?)`, item.Name, position, member.Kind, member.ID, string(options)); err != nil {
			return err
		}
	}
	cycle, err := comboHasCycle(tx, item.ID)
	if err != nil {
		return err
	}
	if cycle {
		return fmt.Errorf("combo model %q introduces a reference cycle", item.Name)
	}
	return tx.Commit()
}

func validateStrategySpec(spec StrategySpec) error {
	if err := spec.Ref.Validate(); err != nil {
		return fmt.Errorf("strategy requires an exact versioned reference: %w", err)
	}
	if spec.Ref.Kind != kernel.StrategyExtensionKind {
		return fmt.Errorf("strategy ref kind must be %q", kernel.StrategyExtensionKind)
	}
	return nil
}

func comboHasCycle(tx *sql.Tx, root string) (bool, error) {
	visiting := map[string]bool{}
	visited := map[string]bool{}
	var visit func(string) (bool, error)
	visit = func(name string) (bool, error) {
		if visiting[name] {
			return true, nil
		}
		if visited[name] {
			return false, nil
		}
		visiting[name] = true
		var comboName string
		if err := tx.QueryRow(`SELECT name FROM combo_models WHERE id=?`, name).Scan(&comboName); err != nil {
			return false, err
		}
		rows, err := tx.Query(`SELECT ref_id FROM combo_model_members WHERE combo_name=? AND ref_kind='combo'`, comboName)
		if err != nil {
			return false, err
		}
		for rows.Next() {
			var child string
			if err := rows.Scan(&child); err != nil {
				rows.Close()
				return false, err
			}
			cycle, err := visit(child)
			if err != nil || cycle {
				rows.Close()
				return cycle, err
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return false, err
		}
		rows.Close()
		delete(visiting, name)
		visited[name] = true
		return false, nil
	}
	return visit(root)
}

func (s *Store) DeleteComboModel(name string) error {
	var id string
	if err := s.DB.QueryRow(`SELECT id FROM combo_models WHERE name=? OR id=?`, name, name).Scan(&id); err != nil {
		return err
	}
	var count int
	if err := s.DB.QueryRow(`SELECT count(*) FROM combo_model_members WHERE ref_kind='combo' AND ref_id=?`, id).Scan(&count); err != nil {
		return err
	}
	if count != 0 {
		return fmt.Errorf("combo model %q: %w", name, ErrModelReferenced)
	}
	result, err := s.DB.Exec(`DELETE FROM combo_models WHERE id=?`, id)
	if err != nil {
		return err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return notFoundf("combo model %q not found", name)
	}
	return nil
}

func decodeJSON(raw string, target any) error {
	if raw == "" {
		return nil
	}
	return json.Unmarshal([]byte(raw), target)
}
