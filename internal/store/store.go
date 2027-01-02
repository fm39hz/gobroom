package store

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/fm39hz/gobroom/internal/ranking"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fm39hz/gobroom/internal/access"
	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/modelgraph"
	"github.com/fm39hz/gobroom/internal/quota"
	_ "modernc.org/sqlite"
)

type Store struct {
	DB              *sql.DB
	runtime         runtimeStatements
	usageReset      UsageResetCount
	usageMu         sync.RWMutex
	usageCatalog    *extensions.Snapshot
	usageLimits     kernel.UsageLimits
	usageLimitsSet  bool
	usageCapture    kernel.UsageCapturePolicy
	usageCaptureSet bool
	rankingMu       sync.Mutex
	rankings        []ranking.Snapshot // decoded, until the next save
}

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", withConnectionPragmas(path))
	if err != nil {
		return nil, err
	}
	s := &Store{DB: db, usageCapture: kernel.DefaultUsageCapturePolicy()}
	if err := s.Migrate(); err != nil {
		db.Close()
		return nil, err
	}
	if err := s.prepareRuntimeStatements(); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

// withConnectionPragmas installs settings in the driver's DSN so every
// physical connection opened by database/sql receives them. Executing PRAGMA
// statements once through *sql.DB configures only one pooled connection.
// Explicit store transactions mutate state: reserve the WAL writer before
// validation reads, avoiding SQLITE_BUSY_SNAPSHOT on deferred read/write upgrade.
func withConnectionPragmas(path string) string {
	dsn := path
	if dsn == ":memory:" {
		dsn = "file::memory:?cache=shared"
	}
	separator := "?"
	if strings.Contains(dsn, "?") {
		separator = "&"
	}
	return dsn + separator + "_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)&_txlock=immediate"
}

func (s *Store) Close() error { return errors.Join(s.runtime.close(), s.DB.Close()) }

