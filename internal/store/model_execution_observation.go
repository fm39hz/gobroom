package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/fm39hz/gobroom/internal/extensions"
)

var ErrModelExecutionScopeChanged = errors.New("model execution scope changed")

// ValidateModelExecutionScope is an explicit-probe admission fence, not a
// change to the normal serving snapshot's pinned-route semantics. Token-only
// renewal retains this model scope; the credential lease owns token validity.
func (s *Store) ValidateModelExecutionScope(ctx context.Context, binding CredentialBinding, node ProviderNode) error {
	var live CredentialBinding
	var current ProviderNode
	err := s.DB.QueryRowContext(ctx, `SELECT c.id,c.credential_type,p.revision,n.id,n.definition_id,n.definition_contract_version,n.base_url,n.models_path,n.protocol
FROM connections c JOIN connection_principals p ON p.connection_id=c.id
JOIN provider_nodes n ON n.id=c.provider_node_id
WHERE c.id=? AND c.enabled=1 AND n.enabled=1`, binding.ID).Scan(&live.ID, &live.Type, &live.PrincipalGeneration, &current.ID, &current.DefinitionID, &current.DefinitionContractVersion, &current.BaseURL, &current.ModelsPath, &current.Protocol)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrModelExecutionScopeChanged
	}
	if err != nil {
		return err
	}
	live.Owner = CredentialOwner{ProviderNodeID: current.ID, Definition: current.DefinitionRef()}
	if modelExecutionScope(live, current) != modelExecutionScope(binding, node) {
		return ErrModelExecutionScopeChanged
	}
	return nil
}

// ReadModelExecutionObservation is independent of inventory/entitlement and
// routing policy. A probe targets an exact account/model, even if that model
// was deliberately not imported into the model graph. Current ownership and
// node configuration are checked by the same indexed read as the observation.
func (s *Store) ReadModelExecutionObservation(ctx context.Context, binding CredentialBinding, node ProviderNode, externalID string) (extensions.ModelExecutionObservation, error) {
	var observed extensions.ModelExecutionObservation
	var encoded string
	err := s.DB.QueryRowContext(ctx, `SELECT d.definition_fingerprint,d.values_json
FROM connection_model_execution d
JOIN connections c ON c.id=d.connection_id AND c.enabled=1
JOIN connection_principals p ON p.connection_id=c.id
JOIN provider_nodes n ON n.id=c.provider_node_id AND n.enabled=1
WHERE d.connection_id=? AND d.external_model_id=? AND d.provider_node_id=? AND d.scope_fingerprint=?
AND c.credential_type=? AND p.revision=? AND n.id=? AND n.definition_id=? AND n.definition_contract_version=?
AND n.base_url=? AND n.models_path=? AND n.protocol=?`, binding.ID, externalID, node.ID, modelExecutionScope(binding, node),
		binding.Type, binding.PrincipalGeneration, node.ID, node.DefinitionID, node.DefinitionContractVersion, node.BaseURL, node.ModelsPath, node.Protocol).Scan(&observed.DefinitionFingerprint, &encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return extensions.ModelExecutionObservation{}, nil
	}
	if err != nil {
		return extensions.ModelExecutionObservation{}, err
	}
	observed.Values, err = decodeModelExecutionValues(encoded)
	if err != nil {
		return extensions.ModelExecutionObservation{}, err
	}
	return observed, nil
}
