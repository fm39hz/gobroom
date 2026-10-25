package store

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/fm39hz/gobroom/internal/extensions"
)

const modelExecutionCatalogMaxEntries = 2048
const modelExecutionCatalogMaxBytes = 8 << 20

// Token revision is intentionally absent: a renewal for the same principal
// retains observations, while replacement or a different provider scope does not.
func modelExecutionScope(binding CredentialBinding, node ProviderNode) string {
	return configGeneration(binding.ID, binding.Type, binding.PrincipalGeneration,
		binding.Owner.ProviderNodeID, binding.Owner.Definition.Kind,
		binding.Owner.Definition.ID, fmt.Sprint(binding.Owner.Definition.ContractVersion),
		node.ID, node.DefinitionID, fmt.Sprint(node.DefinitionContractVersion),
		node.BaseURL, node.ModelsPath, node.Protocol)
}

// Only structural validation belongs here. Discovery and snapshot loading
// validate the exact contracts against their frozen extension catalogs.
func prepareModelExecutionImport(input CatalogImportInput) (map[string]struct{}, map[string]string, error) {
	if len(input.ModelExecutionData) > 0 {
		decoded, err := hex.DecodeString(input.ExecutionFingerprint)
		if err != nil || len(decoded) != 32 {
			return nil, nil, fmt.Errorf("model execution import requires its captured definition fingerprint")
		}
	}
	if len(input.ModelExecutionData) > modelExecutionCatalogMaxEntries {
		return nil, nil, fmt.Errorf("model execution catalog exceeds its entry limit")
	}
	ids := input.ExternalIDs
	if input.Static && ids == nil {
		ids = make([]string, 0, len(input.Models))
		for _, model := range input.Models {
			ids = append(ids, model.ExternalID)
		}
	}
	observed := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			return nil, nil, fmt.Errorf("model execution observation requires an external model ID")
		}
		observed[id] = struct{}{}
	}
	encoded := make(map[string]string, len(input.ModelExecutionData))
	total := 2 // Opening and closing braces of the encoded catalog map.
	for id, values := range input.ModelExecutionData {
		if _, ok := observed[id]; !ok {
			return nil, nil, fmt.Errorf("model execution data must belong to an observed external model ID")
		}
		owned, err := extensions.OwnModelExecutionValues(values)
		if err != nil {
			return nil, nil, err
		}
		data, err := json.Marshal(owned)
		if err != nil {
			return nil, nil, fmt.Errorf("model execution data cannot be encoded")
		}
		key, err := json.Marshal(id)
		if err != nil {
			return nil, nil, fmt.Errorf("model execution data key cannot be encoded")
		}
		if len(encoded) > 0 {
			total++ // Comma between entries.
		}
		total += len(key) + 1 + len(data)
		if total > modelExecutionCatalogMaxBytes {
			return nil, nil, fmt.Errorf("model execution catalog exceeds its encoded byte limit")
		}
		encoded[id] = string(data)
	}
	return observed, encoded, nil
}

func replaceModelExecutionTx(ctx context.Context, tx *sql.Tx, binding CredentialBinding, node ProviderNode, observed map[string]struct{}, encoded map[string]string, complete bool, definitionFingerprint string) error {
	if complete {
		if _, err := tx.ExecContext(ctx, `DELETE FROM connection_model_execution WHERE connection_id=?`, binding.ID); err != nil {
			return err
		}
	}
	scope := modelExecutionScope(binding, node)
	for id := range observed {
		if !complete {
			if _, err := tx.ExecContext(ctx, `DELETE FROM connection_model_execution WHERE connection_id=? AND external_model_id=?`, binding.ID, id); err != nil {
				return err
			}
		}
		data := encoded[id]
		if data == "" || data == "[]" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO connection_model_execution(connection_id,external_model_id,provider_node_id,scope_fingerprint,definition_fingerprint,values_json) VALUES(?,?,?,?,?,?)`, binding.ID, id, node.ID, scope, definitionFingerprint, data); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) loadRouteModelExecution(routes []RouteRecord) error {
	type routeKey struct{ connectionID, externalID, nodeID, scope string }
	indices := make(map[routeKey][]int, len(routes))
	for i := range routes {
		r := &routes[i]
		if r.CredentialID == "" {
			continue
		}
		key := routeKey{r.CredentialID, r.ExternalModel, r.NodeID, r.executionScope}
		indices[key] = append(indices[key], i)
	}
	if len(indices) == 0 {
		return nil
	}
	rows, err := s.DB.Query(`SELECT d.connection_id,d.external_model_id,d.provider_node_id,d.scope_fingerprint,d.definition_fingerprint,d.values_json FROM connection_model_execution d WHERE EXISTS (SELECT 1 FROM model_catalog m WHERE m.provider_node_id=d.provider_node_id AND m.external_id=d.external_model_id AND m.enabled=1)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key routeKey
		var encoded, definitionFingerprint string
		if err := rows.Scan(&key.connectionID, &key.externalID, &key.nodeID, &key.scope, &definitionFingerprint, &encoded); err != nil {
			return err
		}
		for _, i := range indices[key] {
			owned, err := decodeModelExecutionValues(encoded)
			if err != nil {
				return fmt.Errorf("stored model execution data is invalid")
			}
			routes[i].ExecutionData = owned
			routes[i].ExecutionFingerprint = definitionFingerprint
			if len(owned) > 0 {
				routes[i].ModelGeneration = configGeneration(routes[i].ModelGeneration, encoded, definitionFingerprint)
			}
		}
	}
	return rows.Err()
}

func decodeModelExecutionValues(encoded string) ([]extensions.ModelExecutionValue, error) {
	var values []extensions.ModelExecutionValue
	if len(encoded) > modelExecutionCatalogMaxBytes || json.Unmarshal([]byte(encoded), &values) != nil {
		return nil, fmt.Errorf("stored model execution data is invalid")
	}
	owned, err := extensions.OwnModelExecutionValues(values)
	if err != nil {
		return nil, fmt.Errorf("stored model execution data is invalid")
	}
	return owned, nil
}