func (s *Store) Migrate() error {
	_, err := s.DB.Exec(`
CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY);
CREATE TABLE IF NOT EXISTS provider_nodes (
  id TEXT PRIMARY KEY, name TEXT NOT NULL, base_url TEXT NOT NULL,
  protocol TEXT NOT NULL, definition_id TEXT NOT NULL DEFAULT '', definition_contract_version INTEGER NOT NULL DEFAULT 1, prefix TEXT NOT NULL DEFAULT '', models_path TEXT NOT NULL DEFAULT '/models',
  auth_mode TEXT NOT NULL DEFAULT 'api_key', enabled INTEGER NOT NULL DEFAULT 1,
  config_json TEXT NOT NULL DEFAULT '{}', created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE IF NOT EXISTS connections (
  id TEXT PRIMARY KEY, provider_node_id TEXT NOT NULL REFERENCES provider_nodes(id) ON DELETE CASCADE,
  name TEXT NOT NULL, email TEXT NOT NULL DEFAULT '', credential_type TEXT NOT NULL, secret_ref TEXT NOT NULL DEFAULT '',
  priority INTEGER NOT NULL DEFAULT 100, enabled INTEGER NOT NULL DEFAULT 1,
  state_json TEXT NOT NULL DEFAULT '{}', created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE IF NOT EXISTS connection_credential_revisions (
  connection_id TEXT PRIMARY KEY REFERENCES connections(id) ON DELETE CASCADE,
  revision TEXT NOT NULL DEFAULT (lower(hex(randomblob(16))))
);
CREATE TABLE IF NOT EXISTS connection_principals (
  connection_id TEXT PRIMARY KEY REFERENCES connections(id) ON DELETE CASCADE,
  revision TEXT NOT NULL DEFAULT (lower(hex(randomblob(16))))
);
CREATE TABLE IF NOT EXISTS credential_activations (
  connection_id TEXT PRIMARY KEY REFERENCES connections(id) ON DELETE CASCADE,
  provider_node_id TEXT NOT NULL, definition_id TEXT NOT NULL, definition_contract_version INTEGER NOT NULL,
  credential_type TEXT NOT NULL, revision TEXT NOT NULL, status TEXT NOT NULL,
  attempts INTEGER NOT NULL DEFAULT 0, next_attempt_ns INTEGER NOT NULL DEFAULT 0, error_code TEXT NOT NULL DEFAULT '',
  progress_json TEXT NOT NULL DEFAULT '{}', updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_credential_activations_due
ON credential_activations(status,next_attempt_ns,connection_id);
CREATE TRIGGER IF NOT EXISTS connection_credential_revision_insert
AFTER INSERT ON connections BEGIN
  INSERT INTO connection_credential_revisions(connection_id) VALUES(NEW.id);
END;
CREATE TRIGGER IF NOT EXISTS connection_credential_revision_update
AFTER UPDATE OF provider_node_id,credential_type,secret_ref,enabled ON connections BEGIN
  UPDATE connection_credential_revisions SET revision=lower(hex(randomblob(16))) WHERE connection_id=NEW.id;
END;
CREATE TRIGGER IF NOT EXISTS connection_principal_revision_insert
AFTER INSERT ON connections BEGIN
  INSERT INTO connection_principals(connection_id) VALUES(NEW.id);
END;
CREATE TRIGGER IF NOT EXISTS connection_principal_revision_update
AFTER UPDATE OF provider_node_id,credential_type,secret_ref ON connections
WHEN OLD.provider_node_id IS NOT NEW.provider_node_id OR OLD.credential_type IS NOT NEW.credential_type OR OLD.secret_ref IS NOT NEW.secret_ref BEGIN
  UPDATE connection_principals SET revision=lower(hex(randomblob(16))) WHERE connection_id=NEW.id;
END;
CREATE TRIGGER IF NOT EXISTS provider_credential_owner_update
AFTER UPDATE OF definition_id,definition_contract_version ON provider_nodes
WHEN OLD.definition_id IS NOT NEW.definition_id
  OR OLD.definition_contract_version IS NOT NEW.definition_contract_version
BEGIN
  UPDATE connection_credential_revisions SET revision=lower(hex(randomblob(16)))
  WHERE connection_id IN (SELECT id FROM connections WHERE provider_node_id=NEW.id);
END;
CREATE TRIGGER IF NOT EXISTS provider_principal_owner_update
AFTER UPDATE OF definition_id,definition_contract_version ON provider_nodes
WHEN OLD.definition_id IS NOT NEW.definition_id
  OR OLD.definition_contract_version IS NOT NEW.definition_contract_version
BEGIN
  UPDATE connection_principals SET revision=lower(hex(randomblob(16)))
  WHERE connection_id IN (SELECT id FROM connections WHERE provider_node_id=NEW.id);
END;
INSERT OR IGNORE INTO connection_credential_revisions(connection_id) SELECT id FROM connections;
INSERT OR IGNORE INTO connection_principals(connection_id) SELECT id FROM connections;
CREATE TABLE IF NOT EXISTS model_catalog (
  id TEXT PRIMARY KEY, provider_node_id TEXT REFERENCES provider_nodes(id) ON DELETE CASCADE,
  kind TEXT NOT NULL, external_id TEXT NOT NULL DEFAULT '', display_name TEXT NOT NULL,
  capabilities_json TEXT NOT NULL DEFAULT '{}', limits_json TEXT NOT NULL DEFAULT '{}', overrides_json TEXT NOT NULL DEFAULT '{}',
  raw_json TEXT NOT NULL DEFAULT '{}', enabled INTEGER NOT NULL DEFAULT 1,
  last_seen_at TEXT, created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_model_catalog_node ON model_catalog(provider_node_id);
CREATE TABLE IF NOT EXISTS model_connection_assignments (
  model_id TEXT NOT NULL REFERENCES model_catalog(id) ON DELETE CASCADE,
  connection_id TEXT NOT NULL REFERENCES connections(id) ON DELETE CASCADE,
  source TEXT NOT NULL CHECK(source IN ('user_assignment','static_model_catalog')),
  PRIMARY KEY(model_id,connection_id)
);
CREATE INDEX IF NOT EXISTS idx_model_connection_assignments_connection ON model_connection_assignments(connection_id,model_id);
CREATE INDEX IF NOT EXISTS idx_custom_model_identity ON model_catalog(provider_node_id,external_id) WHERE kind='custom' AND external_id<>'';
CREATE TABLE IF NOT EXISTS quota_snapshots (
  id TEXT PRIMARY KEY, provider_node_id TEXT NOT NULL, connection_id TEXT,
  model_ref TEXT, window_name TEXT NOT NULL, generation TEXT NOT NULL DEFAULT '',
  authority INTEGER NOT NULL DEFAULT 0, observed_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
  observed_at_ns INTEGER NOT NULL DEFAULT 0, used REAL NOT NULL DEFAULT 0,
  limit_value REAL, remaining REAL, reset_at TEXT, source TEXT NOT NULL DEFAULT 'provider',
  metadata_json TEXT NOT NULL DEFAULT '{}', updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_quota_lookup ON quota_snapshots(provider_node_id,connection_id,model_ref,window_name);
CREATE TABLE IF NOT EXISTS operation_quota_snapshots (
  provider_node_id TEXT NOT NULL, connection_id TEXT NOT NULL, model_ref TEXT NOT NULL,
  operation_id TEXT NOT NULL, operation_version INTEGER NOT NULL CHECK(operation_version>0), window_name TEXT NOT NULL,
  generation TEXT NOT NULL, authority INTEGER NOT NULL, observed_at_ns INTEGER NOT NULL,
  used REAL NOT NULL, limit_value REAL, remaining REAL, reset_at TEXT, source TEXT NOT NULL, metadata_json TEXT NOT NULL,
  PRIMARY KEY(provider_node_id,connection_id,model_ref,operation_id,operation_version,window_name)
);
CREATE TABLE IF NOT EXISTS quota_subject_snapshots (
  id TEXT PRIMARY KEY, provider_node_id TEXT NOT NULL, connection_id TEXT, model_ref TEXT,
  origin_route_id TEXT NOT NULL, subject_kind TEXT NOT NULL, subject_id TEXT NOT NULL,
  subject_generation TEXT NOT NULL, group_name TEXT NOT NULL, constraint_operation_id TEXT NOT NULL DEFAULT '',
  constraint_operation_version INTEGER NOT NULL DEFAULT 0, operation_id TEXT NOT NULL DEFAULT '', operation_version INTEGER NOT NULL DEFAULT 0,
  window_name TEXT NOT NULL, generation TEXT NOT NULL,
  authority INTEGER NOT NULL, observed_at_ns INTEGER NOT NULL, used REAL NOT NULL,
  limit_value REAL, remaining REAL, reset_at TEXT, source TEXT NOT NULL, metadata_json TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_quota_subject_lookup ON quota_subject_snapshots(subject_kind,subject_id,subject_generation,group_name,window_name);
CREATE TABLE IF NOT EXISTS connection_runtime (
  connection_id TEXT PRIMARY KEY REFERENCES connections(id) ON DELETE CASCADE,
  status TEXT NOT NULL DEFAULT 'active', consecutive_failures INTEGER NOT NULL DEFAULT 0,
  cooldown_until TEXT, rate_limited_until TEXT, backoff_level INTEGER NOT NULL DEFAULT 0,
  last_error TEXT, error_code TEXT, generation TEXT NOT NULL DEFAULT '', last_used_at TEXT, consecutive_use_count INTEGER NOT NULL DEFAULT 0,
  updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE IF NOT EXISTS provider_runtime (
  provider_node_id TEXT PRIMARY KEY REFERENCES provider_nodes(id) ON DELETE CASCADE,
  status TEXT NOT NULL DEFAULT 'active', consecutive_failures INTEGER NOT NULL DEFAULT 0,
  cooldown_until TEXT, last_error TEXT, error_code TEXT, generation TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE IF NOT EXISTS model_availability (
  connection_id TEXT NOT NULL REFERENCES connections(id) ON DELETE CASCADE,
  model_ref TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'available',
  blocked_until TEXT, reason TEXT, consecutive_failures INTEGER NOT NULL DEFAULT 0,
  backoff_level INTEGER NOT NULL DEFAULT 0, last_error TEXT, error_code TEXT, generation TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY(connection_id, model_ref)
);
CREATE INDEX IF NOT EXISTS idx_model_availability_until ON model_availability(blocked_until);
CREATE TABLE IF NOT EXISTS operation_runtime (
  connection_id TEXT NOT NULL REFERENCES connections(id) ON DELETE CASCADE,
  model_ref TEXT NOT NULL, operation_id TEXT NOT NULL, operation_version INTEGER NOT NULL CHECK(operation_version>0),
  status TEXT NOT NULL, failures INTEGER NOT NULL, successes INTEGER NOT NULL,
  blocked_until TEXT NOT NULL, last_error TEXT NOT NULL, cause TEXT NOT NULL,
  evidence TEXT NOT NULL, confidence REAL NOT NULL, generation TEXT NOT NULL,
  last_attempt TEXT NOT NULL, last_success TEXT NOT NULL, observed_at_ns INTEGER NOT NULL,
  PRIMARY KEY(connection_id,model_ref,operation_id,operation_version)
);
CREATE TABLE IF NOT EXISTS auth_runtime (
  scope TEXT NOT NULL, provider_node_id TEXT NOT NULL REFERENCES provider_nodes(id) ON DELETE CASCADE, connection_id TEXT NOT NULL, model_ref TEXT NOT NULL,
  route_id TEXT NOT NULL, operation_id TEXT NOT NULL, operation_version INTEGER NOT NULL,
  generation TEXT NOT NULL, credential_revision TEXT NOT NULL, status TEXT NOT NULL, failures INTEGER NOT NULL, successes INTEGER NOT NULL,
  blocked_until TEXT NOT NULL, last_error TEXT NOT NULL, cause TEXT NOT NULL, evidence TEXT NOT NULL,
  confidence REAL NOT NULL, last_attempt TEXT NOT NULL, last_success TEXT NOT NULL, observed_at_ns INTEGER NOT NULL,
  PRIMARY KEY(scope,provider_node_id,connection_id,route_id,model_ref,operation_id,operation_version)
);
CREATE INDEX IF NOT EXISTS idx_auth_runtime_connection ON auth_runtime(connection_id);
CREATE TRIGGER IF NOT EXISTS auth_runtime_connection_delete
AFTER DELETE ON connections BEGIN
  DELETE FROM auth_runtime WHERE connection_id=OLD.id;
END;
CREATE TABLE IF NOT EXISTS connection_model_catalog (
  connection_id TEXT NOT NULL REFERENCES connections(id) ON DELETE CASCADE,
  provider_node_id TEXT NOT NULL REFERENCES provider_nodes(id) ON DELETE CASCADE,
  external_model_id TEXT NOT NULL,
  status TEXT NOT NULL CHECK(status IN ('available','not_listed')),
  source TEXT NOT NULL,
  observed_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY(connection_id,external_model_id)
);
CREATE INDEX IF NOT EXISTS idx_connection_model_catalog_provider ON connection_model_catalog(provider_node_id,external_model_id,status);
CREATE TABLE IF NOT EXISTS connection_model_execution (
  connection_id TEXT NOT NULL REFERENCES connections(id) ON DELETE CASCADE,
  external_model_id TEXT NOT NULL,
  provider_node_id TEXT NOT NULL REFERENCES provider_nodes(id) ON DELETE CASCADE,
  scope_fingerprint TEXT NOT NULL,
  definition_fingerprint TEXT NOT NULL,
  values_json TEXT NOT NULL,
  PRIMARY KEY(connection_id,external_model_id)
);
CREATE TABLE IF NOT EXISTS provider_extensions (
  connection_id TEXT NOT NULL REFERENCES connections(id) ON DELETE CASCADE,
  namespace TEXT NOT NULL, data_json TEXT NOT NULL DEFAULT '{}',
  updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY(connection_id, namespace)
);
CREATE TABLE IF NOT EXISTS provider_sessions (
  connection_id TEXT NOT NULL REFERENCES connections(id) ON DELETE CASCADE,
  namespace TEXT NOT NULL, session_key TEXT NOT NULL, state_json TEXT NOT NULL DEFAULT '{}',
  expires_at TEXT, last_used_at TEXT, updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY(connection_id, namespace, session_key)
);
CREATE INDEX IF NOT EXISTS idx_provider_sessions_expiry ON provider_sessions(expires_at);
CREATE TABLE IF NOT EXISTS transform_bindings (
  id TEXT PRIMARY KEY,
  transform_kind TEXT NOT NULL,
  transform_id TEXT NOT NULL,
  contract_version INTEGER NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 0,
  scope_kind TEXT NOT NULL,
  scope_id TEXT NOT NULL DEFAULT '',
  ordering INTEGER NOT NULL DEFAULT 0,
  failure_mode TEXT NOT NULL DEFAULT 'fail_closed',
  options_json TEXT NOT NULL DEFAULT 'null',
  updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_transform_bindings_ref ON transform_bindings(transform_kind,transform_id,contract_version,enabled);
CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value_json TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS provider_definitions (
  id TEXT NOT NULL, contract_version INTEGER NOT NULL,
  definition_json TEXT NOT NULL, updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY(id,contract_version)
);
-- Typed model graph: discovered routes, physical identities and role combos.
CREATE TABLE IF NOT EXISTS physical_models (
  name TEXT PRIMARY KEY, identity_json TEXT NOT NULL DEFAULT '{}', reasoning_json TEXT NOT NULL DEFAULT '{}', loss_policy_json TEXT NOT NULL DEFAULT '{}', allow_compatible_sources INTEGER NOT NULL DEFAULT 0, allow_dynamic_sources INTEGER NOT NULL DEFAULT 0, policy_json TEXT NOT NULL DEFAULT '{"ref":{"kind":"strategy","id":"ordered-fallback","contractVersion":1},"config":{}}',
  capabilities_json TEXT NOT NULL DEFAULT '{}', limits_json TEXT NOT NULL DEFAULT '{}', discoverable INTEGER NOT NULL DEFAULT 0,
  enabled INTEGER NOT NULL DEFAULT 1, updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE IF NOT EXISTS physical_model_sources (
  physical_name TEXT NOT NULL REFERENCES physical_models(name) ON DELETE CASCADE,
  position INTEGER NOT NULL, route_id TEXT NOT NULL REFERENCES model_catalog(id) ON DELETE RESTRICT,
  fidelity TEXT NOT NULL DEFAULT 'unknown', evidence_json TEXT NOT NULL DEFAULT '[]',
  PRIMARY KEY (physical_name, position), UNIQUE (physical_name, route_id)
);
CREATE INDEX IF NOT EXISTS idx_physical_sources_route ON physical_model_sources(route_id);
CREATE TABLE IF NOT EXISTS combo_models (
  name TEXT PRIMARY KEY, reasoning_json TEXT NOT NULL DEFAULT '{}', loss_policy_json TEXT NOT NULL DEFAULT '{}', strategy_json TEXT NOT NULL DEFAULT '{"ref":{"kind":"strategy","id":"ordered-fallback","contractVersion":1},"config":{}}',
  discoverable INTEGER NOT NULL DEFAULT 0, enabled INTEGER NOT NULL DEFAULT 1,
  updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE IF NOT EXISTS combo_model_members (
  combo_name TEXT NOT NULL REFERENCES combo_models(name) ON DELETE CASCADE,
  position INTEGER NOT NULL, ref_kind TEXT NOT NULL CHECK(ref_kind IN ('physical','combo')),
  ref_id TEXT NOT NULL, options_json TEXT NOT NULL DEFAULT '{}',
  PRIMARY KEY (combo_name, position)
);
CREATE INDEX IF NOT EXISTS idx_combo_members_reference ON combo_model_members(ref_kind, ref_id);
`)
	if err != nil {
		return err
	}
	if err := s.migrateUsageSchema(); err != nil {
		return err
	}
	if err := s.migrateAccessSchema(); err != nil {
		return err
	}
	if err := s.migrateRankingSchema(); err != nil {
		return err
	}
	if err := s.migrateCustomModelAssignments(); err != nil {
		return err
	}
	if err := s.migrateModelGraphIDs(); err != nil {
		return err
	}
	// Additive migration for databases created before prefix became a first-class field.
	_, _ = s.DB.Exec(`ALTER TABLE provider_nodes ADD COLUMN prefix TEXT NOT NULL DEFAULT ''`)
	_, _ = s.DB.Exec(`ALTER TABLE provider_nodes ADD COLUMN definition_id TEXT NOT NULL DEFAULT ''`)
	_, _ = s.DB.Exec(`ALTER TABLE provider_nodes ADD COLUMN definition_contract_version INTEGER NOT NULL DEFAULT 1`)
	_, _ = s.DB.Exec(`ALTER TABLE connections ADD COLUMN email TEXT NOT NULL DEFAULT ''`)
	_, _ = s.DB.Exec(`ALTER TABLE connection_runtime ADD COLUMN generation TEXT NOT NULL DEFAULT ''`)
	_, _ = s.DB.Exec(`ALTER TABLE provider_runtime ADD COLUMN generation TEXT NOT NULL DEFAULT ''`)
	_, _ = s.DB.Exec(`ALTER TABLE model_availability ADD COLUMN generation TEXT NOT NULL DEFAULT ''`)
	_, _ = s.DB.Exec(`ALTER TABLE quota_snapshots ADD COLUMN generation TEXT NOT NULL DEFAULT ''`)
	_, _ = s.DB.Exec(`ALTER TABLE quota_snapshots ADD COLUMN authority INTEGER NOT NULL DEFAULT 0`)
	_, _ = s.DB.Exec(`ALTER TABLE quota_snapshots ADD COLUMN observed_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP`)
	_, _ = s.DB.Exec(`ALTER TABLE quota_snapshots ADD COLUMN observed_at_ns INTEGER NOT NULL DEFAULT 0`)
	_, _ = s.DB.Exec(`ALTER TABLE transform_bindings ADD COLUMN failure_mode TEXT NOT NULL DEFAULT 'fail_closed'`)
	_, _ = s.DB.Exec(`ALTER TABLE model_catalog ADD COLUMN limits_json TEXT NOT NULL DEFAULT '{}'`)
	_, _ = s.DB.Exec(`ALTER TABLE physical_models ADD COLUMN limits_json TEXT NOT NULL DEFAULT '{}'`)
	_, _ = s.DB.Exec(`ALTER TABLE physical_models ADD COLUMN identity_json TEXT NOT NULL DEFAULT '{}'`)
	_, _ = s.DB.Exec(`ALTER TABLE physical_model_sources ADD COLUMN fidelity TEXT NOT NULL DEFAULT 'unknown'`)
	_, _ = s.DB.Exec(`ALTER TABLE physical_model_sources ADD COLUMN evidence_json TEXT NOT NULL DEFAULT '[]'`)
	_, _ = s.DB.Exec(`ALTER TABLE physical_models ADD COLUMN reasoning_json TEXT NOT NULL DEFAULT '{}'`)
	_, _ = s.DB.Exec(`ALTER TABLE combo_models ADD COLUMN reasoning_json TEXT NOT NULL DEFAULT '{}'`)
	_, _ = s.DB.Exec(`ALTER TABLE physical_models ADD COLUMN loss_policy_json TEXT NOT NULL DEFAULT '{}'`)
	_, _ = s.DB.Exec(`ALTER TABLE combo_models ADD COLUMN loss_policy_json TEXT NOT NULL DEFAULT '{}'`)
	_, _ = s.DB.Exec(`ALTER TABLE physical_models ADD COLUMN allow_compatible_sources INTEGER NOT NULL DEFAULT 0`)
	_, _ = s.DB.Exec(`ALTER TABLE physical_models ADD COLUMN allow_dynamic_sources INTEGER NOT NULL DEFAULT 0`)
	_, _ = s.DB.Exec(`UPDATE provider_nodes SET definition_id=CASE protocol WHEN 'openai_chat' THEN 'openai-compatible-chat' WHEN 'chat' THEN 'openai-compatible-chat' WHEN 'openai_responses' THEN 'openai-compatible-responses' WHEN 'responses' THEN 'openai-compatible-responses' WHEN 'anthropic' THEN 'anthropic-messages' ELSE definition_id END WHERE definition_id=''`)
	return err
}

// migrateModelGraphIDs assigns permanent typed IDs to existing Physical and
// Combo records and converts graph edges in one transaction. Names remain
// display/public names; model_catalog route IDs are a separate namespace.
func (s *Store) migrateModelGraphIDs() error {
	for _, item := range []struct{ table, column string }{{"physical_models", "id"}, {"combo_models", "id"}} {
		var exists int
		err := s.DB.QueryRow(`SELECT count(*) FROM pragma_table_info(?) WHERE name=?`, item.table, item.column).Scan(&exists)
		if err != nil {
			return err
		}
		if exists == 0 {
			if _, err := s.DB.Exec(`ALTER TABLE ` + item.table + ` ADD COLUMN id TEXT NOT NULL DEFAULT ''`); err != nil {
				return err
			}
		}
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, item := range []struct{ table, prefix string }{{"physical_models", "phy_"}, {"combo_models", "cmb_"}} {
		rows, err := tx.Query(`SELECT name FROM ` + item.table + ` WHERE id='' OR id IS NULL`)
		if err != nil {
			return err
		}
		var names []string
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				rows.Close()
				return err
			}
			names = append(names, name)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, name := range names {
			id := string(modelgraph.NewPhysicalID())
			if item.prefix == "cmb_" {
				id = string(modelgraph.NewComboID())
			}
			if _, err := tx.Exec(`UPDATE `+item.table+` SET id=? WHERE name=? AND (id='' OR id IS NULL)`, id, name); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(`UPDATE combo_model_members SET ref_id=(SELECT id FROM physical_models WHERE name=ref_id) WHERE ref_kind='physical' AND EXISTS(SELECT 1 FROM physical_models WHERE name=ref_id)`); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE combo_model_members SET ref_id=(SELECT id FROM combo_models WHERE name=ref_id) WHERE ref_kind='combo' AND EXISTS(SELECT 1 FROM combo_models WHERE name=ref_id)`); err != nil {
		return err
	}
	var dangling int
	if err := tx.QueryRow(`SELECT count(*) FROM combo_model_members m WHERE (m.ref_kind='physical' AND NOT EXISTS(SELECT 1 FROM physical_models p WHERE p.id=m.ref_id)) OR (m.ref_kind='combo' AND NOT EXISTS(SELECT 1 FROM combo_models c WHERE c.id=m.ref_id))`).Scan(&dangling); err != nil {
		return err
	}
	if dangling != 0 {
		return fmt.Errorf("model graph migration found %d unresolved combo references", dangling)
	}
	if _, err := tx.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_physical_models_id ON physical_models(id)`); err != nil {
		return err
	}
	if _, err := tx.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_combo_models_id ON combo_models(id)`); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) migrateCustomModelAssignments() error {
	var exists bool
	if err := s.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='custom_model_connections')`).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return nil
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT OR IGNORE INTO model_connection_assignments(model_id,connection_id,source) SELECT model_id,connection_id,'user_assignment' FROM custom_model_connections`); err != nil {
		return err
	}
	if _, err := tx.Exec(`DROP TABLE custom_model_connections`); err != nil {
		return err
	}
	return tx.Commit()
}

type ProviderNode struct {
	ID                        string `json:"id"`
	Name                      string `json:"name"`
	BaseURL                   string `json:"baseUrl"`
	Protocol                  string `json:"protocol"`
	DefinitionID              string `json:"definitionId"`
	Prefix                    string `json:"prefix"`
	ModelsPath                string `json:"modelsPath"`
	AuthMode                  string `json:"authMode"`
	DefinitionContractVersion uint64 `json:"definitionContractVersion"`
	Enabled                   bool   `json:"enabled"`
}

func (n ProviderNode) DefinitionRef() extensions.Ref {
	return extensions.Ref{Kind: "provider-definition", ID: n.DefinitionID, ContractVersion: n.DefinitionContractVersion}
}

type ConnectionRecord struct {
	ID             string `json:"id"`
	ProviderNodeID string `json:"providerNodeId"`
	Name           string `json:"name"`
	Email          string `json:"email"`
	CredentialType string `json:"credentialType"`
	Priority       int    `json:"priority"`
	Enabled        bool   `json:"enabled"`
	// Billing is what the owner declared about how the account pays.
	Billing access.Billing `json:"billing,omitempty"`
}

type CreateConnectionInput struct {
	ProviderNodeID string `json:"providerNodeId,omitempty"`
	Name           string `json:"name,omitempty"`
	CredentialType string `json:"credentialType,omitempty"`
	Secret         string `json:"secret,omitempty"`
	// Priority is nil when the caller did not choose one; 0 is a real choice.
	Priority *int `json:"priority,omitempty"`
	// Billing declares how the account pays; "auto" withdraws a declaration.
	Billing string `json:"billing,omitempty"`
}

type UpdateConnectionInput struct {
	ID             string `json:"id,omitempty"`
	Name           string `json:"name,omitempty"`
	CredentialType string `json:"credentialType,omitempty"`
	Secret         string `json:"secret,omitempty"`
	// Priority is nil when the caller did not choose one; 0 is a real choice.
	Priority *int  `json:"priority,omitempty"`
	Enabled  *bool `json:"enabled,omitempty"`
	// Billing declares how the account pays; "auto" withdraws a declaration.
	Billing string `json:"billing,omitempty"`
}

func (s *Store) ProviderNodes() ([]ProviderNode, error) {
	rows, err := s.DB.Query(`SELECT id,name,base_url,protocol,definition_id,definition_contract_version,prefix,models_path,auth_mode,enabled FROM provider_nodes ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []ProviderNode
	for rows.Next() {
		var n ProviderNode
		var enabled int
		if err := rows.Scan(&n.ID, &n.Name, &n.BaseURL, &n.Protocol, &n.DefinitionID, &n.DefinitionContractVersion, &n.Prefix, &n.ModelsPath, &n.AuthMode, &enabled); err != nil {
			return nil, err
		}
		n.Enabled = enabled == 1
		result = append(result, n)
	}
	return result, rows.Err()
}

func (s *Store) ProviderNode(id string) (ProviderNode, error) {
	row := s.DB.QueryRow(`SELECT id,name,base_url,protocol,definition_id,definition_contract_version,prefix,models_path,auth_mode,enabled FROM provider_nodes WHERE id=?`, id)
	var n ProviderNode
	var enabled int
	if err := row.Scan(&n.ID, &n.Name, &n.BaseURL, &n.Protocol, &n.DefinitionID, &n.DefinitionContractVersion, &n.Prefix, &n.ModelsPath, &n.AuthMode, &enabled); err != nil {
		return n, err
	}
	n.Enabled = enabled == 1
	return n, nil
}

// ProviderNodeByConnection resolves the owning provider without returning the
// connection's secret material.
func (s *Store) ProviderNodeByConnection(connectionID string) (ProviderNode, error) {
	var nodeID string
	if err := s.DB.QueryRow(`SELECT provider_node_id FROM connections WHERE id=?`, connectionID).Scan(&nodeID); err != nil {
		return ProviderNode{}, err
	}
	return s.ProviderNode(nodeID)
}

func (s *Store) DeleteProviderNode(id string) error {
	if id == "" {
		return fmt.Errorf("provider node ID is required")
	}
	ctx := context.Background()
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := removeProviderNetworkAssignmentsInTx(ctx, tx, id); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM provider_nodes WHERE id=?`, id)
	if err != nil {
		return err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return notFoundf("provider node %q not found", id)
	}
	return tx.Commit()
}

func (s *Store) Connections(nodeID string) ([]ConnectionRecord, error) {
	return connectionsForNode(s.DB, nodeID)
}

// ConnectionsWithoutSecret returns the connections of one credential type that
// still await their first credential.
func (s *Store) ConnectionsWithoutSecret(credentialType string) (map[string]bool, error) {
	rows, err := s.DB.Query(`SELECT id FROM connections WHERE credential_type=? AND COALESCE(secret_ref,'')=''`, credentialType)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		result[id] = true
	}
	return result, rows.Err()
}

func connectionsForNode(db physicalModelReader, nodeID string) ([]ConnectionRecord, error) {
	query := `SELECT id,provider_node_id,name,email,credential_type,priority,billing,enabled FROM connections ORDER BY provider_node_id,priority,id`
	args := []any{}
	if nodeID != "" {
		query = `SELECT id,provider_node_id,name,email,credential_type,priority,billing,enabled FROM connections WHERE provider_node_id=? ORDER BY priority,id`
		args = append(args, nodeID)
	}
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []ConnectionRecord
	for rows.Next() {
		var item ConnectionRecord
		var enabled int
		if err := rows.Scan(&item.ID, &item.ProviderNodeID, &item.Name, &item.Email, &item.CredentialType, &item.Priority, &item.Billing, &enabled); err != nil {
			return nil, err
		}
		item.Enabled = enabled == 1
		result = append(result, item)
	}
	return result, rows.Err()
}

// defaultConnectionPriority matches the column default. Lower is tried first.
const defaultConnectionPriority = 100

var errNegativePriority = errors.New("priority must be 0 or higher")

func (s *Store) CreateConnection(input CreateConnectionInput) (ConnectionRecord, error) {
	if input.ProviderNodeID == "" || input.Name == "" || input.CredentialType == "" {
		return ConnectionRecord{}, fmt.Errorf("provider node ID, name and credential type are required")
	}
	if _, err := s.ProviderNode(input.ProviderNodeID); err != nil {
		return ConnectionRecord{}, fmt.Errorf("provider node: %w", err)
	}
	priority := defaultConnectionPriority
	if input.Priority != nil {
		priority = *input.Priority
	}
	if priority < 0 {
		return ConnectionRecord{}, errNegativePriority
	}
	billing, err := access.ParseBilling(input.Billing)
	if err != nil {
		return ConnectionRecord{}, err
	}
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return ConnectionRecord{}, err
	}
	item := ConnectionRecord{ID: "conn_" + fmt.Sprintf("%x", buf), ProviderNodeID: input.ProviderNodeID, Name: input.Name, CredentialType: input.CredentialType, Priority: priority, Billing: billing, Enabled: true}
	_, err = s.DB.Exec(`INSERT INTO connections(id,provider_node_id,name,email,credential_type,secret_ref,priority,billing,enabled) VALUES(?,?,?,?,?,?,?,?,1)`, item.ID, item.ProviderNodeID, item.Name, item.Email, item.CredentialType, input.Secret, item.Priority, item.Billing)
	return item, err
}

func (s *Store) DeleteConnection(id string) error {
	if id == "" {
		return fmt.Errorf("connection ID is required")
	}
	ctx := context.Background()
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `DELETE FROM connections WHERE id=?`, id)
	if err != nil {
		return err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return notFoundf("connection %q not found", id)
	}
	if err := RemoveConnectionNetworkAssignmentInTx(ctx, tx, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) UpdateConnection(input UpdateConnectionInput) (ConnectionRecord, error) {
	rows, err := s.Connections("")
	if err != nil {
		return ConnectionRecord{}, err
	}
	var current ConnectionRecord
	for _, item := range rows {
		if item.ID == input.ID {
			current = item
			break
		}
	}
	if current.ID == "" {
		return ConnectionRecord{}, notFoundf("connection %q not found", input.ID)
	}
	if input.Name != "" {
		current.Name = input.Name
	}
	credentialTypeChanged := input.CredentialType != "" && input.CredentialType != current.CredentialType
	if input.CredentialType != "" {
		current.CredentialType = input.CredentialType
	}
	if input.Priority != nil {
		if *input.Priority < 0 {
			return ConnectionRecord{}, errNegativePriority
		}
		current.Priority = *input.Priority
	}
	if input.Enabled != nil {
		current.Enabled = *input.Enabled
	}
	if input.Billing != "" {
		if current.Billing, err = access.ParseBilling(input.Billing); err != nil {
			return ConnectionRecord{}, err
		}
	}
	query := `UPDATE connections SET name=?,credential_type=?,priority=?,billing=?,enabled=?,updated_at=CURRENT_TIMESTAMP`
	args := []any{current.Name, current.CredentialType, current.Priority, current.Billing, boolInt(current.Enabled)}
	if input.Secret != "" || credentialTypeChanged {
		query += `,secret_ref=?`
		args = append(args, input.Secret)
	}
	query += ` WHERE id=?`
	args = append(args, current.ID)
	if _, err := s.DB.Exec(query, args...); err != nil {
		return ConnectionRecord{}, err
	}
	return current, nil
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

type ConnectionRuntime struct {
	ConnectionID, Status, CooldownUntil, RateLimitedUntil  string
	Generation                                             string `json:"-"`
	ConsecutiveFailures, BackoffLevel, ConsecutiveUseCount int
	LastError, ErrorCode, LastUsedAt                       string
}

type ProviderRuntime struct {
	ProviderNodeID, Status, CooldownUntil string
	Generation                            string `json:"-"`
	ConsecutiveFailures                   int
	LastError, ErrorCode                  string
}

func (s *Store) ProviderRuntimes() ([]ProviderRuntime, error) {
	rows, err := s.DB.Query(`SELECT provider_node_id,status,consecutive_failures,COALESCE(cooldown_until,''),COALESCE(last_error,''),COALESCE(error_code,''),generation FROM provider_runtime`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []ProviderRuntime
	for rows.Next() {
		var item ProviderRuntime
		if err := rows.Scan(&item.ProviderNodeID, &item.Status, &item.ConsecutiveFailures, &item.CooldownUntil, &item.LastError, &item.ErrorCode, &item.Generation); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (s *Store) SaveProviderRuntime(item ProviderRuntime) error {
	if item.ProviderNodeID == "" {
		return fmt.Errorf("provider node ID is required")
	}
	if item.Status == "" {
		item.Status = "active"
	}
	_, err := s.DB.Exec(`INSERT INTO provider_runtime(provider_node_id,status,consecutive_failures,cooldown_until,last_error,error_code,generation,updated_at) VALUES(?,?,?,?,?,?,?,CURRENT_TIMESTAMP) ON CONFLICT(provider_node_id) DO UPDATE SET status=excluded.status,consecutive_failures=excluded.consecutive_failures,cooldown_until=excluded.cooldown_until,last_error=excluded.last_error,error_code=excluded.error_code,generation=excluded.generation,updated_at=CURRENT_TIMESTAMP`, item.ProviderNodeID, item.Status, item.ConsecutiveFailures, nullable(item.CooldownUntil), nullable(item.LastError), nullable(item.ErrorCode), item.Generation)
	return err
}

func (s *Store) ConnectionRuntimes() ([]ConnectionRuntime, error) {
	rows, err := s.DB.Query(`SELECT connection_id,status,consecutive_failures,cooldown_until,rate_limited_until,backoff_level,last_error,error_code,generation,last_used_at,consecutive_use_count FROM connection_runtime`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []ConnectionRuntime
	for rows.Next() {
		var item ConnectionRuntime
		var cooldown, limited, lastError, errorCode, lastUsed sql.NullString
		if err := rows.Scan(&item.ConnectionID, &item.Status, &item.ConsecutiveFailures, &cooldown, &limited, &item.BackoffLevel, &lastError, &errorCode, &item.Generation, &lastUsed, &item.ConsecutiveUseCount); err != nil {
			return nil, err
		}
		item.CooldownUntil, item.RateLimitedUntil, item.LastError, item.ErrorCode, item.LastUsedAt = nullString(cooldown), nullString(limited), nullString(lastError), nullString(errorCode), nullString(lastUsed)
		result = append(result, item)
	}
	return result, rows.Err()
}

type ModelAvailability struct {
	ConnectionID, ModelRef, Status, BlockedUntil, Reason string
	Generation                                           string `json:"-"`
	ConsecutiveFailures, BackoffLevel                    int
	LastError, ErrorCode                                 string
}

func (s *Store) ModelAvailabilities() ([]ModelAvailability, error) {
	rows, err := s.DB.Query(`SELECT connection_id,model_ref,status,COALESCE(blocked_until,''),COALESCE(reason,''),consecutive_failures,backoff_level,COALESCE(last_error,''),COALESCE(error_code,''),generation FROM model_availability`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []ModelAvailability
	for rows.Next() {
		var item ModelAvailability
		if err := rows.Scan(&item.ConnectionID, &item.ModelRef, &item.Status, &item.BlockedUntil, &item.Reason, &item.ConsecutiveFailures, &item.BackoffLevel, &item.LastError, &item.ErrorCode, &item.Generation); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

type ConnectionModelEntitlement struct {
	ConnectionID, ProviderNodeID, ExternalModelID string
	Status, Source, ObservedAt                    string
}

const (
	EntitlementAvailable = "available"
	EntitlementNotListed = "not_listed"
	EntitlementUnknown   = "unknown"
)

// RecordConnectionModelSnapshot stores positive account evidence. Only a
// complete upstream snapshot is authoritative enough to mark previously known
// routes absent; incomplete pages can never revoke access evidence.
func (s *Store) RecordConnectionModelSnapshot(connectionID, providerNodeID string, externalIDs []string, complete bool, source string) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := recordConnectionModelSnapshotTx(tx, connectionID, providerNodeID, externalIDs, complete, source); err != nil {
		return err
	}
	return tx.Commit()
}

func recordConnectionModelSnapshotTx(tx *sql.Tx, connectionID, providerNodeID string, externalIDs []string, complete bool, source string) error {
	if connectionID == "" || providerNodeID == "" {
		return fmt.Errorf("connection ID and provider node ID are required")
	}
	if source == "" {
		source = "models_endpoint"
	}
	var actualNodeID string
	if err := tx.QueryRow(`SELECT provider_node_id FROM connections WHERE id=?`, connectionID).Scan(&actualNodeID); err != nil {
		return fmt.Errorf("load connection %q: %w", connectionID, err)
	}
	if actualNodeID != providerNodeID {
		return fmt.Errorf("connection %q does not belong to provider node %q", connectionID, providerNodeID)
	}
	seen := make(map[string]struct{}, len(externalIDs))
	for _, externalID := range externalIDs {
		if strings.TrimSpace(externalID) == "" {
			return fmt.Errorf("model snapshot contains an empty upstream ID")
		}
		seen[externalID] = struct{}{}
	}
	if complete {
		if _, err := tx.Exec(`UPDATE connection_model_catalog SET status=?,source=?,observed_at=CURRENT_TIMESTAMP WHERE connection_id=? AND provider_node_id=?`, EntitlementNotListed, source, connectionID, providerNodeID); err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT external_id FROM model_catalog WHERE provider_node_id=? AND kind='discovered' AND enabled=1`, providerNodeID)
		if err != nil {
			return err
		}
		var importedIDs []string
		for rows.Next() {
			var externalID string
			if err := rows.Scan(&externalID); err != nil {
				rows.Close()
				return err
			}
			importedIDs = append(importedIDs, externalID)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, externalID := range importedIDs {
			if _, present := seen[externalID]; present {
				continue
			}
			if _, err := tx.Exec(`INSERT INTO connection_model_catalog(connection_id,provider_node_id,external_model_id,status,source,observed_at) VALUES(?,?,?,?,?,CURRENT_TIMESTAMP) ON CONFLICT(connection_id,external_model_id) DO UPDATE SET status=excluded.status,source=excluded.source,observed_at=CURRENT_TIMESTAMP`, connectionID, providerNodeID, externalID, EntitlementNotListed, source); err != nil {
				return err
			}
		}
	}
	for externalID := range seen {
		if _, err := tx.Exec(`INSERT INTO connection_model_catalog(connection_id,provider_node_id,external_model_id,status,source,observed_at) VALUES(?,?,?,?,?,CURRENT_TIMESTAMP) ON CONFLICT(connection_id,external_model_id) DO UPDATE SET provider_node_id=excluded.provider_node_id,status=excluded.status,source=excluded.source,observed_at=CURRENT_TIMESTAMP`, connectionID, providerNodeID, externalID, EntitlementAvailable, source); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ConnectionModelEntitlements(providerNodeID string) ([]ConnectionModelEntitlement, error) {
	return connectionModelEntitlements(s.DB, providerNodeID)
}

func connectionModelEntitlements(db physicalModelReader, providerNodeID string) ([]ConnectionModelEntitlement, error) {
	query := `SELECT connection_id,provider_node_id,external_model_id,status,source,observed_at FROM connection_model_catalog`
	args := []any{}
	if providerNodeID != "" {
		query += ` WHERE provider_node_id=?`
		args = append(args, providerNodeID)
	}
	query += ` ORDER BY connection_id,external_model_id`
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []ConnectionModelEntitlement
	for rows.Next() {
		var item ConnectionModelEntitlement
		if err := rows.Scan(&item.ConnectionID, &item.ProviderNodeID, &item.ExternalModelID, &item.Status, &item.Source, &item.ObservedAt); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

// SetStaticCatalogAssignments replaces the explicit user selection for one
// connection. These assignments are routing intent, not observed entitlement.
func (s *Store) SetStaticCatalogAssignments(connectionID, providerNodeID string, routeIDs []string) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := setStaticCatalogAssignmentsTx(tx, connectionID, providerNodeID, routeIDs); err != nil {
		return err
	}
	return tx.Commit()
}

func setStaticCatalogAssignmentsTx(tx *sql.Tx, connectionID, providerNodeID string, routeIDs []string) error {
	if connectionID == "" || providerNodeID == "" {
		return fmt.Errorf("connection ID and provider node ID are required")
	}
	var actualNodeID string
	if err := tx.QueryRow(`SELECT provider_node_id FROM connections WHERE id=?`, connectionID).Scan(&actualNodeID); err != nil {
		return fmt.Errorf("load connection %q: %w", connectionID, err)
	}
	if actualNodeID != providerNodeID {
		return fmt.Errorf("connection %q does not belong to provider node %q", connectionID, providerNodeID)
	}
	seen := make(map[string]struct{}, len(routeIDs))
	for _, routeID := range routeIDs {
		if routeID == "" {
			return fmt.Errorf("static catalog route IDs must be non-empty")
		}
		if _, duplicate := seen[routeID]; duplicate {
			return fmt.Errorf("static catalog route %q was assigned more than once", routeID)
		}
		seen[routeID] = struct{}{}
	}
	if _, err := tx.Exec(`DELETE FROM model_connection_assignments WHERE connection_id=? AND source=? AND model_id IN (SELECT id FROM model_catalog WHERE provider_node_id=? AND kind='discovered')`, connectionID, ModelAssignmentStaticCatalog, providerNodeID); err != nil {
		return err
	}
	for _, routeID := range routeIDs {
		var exists int
		if err := tx.QueryRow(`SELECT count(*) FROM model_catalog WHERE id=? AND provider_node_id=? AND kind='discovered'`, routeID, providerNodeID).Scan(&exists); err != nil {
			return fmt.Errorf("static catalog route %q: %w", routeID, err)
		}
		if exists != 1 {
			return fmt.Errorf("static catalog route %q is not an imported discovered model for provider %q", routeID, providerNodeID)
		}
		if _, err := tx.Exec(`INSERT INTO model_connection_assignments(model_id,connection_id,source) VALUES(?,?,?)`, routeID, connectionID, ModelAssignmentStaticCatalog); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) StaticCatalogAssignedModels(connectionID, providerNodeID string) ([]string, error) {
	rows, err := s.DB.Query(`SELECT model.external_id FROM model_connection_assignments assignment JOIN model_catalog model ON model.id=assignment.model_id WHERE assignment.connection_id=? AND assignment.source=? AND model.provider_node_id=? AND model.kind='discovered' ORDER BY model.external_id`, connectionID, ModelAssignmentStaticCatalog, providerNodeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var models []string
	for rows.Next() {
		var modelID string
		if err := rows.Scan(&modelID); err != nil {
			return nil, err
		}
		models = append(models, modelID)
	}
	return models, rows.Err()
}

type ProviderExtension struct {
	ConnectionID, Namespace string
	Data                    map[string]any
}

type ProviderSession struct {
	ConnectionID, Namespace, SessionKey, ExpiresAt, LastUsedAt string
	State                                                      kernel.SessionState
}

func (s *Store) ConnectionRuntime(id string) (ConnectionRuntime, bool, error) {
	var item ConnectionRuntime
	var cooldown, limited, lastUsed, lastError, errorCode sql.NullString
	row := s.DB.QueryRow(`SELECT connection_id,status,consecutive_failures,cooldown_until,rate_limited_until,backoff_level,last_error,error_code,generation,last_used_at,consecutive_use_count FROM connection_runtime WHERE connection_id=?`, id)
	if err := row.Scan(&item.ConnectionID, &item.Status, &item.ConsecutiveFailures, &cooldown, &limited, &item.BackoffLevel, &lastError, &errorCode, &item.Generation, &lastUsed, &item.ConsecutiveUseCount); err != nil {
		if err == sql.ErrNoRows {
			return ConnectionRuntime{}, false, nil
		}
		return ConnectionRuntime{}, false, err
	}
	item.CooldownUntil, item.RateLimitedUntil, item.LastError, item.ErrorCode, item.LastUsedAt = nullString(cooldown), nullString(limited), nullString(lastError), nullString(errorCode), nullString(lastUsed)
	return item, true, nil
}

func (s *Store) SaveConnectionRuntime(item ConnectionRuntime) error {
	if item.ConnectionID == "" {
		return fmt.Errorf("connection ID is required")
	}
	if item.Status == "" {
		item.Status = "active"
	}
	_, err := s.DB.Exec(`INSERT INTO connection_runtime(connection_id,status,consecutive_failures,cooldown_until,rate_limited_until,backoff_level,last_error,error_code,generation,last_used_at,consecutive_use_count,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,CURRENT_TIMESTAMP) ON CONFLICT(connection_id) DO UPDATE SET status=excluded.status,consecutive_failures=excluded.consecutive_failures,cooldown_until=excluded.cooldown_until,rate_limited_until=excluded.rate_limited_until,backoff_level=excluded.backoff_level,last_error=excluded.last_error,error_code=excluded.error_code,generation=excluded.generation,last_used_at=excluded.last_used_at,consecutive_use_count=excluded.consecutive_use_count,updated_at=CURRENT_TIMESTAMP`, item.ConnectionID, item.Status, item.ConsecutiveFailures, nullable(item.CooldownUntil), nullable(item.RateLimitedUntil), item.BackoffLevel, nullable(item.LastError), nullable(item.ErrorCode), item.Generation, nullable(item.LastUsedAt), item.ConsecutiveUseCount)
	return err
}

func (s *Store) SaveModelAvailability(item ModelAvailability) error {
	if item.ConnectionID == "" || item.ModelRef == "" {
		return fmt.Errorf("connection ID and model reference are required")
	}
	if item.Status == "" {
		item.Status = "available"
	}
	_, err := s.DB.Exec(`INSERT INTO model_availability(connection_id,model_ref,status,blocked_until,reason,consecutive_failures,backoff_level,last_error,error_code,generation,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,CURRENT_TIMESTAMP) ON CONFLICT(connection_id,model_ref) DO UPDATE SET status=excluded.status,blocked_until=excluded.blocked_until,reason=excluded.reason,consecutive_failures=excluded.consecutive_failures,backoff_level=excluded.backoff_level,last_error=excluded.last_error,error_code=excluded.error_code,generation=excluded.generation,updated_at=CURRENT_TIMESTAMP`, item.ConnectionID, item.ModelRef, item.Status, nullable(item.BlockedUntil), nullable(item.Reason), item.ConsecutiveFailures, item.BackoffLevel, nullable(item.LastError), nullable(item.ErrorCode), item.Generation)
	return err
}

// ResetConnectionRoutingState clears health and quota observations tied to the
// previous connection configuration after explicit recovery.
func (s *Store) ResetConnectionRoutingState(connectionID string) error {
	if connectionID == "" {
		return fmt.Errorf("connection ID is required")
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := resetConnectionRoutingStateTx(tx, connectionID); err != nil {
		return err
	}
	return tx.Commit()
}

func resetConnectionRoutingStateTx(tx *sql.Tx, connectionID string) error {
	if _, err := tx.Exec(`DELETE FROM auth_runtime WHERE connection_id=?`, connectionID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM operation_runtime WHERE connection_id=?`, connectionID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM operation_quota_snapshots WHERE connection_id=?`, connectionID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE connection_runtime SET status='available',consecutive_failures=0,cooldown_until=NULL,rate_limited_until=NULL,backoff_level=0,last_error=NULL,error_code=NULL,generation='',updated_at=CURRENT_TIMESTAMP WHERE connection_id=?`, connectionID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE model_availability SET status='available',blocked_until=NULL,reason=NULL,consecutive_failures=0,backoff_level=0,last_error=NULL,error_code=NULL,generation='',updated_at=CURRENT_TIMESTAMP WHERE connection_id=?`, connectionID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM quota_snapshots WHERE connection_id=?`, connectionID); err != nil {
		return err
	}
	return nil
}

// ResetProviderRoutingState clears health and quota observations scoped to a
// provider and its connections/models after provider configuration changes.
func (s *Store) ResetProviderRoutingState(providerNodeID string) error {
	if providerNodeID == "" {
		return fmt.Errorf("provider node ID is required")
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM auth_runtime WHERE provider_node_id=?`, providerNodeID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM operation_runtime WHERE connection_id IN (SELECT id FROM connections WHERE provider_node_id=?)`, providerNodeID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM operation_quota_snapshots WHERE provider_node_id=?`, providerNodeID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE provider_runtime SET status='available',consecutive_failures=0,cooldown_until=NULL,last_error=NULL,error_code=NULL,generation='',updated_at=CURRENT_TIMESTAMP WHERE provider_node_id=?`, providerNodeID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE connection_runtime SET status='available',consecutive_failures=0,cooldown_until=NULL,rate_limited_until=NULL,backoff_level=0,last_error=NULL,error_code=NULL,generation='',updated_at=CURRENT_TIMESTAMP WHERE connection_id IN (SELECT id FROM connections WHERE provider_node_id=?)`, providerNodeID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE model_availability SET status='available',blocked_until=NULL,reason=NULL,consecutive_failures=0,backoff_level=0,last_error=NULL,error_code=NULL,generation='',updated_at=CURRENT_TIMESTAMP WHERE connection_id IN (SELECT id FROM connections WHERE provider_node_id=?)`, providerNodeID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM quota_snapshots WHERE provider_node_id=?`, providerNodeID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ClearInvalidModelHealth(connectionID string, modelIDs []string) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := clearInvalidModelHealthTx(tx, connectionID, modelIDs); err != nil {
		return err
	}
	return tx.Commit()
}

func clearInvalidModelHealthTx(tx *sql.Tx, connectionID string, modelIDs []string) error {
	if connectionID == "" {
		return fmt.Errorf("connection ID is required")
	}
	for _, modelID := range modelIDs {
		if modelID == "" {
			continue
		}
		if _, err := tx.Exec(`UPDATE model_availability SET status='available',blocked_until=NULL,reason=NULL,consecutive_failures=0,backoff_level=0,last_error=NULL,error_code=NULL,generation='',updated_at=CURRENT_TIMESTAMP WHERE connection_id=? AND model_ref=? AND status='invalid'`, connectionID, modelID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) SaveProviderExtension(item ProviderExtension) error {
	data, err := json.Marshal(item.Data)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(`INSERT INTO provider_extensions(connection_id,namespace,data_json,updated_at) VALUES(?,?,?,CURRENT_TIMESTAMP) ON CONFLICT(connection_id,namespace) DO UPDATE SET data_json=excluded.data_json,updated_at=CURRENT_TIMESTAMP`, item.ConnectionID, item.Namespace, string(data))
	return err
}

func (s *Store) SaveProviderSession(item ProviderSession) error {
	if item.ConnectionID == "" || item.SessionKey == "" {
		return fmt.Errorf("provider session connection and session key are required")
	}
	if err := kernel.ValidateSessionState(item.State); err != nil {
		return err
	}
	namespace, err := kernel.DecodeSessionStoreNamespace(item.Namespace)
	if err != nil {
		return fmt.Errorf("invalid provider session namespace")
	}
	if item.State.ExpiresAt.IsZero() {
		return fmt.Errorf("provider session expiry must be in the future")
	}
	if !item.State.ExpiresAt.After(time.Now()) {
		return kernel.ErrSessionStateSuperseded
	}
	item.ExpiresAt = item.State.ExpiresAt.UTC().Format(time.RFC3339Nano)
	ctx := context.Background()
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	binding, err := readCredentialBinding(ctx, tx, item.ConnectionID)
	if err != nil {
		if errors.Is(err, ErrCredentialBindingUnavailable) {
			return kernel.ErrSessionStateSuperseded
		}
		return err
	}
	if namespace.PrincipalGeneration != binding.OperationalGeneration() || namespace.DefinitionRef != binding.Owner.Definition {
		return kernel.ErrSessionStateSuperseded
	}
	var endpoint string
	if err := tx.QueryRowContext(ctx, `SELECT p.base_url FROM connections c JOIN provider_nodes p ON p.id=c.provider_node_id WHERE c.id=? AND c.enabled=1`, item.ConnectionID).Scan(&endpoint); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return kernel.ErrSessionStateSuperseded
		}
		return err
	}
	if endpoint != namespace.Endpoint {
		return kernel.ErrSessionStateSuperseded
	}
	state, err := json.Marshal(item.State)
	if err != nil {
		return err
	}
	if item.LastUsedAt == "" {
		item.LastUsedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO provider_sessions(connection_id,namespace,session_key,state_json,expires_at,last_used_at,updated_at) VALUES(?,?,?,?,?,?,CURRENT_TIMESTAMP) ON CONFLICT(connection_id,namespace,session_key) DO UPDATE SET state_json=excluded.state_json,expires_at=excluded.expires_at,last_used_at=excluded.last_used_at,updated_at=CURRENT_TIMESTAMP`, item.ConnectionID, item.Namespace, item.SessionKey, string(state), item.ExpiresAt, nullable(item.LastUsedAt)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ProviderSessions() ([]ProviderSession, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	rows, err := s.DB.Query(`SELECT connection_id,namespace,session_key,state_json,COALESCE(expires_at,''),COALESCE(last_used_at,'') FROM provider_sessions WHERE expires_at IS NULL OR expires_at>? ORDER BY updated_at DESC LIMIT 16384`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sessions []ProviderSession
	type rowKey struct{ connection, namespace, session string }
	var invalid []rowKey
	for rows.Next() {
		var item ProviderSession
		var state string
		if err := rows.Scan(&item.ConnectionID, &item.Namespace, &item.SessionKey, &state, &item.ExpiresAt, &item.LastUsedAt); err != nil {
			return nil, err
		}
		_, namespaceErr := kernel.DecodeSessionStoreNamespace(item.Namespace)
		stateErr := decodeSessionState(state, &item.State)
		if stateErr == nil {
			stateErr = kernel.ValidateSessionState(item.State)
		}
		if item.ExpiresAt != "" {
			item.State.ExpiresAt, err = time.Parse(time.RFC3339Nano, item.ExpiresAt)
		}
		if namespaceErr != nil || stateErr != nil || err != nil || item.State.ExpiresAt.IsZero() || !item.State.ExpiresAt.After(time.Now()) {
			invalid = append(invalid, rowKey{item.ConnectionID, item.Namespace, item.SessionKey})
			continue
		}
		sessions = append(sessions, item)
	}
	rowsErr := rows.Err()
	closeErr := rows.Close()
	if rowsErr != nil {
		return nil, rowsErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	valid := sessions[:0]
	for _, item := range sessions {
		namespace, _ := kernel.DecodeSessionStoreNamespace(item.Namespace)
		binding, bindingErr := readCredentialBinding(context.Background(), s.DB, item.ConnectionID)
		var endpoint string
		endpointErr := s.DB.QueryRow(`SELECT p.base_url FROM connections c JOIN provider_nodes p ON p.id=c.provider_node_id WHERE c.id=? AND c.enabled=1`, item.ConnectionID).Scan(&endpoint)
		if bindingErr != nil || endpointErr != nil || namespace.PrincipalGeneration != binding.OperationalGeneration() || namespace.DefinitionRef != binding.Owner.Definition || namespace.Endpoint != endpoint {
			invalid = append(invalid, rowKey{item.ConnectionID, item.Namespace, item.SessionKey})
			continue
		}
		valid = append(valid, item)
	}
	for _, stale := range invalid {
		if _, err := s.DB.Exec(`DELETE FROM provider_sessions WHERE connection_id=? AND namespace=? AND session_key=?`, stale.connection, stale.namespace, stale.session); err != nil {
			return nil, err
		}
	}
	return valid, nil
}

func decodeSessionState(raw string, target *kernel.SessionState) error {
	decoder := json.NewDecoder(bytes.NewBufferString(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		if err == nil {
			return fmt.Errorf("multiple JSON values")
		}
		return err
	}
	return nil
}

func (s *Store) PruneExpiredProviderSessions(now time.Time) (int64, error) {
	result, err := s.DB.Exec(`DELETE FROM provider_sessions WHERE expires_at IS NOT NULL AND expires_at<=?`, now.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func nullString(value sql.NullString) string {
	if value.Valid {
		return value.String
	}
	return ""
}

func nullable(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func (s *Store) Setting(key string) (string, bool, error) {
	var value string
	if err := s.DB.QueryRow(`SELECT value_json FROM settings WHERE key=?`, key).Scan(&value); err != nil {
		if err == sql.ErrNoRows {
			return "", false, nil
		}
		return "", false, err
	}
	return value, true, nil
}

func (s *Store) SetSetting(key, value string) error {
	if key == "" {
		return fmt.Errorf("setting key is required")
	}
	_, err := s.DB.Exec(`INSERT INTO settings(key,value_json) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json`, key, value)
	return err
}

const CompatibilityLossCeilingSetting = "compatibility.loss-ceiling"

func (s *Store) CompatibilityLossCeiling() (kernel.LossPolicyCeiling, bool, error) {
	value, exists, err := s.Setting(CompatibilityLossCeilingSetting)
	if err != nil || !exists {
		return kernel.LossPolicyCeiling{}, exists, err
	}
	var ceiling kernel.LossPolicyCeiling
	if err := json.Unmarshal([]byte(value), &ceiling); err != nil {
		return kernel.LossPolicyCeiling{}, true, fmt.Errorf("decode compatibility loss ceiling: %w", err)
	}
	if err := kernel.ValidateLossPolicyCeiling(ceiling); err != nil {
		return kernel.LossPolicyCeiling{}, true, fmt.Errorf("validate compatibility loss ceiling: %w", err)
	}
	return ceiling, !ceiling.IsEmpty(), nil
}

func (s *Store) SetCompatibilityLossCeiling(ceiling kernel.LossPolicyCeiling) error {
	if err := kernel.ValidateLossPolicyCeiling(ceiling); err != nil {
		return err
	}
	encoded, err := json.Marshal(ceiling)
	if err != nil {
		return fmt.Errorf("encode compatibility loss ceiling: %w", err)
	}
	if ceiling.IsEmpty() {
		_, err := s.DB.Exec(`DELETE FROM settings WHERE key=?`, CompatibilityLossCeilingSetting)
		return err
	}
	return s.SetSetting(CompatibilityLossCeilingSetting, string(encoded))
}

type CredentialOwner struct {
	ProviderNodeID string
	Definition     extensions.Ref
}

func (o CredentialOwner) Validate() error {
	if o.ProviderNodeID == "" || o.Definition.Kind != "provider-definition" || o.Definition.Validate() != nil {
		return fmt.Errorf("credential owner requires a provider node and exact definition contract")
	}
	return nil
}

func (o CredentialOwner) Matches(nodeID string, definition extensions.Ref) bool {
	return o.Validate() == nil && o.ProviderNodeID == nodeID && o.Definition == definition
}

type Credential struct {
	ID, Type, Secret    string
	Revision            string          `json:"-"`
	PrincipalGeneration string          `json:"-"`
	Owner               CredentialOwner `json:"-"`
}

func (c Credential) OperationalGeneration() string {
	return configGeneration(c.ID, c.Type, c.PrincipalGeneration)
}

func (s *Store) ConnectionCredential(nodeID string) (Credential, bool) {
	row := s.DB.QueryRow(`SELECT c.id,c.credential_type,c.secret_ref,r.revision,cp.revision,p.id,p.definition_id,p.definition_contract_version FROM connections c JOIN connection_credential_revisions r ON r.connection_id=c.id JOIN connection_principals cp ON cp.connection_id=c.id JOIN provider_nodes p ON p.id=c.provider_node_id WHERE c.provider_node_id=? AND c.enabled=1 ORDER BY c.priority,c.id LIMIT 1`, nodeID)
	return scanCredential(row)
}

func (s *Store) ConnectionCredentialByID(id string) (Credential, bool) {
	row := s.runtime.credentialByID.QueryRow(id)
	return scanCredential(row)
}

func scanCredential(row *sql.Row) (Credential, bool) {
	var c Credential
	if err := row.Scan(&c.ID, &c.Type, &c.Secret, &c.Revision, &c.PrincipalGeneration, &c.Owner.ProviderNodeID, &c.Owner.Definition.ID, &c.Owner.Definition.ContractVersion); err != nil {
		return Credential{}, false
	}
	c.Owner.Definition.Kind = "provider-definition"
	return c, true
}

func (s *Store) SaveQuotaSnapshot(snapshot quota.Snapshot) error {
	if err := snapshot.ValidateOperation(); err != nil {
		return err
	}
	if snapshot.ObservedAt.IsZero() {
		snapshot.ObservedAt = time.Now()
	}
	if snapshot.Remaining != nil && *snapshot.Remaining <= 0 && snapshot.ResetAt == nil && snapshot.LocalRetryAt == nil {
		snapshot.LocalRetryAt = quota.LocalRetryAtFor(snapshot.ObservedAt)
	}
	metadataJSON, err := json.Marshal(struct {
		RoutingEffect quota.RoutingEffect `json:"routingEffect,omitempty"`
		LocalRetryAt  *time.Time          `json:"localRetryAt,omitempty"`
	}{RoutingEffect: snapshot.RoutingEffect, LocalRetryAt: snapshot.LocalRetryAt})
	if err != nil {
		return err
	}
	if snapshot.Authority == quota.AuthorityUnknown {
		snapshot.Authority = quota.AuthorityFromSource(snapshot.Source)
		if snapshot.Authority == quota.AuthorityUnknown {
			snapshot.Authority = quota.AuthorityExplicit
		}
	}
	if snapshot.Source == "" {
		snapshot.Source = snapshot.Authority.String()
	}
	if snapshot.Constraint != nil {
		return s.saveSharedQuotaSnapshot(snapshot, metadataJSON)
	}
	observedAt := snapshot.ObservedAt.UTC()
	if snapshot.OperationRef.ID != "" {
		return s.saveOperationQuotaSnapshot(snapshot, metadataJSON)
	}
	_, err = s.DB.Exec(`INSERT INTO quota_snapshots(id,provider_node_id,connection_id,model_ref,window_name,generation,authority,observed_at,observed_at_ns,used,limit_value,remaining,reset_at,source,metadata_json,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,CURRENT_TIMESTAMP) ON CONFLICT(id) DO UPDATE SET generation=excluded.generation,authority=excluded.authority,observed_at=excluded.observed_at,observed_at_ns=excluded.observed_at_ns,used=excluded.used,limit_value=COALESCE(excluded.limit_value,quota_snapshots.limit_value),remaining=COALESCE(excluded.remaining,quota_snapshots.remaining),reset_at=CASE WHEN excluded.reset_at IS NOT NULL THEN excluded.reset_at WHEN excluded.remaining IS NULL THEN quota_snapshots.reset_at WHEN quota_snapshots.reset_at IS NOT NULL AND julianday(quota_snapshots.reset_at)>julianday(excluded.observed_at) THEN quota_snapshots.reset_at ELSE NULL END,source=excluded.source,metadata_json=CASE WHEN excluded.remaining IS NULL AND excluded.reset_at IS NULL AND json_type(excluded.metadata_json,'$.localRetryAt') IS NULL AND json_type(quota_snapshots.metadata_json,'$.localRetryAt') IS NOT NULL THEN json_set(excluded.metadata_json,'$.localRetryAt',json_extract(quota_snapshots.metadata_json,'$.localRetryAt')) ELSE excluded.metadata_json END,updated_at=CURRENT_TIMESTAMP WHERE excluded.observed_at_ns>quota_snapshots.observed_at_ns OR (excluded.observed_at_ns=quota_snapshots.observed_at_ns AND (excluded.authority>quota_snapshots.authority OR (excluded.authority=quota_snapshots.authority AND excluded.source>=quota_snapshots.source)))`, quotaID(snapshot), snapshot.ProviderNodeID, snapshot.ConnectionID, snapshot.ModelRef, snapshot.WindowName, snapshot.Generation, int(snapshot.Authority), observedAt.Format(time.RFC3339Nano), observedAt.UnixNano(), snapshot.Used, snapshot.Limit, snapshot.Remaining, timeString(snapshot.ResetAt), snapshot.Source, string(metadataJSON))
	return err
}

func (s *Store) QuotaSnapshots() ([]quota.Snapshot, error) {
	rows, err := s.DB.Query(`SELECT provider_node_id,COALESCE(connection_id,''),COALESCE(model_ref,''),window_name,generation,authority,observed_at_ns,used,limit_value,remaining,COALESCE(reset_at,''),source,metadata_json,'',0 FROM quota_snapshots
UNION ALL SELECT provider_node_id,connection_id,model_ref,window_name,generation,authority,observed_at_ns,used,limit_value,remaining,COALESCE(reset_at,''),source,metadata_json,operation_id,operation_version FROM operation_quota_snapshots`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []quota.Snapshot
	for rows.Next() {
		var p quota.Snapshot
		var authority int
		var observedAt int64
		var limit, remaining sql.NullFloat64
		var reset, source, metadata string
		if err := rows.Scan(&p.ProviderNodeID, &p.ConnectionID, &p.ModelRef, &p.WindowName, &p.Generation, &authority, &observedAt, &p.Used, &limit, &remaining, &reset, &source, &metadata, &p.OperationRef.ID, &p.OperationRef.ContractVersion); err != nil {
			return nil, err
		}
		if p.OperationRef.ID != "" {
			p.OperationRef.Kind = "operation"
		}
		var policy struct {
			RoutingEffect quota.RoutingEffect `json:"routingEffect,omitempty"`
			LocalRetryAt  *time.Time          `json:"localRetryAt,omitempty"`
		}
		if err := decodeJSON(metadata, &policy); err != nil {
			return nil, fmt.Errorf("quota snapshot %s metadata: %w", quotaID(p), err)
		}
		p.RoutingEffect = policy.RoutingEffect
		p.LocalRetryAt = policy.LocalRetryAt
		p.Authority = quota.EvidenceAuthority(authority)
		if observedAt > 0 {
			p.ObservedAt = time.Unix(0, observedAt).UTC()
		}
		if limit.Valid {
			v := limit.Float64
			p.Limit = &v
		}
		if remaining.Valid {
			v := remaining.Float64
			p.Remaining = &v
		}
		if reset != "" {
			if t, e := time.Parse(time.RFC3339, reset); e == nil {
				p.ResetAt = &t
			}
		}
		p.Source = source
		result = append(result, p)
	}
	rows.Close()
	shared, err := scanSharedQuotaRows(s)
	if err != nil {
		return nil, err
	}
	result = append(result, shared...)
	return result, rows.Err()
}

func quotaID(s quota.Snapshot) string {
	return s.ProviderNodeID + "|" + s.ConnectionID + "|" + s.ModelRef + "|" + s.WindowName
}
func timeString(value *time.Time) any {
	if value == nil {
		return nil
	}
	return value.UTC().Format(time.RFC3339)
}

type CreateProviderNodeInput struct {
	Name                      string `json:"name,omitempty"`
	Prefix                    string `json:"prefix,omitempty"`
	BaseURL                   string `json:"baseUrl,omitempty"`
	Protocol                  string `json:"protocol,omitempty"`
	DefinitionID              string `json:"definitionId,omitempty"`
	ModelsPath                string `json:"modelsPath,omitempty"`
	AuthMode                  string `json:"authMode,omitempty"`
	DefinitionContractVersion uint64 `json:"definitionContractVersion,omitempty"`
}

type UpdateProviderNodeInput struct {
	ID                        string `json:"id,omitempty"`
	Name                      string `json:"name,omitempty"`
	Prefix                    string `json:"prefix,omitempty"`
	BaseURL                   string `json:"baseUrl,omitempty"`
	Protocol                  string `json:"protocol,omitempty"`
	DefinitionID              string `json:"definitionId,omitempty"`
	ModelsPath                string `json:"modelsPath,omitempty"`
	AuthMode                  string `json:"authMode,omitempty"`
	DefinitionContractVersion uint64 `json:"definitionContractVersion,omitempty"`
}

func DefaultDefinitionForProtocol(protocol string) string {
	switch protocol {
	case "openai_responses", "responses":
		return "openai-compatible-responses"
	case "anthropic":
		return "anthropic-messages"
	case "gemini", "google_gemini":
		return "gemini"
	default:
		return "openai-compatible-chat"
	}
}

func (s *Store) CreateProviderNode(input CreateProviderNodeInput) (ProviderNode, error) {
	if input.Name == "" || input.Prefix == "" || input.BaseURL == "" || input.Protocol == "" {
		return ProviderNode{}, fmt.Errorf("name, prefix, base URL and protocol are required")
	}
	if input.ModelsPath == "" {
		input.ModelsPath = "/models"
	}
	if input.AuthMode == "" {
		input.AuthMode = "api_key"
	}
	if input.DefinitionID == "" {
		input.DefinitionID = DefaultDefinitionForProtocol(input.Protocol)
	}
	if input.DefinitionContractVersion == 0 {
		input.DefinitionContractVersion = 1
	}
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return ProviderNode{}, err
	}
	node := ProviderNode{ID: "node_" + fmt.Sprintf("%x", buf), Name: input.Name, Prefix: input.Prefix, BaseURL: input.BaseURL, Protocol: input.Protocol, DefinitionID: input.DefinitionID, DefinitionContractVersion: input.DefinitionContractVersion, ModelsPath: input.ModelsPath, AuthMode: input.AuthMode, Enabled: true}
	_, err := s.DB.Exec(`INSERT INTO provider_nodes(id,name,base_url,protocol,definition_id,definition_contract_version,prefix,models_path,auth_mode,enabled) VALUES(?,?,?,?,?,?,?,?,?,1)`, node.ID, node.Name, node.BaseURL, node.Protocol, node.DefinitionID, node.DefinitionContractVersion, node.Prefix, node.ModelsPath, node.AuthMode)
	return node, err
}

func (s *Store) UpdateProviderNode(input UpdateProviderNodeInput) (ProviderNode, error) {
	current, err := s.ProviderNode(input.ID)
	if err != nil {
		return ProviderNode{}, err
	}
	if input.Name != "" {
		current.Name = input.Name
	}
	if input.Prefix != "" {
		current.Prefix = input.Prefix
	}
	if input.BaseURL != "" {
		current.BaseURL = input.BaseURL
	}
	if input.Protocol != "" {
		current.Protocol = input.Protocol
	}
	if input.ModelsPath != "" {
		current.ModelsPath = input.ModelsPath
	}
	if input.AuthMode != "" {
		current.AuthMode = input.AuthMode
	}
	if input.DefinitionID != "" {
		current.DefinitionID = input.DefinitionID
		current.DefinitionContractVersion = input.DefinitionContractVersion
		if current.DefinitionContractVersion == 0 {
			current.DefinitionContractVersion = 1
		}
	} else if input.DefinitionContractVersion != 0 {
		current.DefinitionContractVersion = input.DefinitionContractVersion
	}
	_, err = s.DB.Exec(`UPDATE provider_nodes SET name=?,prefix=?,base_url=?,protocol=?,definition_id=?,definition_contract_version=?,models_path=?,auth_mode=?,updated_at=CURRENT_TIMESTAMP WHERE id=?`, current.Name, current.Prefix, current.BaseURL, current.Protocol, current.DefinitionID, current.DefinitionContractVersion, current.ModelsPath, current.AuthMode, current.ID)
	return current, err
}

type Model struct {
	ID                    string                      `json:"id"`
	NodeID                string                      `json:"nodeId"`
	Kind                  string                      `json:"kind"`
	ExternalID            string                      `json:"externalId"`
	DisplayName           string                      `json:"displayName"`
	Profile               kernel.CapabilityProfile    `json:"profile"`
	Limits                kernel.TokenLimits          `json:"limits"`
	ConnectionIDs         []string                    `json:"connectionIds,omitempty"`
	ConnectionAssignments []ModelConnectionAssignment `json:"connectionAssignments,omitempty"`
}

type ModelConnectionAssignment struct {
	ConnectionID string                `json:"connectionId"`
	Source       ModelAssignmentSource `json:"source"`
}

type ModelAssignmentSource string

const (
	ModelAssignmentUser          ModelAssignmentSource = "user_assignment"
	ModelAssignmentStaticCatalog ModelAssignmentSource = "static_model_catalog"
)

func (s *Store) Models() ([]Model, error) {
	rows, err := s.DB.Query(`SELECT id,COALESCE(provider_node_id,''),kind,external_id,display_name,capabilities_json,limits_json,overrides_json FROM model_catalog WHERE enabled=1 ORDER BY display_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Model
	for rows.Next() {
		var m Model
		var caps, limits, overrides string
		if err := rows.Scan(&m.ID, &m.NodeID, &m.Kind, &m.ExternalID, &m.DisplayName, &caps, &limits, &overrides); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(caps), &m.Profile)
		m.Profile = withCapabilityOverrides(m.Profile, overrides)
		_ = json.Unmarshal([]byte(limits), &m.Limits)
		result = append(result, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	connectionRows, err := s.DB.Query(`SELECT model_id,connection_id,source FROM model_connection_assignments ORDER BY model_id,connection_id`)
	if err != nil {
		return nil, err
	}
	defer connectionRows.Close()
	assignments := make(map[string][]string)
	connectionAssignments := make(map[string][]ModelConnectionAssignment)
	for connectionRows.Next() {
		var modelID, connectionID string
		var source ModelAssignmentSource
		if err := connectionRows.Scan(&modelID, &connectionID, &source); err != nil {
			return nil, err
		}
		assignments[modelID] = append(assignments[modelID], connectionID)
		connectionAssignments[modelID] = append(connectionAssignments[modelID], ModelConnectionAssignment{ConnectionID: connectionID, Source: source})
	}
	if err := connectionRows.Err(); err != nil {
		return nil, err
	}
	for index := range result {
		result[index].ConnectionIDs = assignments[result[index].ID]
		result[index].ConnectionAssignments = connectionAssignments[result[index].ID]
	}
	return result, nil
}

type RouteRecord struct {
	Priority                                                  int
	ID, NodeID, Prefix, ExternalModel, Protocol, DefinitionID string
	DefinitionContractVersion                                 uint64
	BaseURL, AuthMode, CredentialID, CredentialType           string
	ProviderGeneration                                        string                           `json:"-"`
	ConnectionGeneration                                      string                           `json:"-"`
	CredentialGeneration                                      string                           `json:"-"`
	ModelGeneration                                           string                           `json:"-"`
	ExecutionData                                             []extensions.ModelExecutionValue `json:"-"`
	ExecutionFingerprint                                      string                           `json:"-"`
	executionScope                                            string
	Profile                                                   kernel.CapabilityProfile
	Limits                                                    kernel.TokenLimits
	Enabled                                                   bool
}

func (r RouteRecord) DefinitionRef() extensions.Ref {
	return extensions.Ref{Kind: "provider-definition", ID: r.DefinitionID, ContractVersion: r.DefinitionContractVersion}
}

func (s *Store) Routes() ([]RouteRecord, error) {
	rows, err := s.DB.Query(`SELECT m.id,COALESCE(m.provider_node_id,''),COALESCE(n.prefix,''),COALESCE(n.protocol,''),COALESCE(n.definition_id,''),COALESCE(n.definition_contract_version,1),COALESCE(n.base_url,''),COALESCE(n.auth_mode,''),COALESCE(n.models_path,'/models'),m.external_id,m.enabled,
	COALESCE(c.id,''),COALESCE(c.credential_type,''),COALESCE(c.priority,100),COALESCE(cr.revision,''),COALESCE(cp.revision,''),COALESCE(m.capabilities_json,'{}'),COALESCE(m.limits_json,'{}'),COALESCE(m.overrides_json,'{}')
FROM model_catalog m LEFT JOIN provider_nodes n ON n.id=m.provider_node_id
LEFT JOIN connections c ON c.provider_node_id=m.provider_node_id AND c.enabled=1
LEFT JOIN connection_credential_revisions cr ON cr.connection_id=c.id
LEFT JOIN connection_principals cp ON cp.connection_id=c.id
LEFT JOIN connection_model_catalog e ON e.connection_id=c.id AND e.provider_node_id=m.provider_node_id AND e.external_model_id=m.external_id
LEFT JOIN model_connection_assignments assignment ON assignment.model_id=m.id AND assignment.connection_id=c.id
WHERE m.enabled=1 AND ((m.kind='custom' AND assignment.connection_id IS NOT NULL) OR (m.kind<>'custom' AND (e.status='available' OR (assignment.connection_id IS NOT NULL AND e.connection_id IS NULL)))) ORDER BY m.id,c.priority,c.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []RouteRecord
	for rows.Next() {
		var r RouteRecord
		var enabled int
		var capabilities, limits, overrides, modelsPath, credentialRevision, principalRevision string
		var modelID string
		if err := rows.Scan(&modelID, &r.NodeID, &r.Prefix, &r.Protocol, &r.DefinitionID, &r.DefinitionContractVersion, &r.BaseURL, &r.AuthMode, &modelsPath, &r.ExternalModel, &enabled, &r.CredentialID, &r.CredentialType, &r.Priority, &credentialRevision, &principalRevision, &capabilities, &limits, &overrides); err != nil {
			return nil, err
		}
		r.ID = modelID
		r.Enabled = enabled == 1
		_ = json.Unmarshal([]byte(capabilities), &r.Profile)
		r.Profile = withCapabilityOverrides(r.Profile, overrides)
		_ = json.Unmarshal([]byte(limits), &r.Limits)
		r.ProviderGeneration = configGeneration(r.NodeID, r.BaseURL, r.Protocol, r.DefinitionID, fmt.Sprint(r.DefinitionContractVersion), r.AuthMode, modelsPath)
		r.ConnectionGeneration = configGeneration(r.CredentialID, r.CredentialType, principalRevision)
		r.CredentialGeneration = credentialRevision
		r.ModelGeneration = configGeneration(modelID, r.ExternalModel, capabilities, limits)
		r.executionScope = modelExecutionScope(CredentialBinding{
			ID: r.CredentialID, Type: r.CredentialType, PrincipalGeneration: principalRevision,
			Owner: CredentialOwner{ProviderNodeID: r.NodeID, Definition: r.DefinitionRef()},
		}, ProviderNode{ID: r.NodeID, DefinitionID: r.DefinitionID, DefinitionContractVersion: r.DefinitionContractVersion, BaseURL: r.BaseURL, ModelsPath: modelsPath, Protocol: r.Protocol})
		if r.CredentialID != "" {
			r.ID = r.ID + "@" + r.CredentialID
		}
		result = append(result, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Release the route query before the batch data query, including when the
	// database pool has only one connection.
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := s.loadRouteModelExecution(result); err != nil {
		return nil, err
	}
	return result, nil
}

func configGeneration(parts ...string) string {
	hasher := sha256.New()
	for _, part := range parts {
		_, _ = hasher.Write([]byte(part))
		_, _ = hasher.Write([]byte{0})
	}
	return hex.EncodeToString(hasher.Sum(nil))
}

type UpsertCatalogModelInput struct {
	ID             string                   `json:"id"`
	ProviderNodeID string                   `json:"providerNodeId"`
	Kind           string                   `json:"kind"`
	ExternalID     string                   `json:"externalId"`
	DisplayName    string                   `json:"displayName"`
	Profile        kernel.CapabilityProfile `json:"profile"`
	Limits         kernel.TokenLimits       `json:"limits"`
	Overrides      map[string]any           `json:"overrides"`
	Raw            map[string]any           `json:"raw"`
	ConnectionIDs  []string                 `json:"connectionIds,omitempty"`
}

func (s *Store) UpsertCatalogModel(input UpsertCatalogModelInput) error {
	if input.ID == "" || input.DisplayName == "" {
		return fmt.Errorf("model ID and display name are required")
	}
	if input.Kind == "" {
		input.Kind = "custom"
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := upsertCatalogModelTx(tx, input); err != nil {
		return err
	}
	return tx.Commit()
}

func upsertCatalogModelTx(tx *sql.Tx, input UpsertCatalogModelInput) error {
	if input.ID == "" || input.DisplayName == "" {
		return fmt.Errorf("model ID and display name are required")
	}
	if input.Kind == "" {
		input.Kind = "custom"
	}
	if input.Kind == "custom" {
		if input.ProviderNodeID == "" || input.ExternalID == "" {
			return fmt.Errorf("custom models require a provider and exact upstream model ID")
		}
		if len(input.ConnectionIDs) == 0 {
			return fmt.Errorf("custom models must be assigned to at least one connection")
		}
		var existingCount int
		var existingID string
		if err := tx.QueryRow(`SELECT count(*),COALESCE(min(id),'') FROM model_catalog WHERE provider_node_id=? AND kind='custom' AND external_id=?`, input.ProviderNodeID, input.ExternalID).Scan(&existingCount, &existingID); err != nil {
			return err
		}
		if existingCount > 1 {
			return fmt.Errorf("custom upstream identity %q has duplicate catalog rows; resolve them before editing", input.ExternalID)
		}
		if existingCount == 1 && existingID != input.ID {
			return fmt.Errorf("custom model %q already exists as catalog ID %q; edit its connection assignments instead of creating a duplicate", input.ExternalID, existingID)
		}
	} else if len(input.ConnectionIDs) > 0 {
		return fmt.Errorf("connection assignments are supported only for custom models")
	}
	seenConnections := make(map[string]bool, len(input.ConnectionIDs))
	for _, connectionID := range input.ConnectionIDs {
		if connectionID == "" || seenConnections[connectionID] {
			return fmt.Errorf("custom model connection IDs must be non-empty and unique")
		}
		seenConnections[connectionID] = true
		var owner string
		if err := tx.QueryRow(`SELECT provider_node_id FROM connections WHERE id=?`, connectionID).Scan(&owner); err != nil {
			return fmt.Errorf("custom model connection %q: %w", connectionID, err)
		}
		if owner != input.ProviderNodeID {
			return fmt.Errorf("custom model connection %q belongs to provider %q, not %q", connectionID, owner, input.ProviderNodeID)
		}
	}
	caps, err := json.Marshal(input.Profile)
	if err != nil {
		return err
	}
	limits, err := json.Marshal(input.Limits)
	if err != nil {
		return err
	}
	overrides, err := json.Marshal(input.Overrides)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(input.Raw)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO model_catalog(id,provider_node_id,kind,external_id,display_name,capabilities_json,limits_json,overrides_json,raw_json,enabled,last_seen_at,updated_at)
VALUES(?,?,?,?,?,?,?,?,?,1,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)
ON CONFLICT(id) DO UPDATE SET provider_node_id=excluded.provider_node_id,kind=excluded.kind,external_id=excluded.external_id,
display_name=excluded.display_name,capabilities_json=excluded.capabilities_json,limits_json=excluded.limits_json,
overrides_json=CASE WHEN excluded.overrides_json='null' THEN model_catalog.overrides_json ELSE excluded.overrides_json END,
raw_json=excluded.raw_json,enabled=1,updated_at=CURRENT_TIMESTAMP`, input.ID, input.ProviderNodeID, input.Kind, input.ExternalID, input.DisplayName, string(caps), string(limits), string(overrides), string(raw)); err != nil {
		return err
	}
	if input.Kind == "custom" {
		if _, err = tx.Exec(`DELETE FROM model_connection_assignments WHERE model_id=?`, input.ID); err != nil {
			return err
		}
		for _, connectionID := range input.ConnectionIDs {
			if _, err = tx.Exec(`INSERT INTO model_connection_assignments(model_id,connection_id,source) VALUES(?,?,?)`, input.ID, connectionID, ModelAssignmentUser); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) DeleteCatalogModel(id string) error {
	_, err := s.DB.Exec(`DELETE FROM model_catalog WHERE id=?`, id)
	return err
}

func stringValue(value any) string { result, _ := value.(string); return result }
