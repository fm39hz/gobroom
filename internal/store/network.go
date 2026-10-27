package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"strings"

	"github.com/fm39hz/gobroom/internal/jsonvalue"
	"github.com/fm39hz/gobroom/internal/netpolicy"
)

const networkConfigSetting = "network_config"

var ErrNetworkConfigConflict = errors.New("network configuration revision conflict")

type networkConfigReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (s *Store) NetworkConfig(ctx context.Context) (netpolicy.Config, error) {
	return readNetworkConfig(ctx, s.DB)
}

func readNetworkConfig(ctx context.Context, reader networkConfigReader) (netpolicy.Config, error) {
	if err := ctx.Err(); err != nil {
		return netpolicy.Config{}, err
	}
	// Reject oversized stored values before transferring their private bytes.
	var raw sql.NullString
	err := reader.QueryRowContext(ctx, `SELECT CASE WHEN length(CAST(value_json AS BLOB))<=1048576 THEN value_json ELSE NULL END FROM settings WHERE key=?`, networkConfigSetting).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return netpolicy.Config{}, nil
	}
	if err != nil {
		return netpolicy.Config{}, networkStorageError(ctx)
	}
	var cfg netpolicy.Config
	if !raw.Valid || jsonvalue.UnmarshalStrict([]byte(raw.String), &cfg) != nil {
		return netpolicy.Config{}, errors.New("stored network configuration is invalid")
	}
	if _, err := jsonvalue.Object([]byte(raw.String)); err != nil {
		return netpolicy.Config{}, errors.New("stored network configuration requires an object")
	}
	if err := cfg.ValidateShape(); err != nil {
		return netpolicy.Config{}, err
	}
	return cfg, nil
}

// CompareAndSwapNetworkConfig reserves the SQLite writer before reading the
// revision. Open installs _txlock=immediate on every pooled connection.
// The stored revision is authoritative; cfg.Revision is never imported.
func (s *Store) CompareAndSwapNetworkConfig(ctx context.Context, expected uint64, cfg netpolicy.Config) (netpolicy.Config, error) {
	if err := ctx.Err(); err != nil {
		return netpolicy.Config{}, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return netpolicy.Config{}, networkStorageError(ctx)
	}
	defer tx.Rollback()
	current, err := readNetworkConfig(ctx, tx)
	if err != nil {
		return netpolicy.Config{}, err
	}
	if current.Revision != expected {
		return netpolicy.Config{}, ErrNetworkConfigConflict
	}
	cfg = cfg.Owned()
	if err := writeNetworkConfig(ctx, tx, current.Revision, &cfg); err != nil {
		return netpolicy.Config{}, err
	}
	if err := tx.Commit(); err != nil {
		return netpolicy.Config{}, networkStorageError(ctx)
	}
	return cfg, nil
}

// ReplaceNetworkAssignmentsInTx applies bundle assignments without replacing
// private profile inventory. The caller owns transaction commit/rollback.
func ReplaceNetworkAssignmentsInTx(ctx context.Context, tx *sql.Tx, assignments map[string]string) error {
	if tx == nil {
		return errors.New("network configuration transaction is required")
	}
	cfg, err := readNetworkConfig(ctx, tx)
	if err != nil {
		return err
	}
	revision := cfg.Revision
	cfg.Assignments = make(map[string]string, len(assignments))
	for connectionID, profileID := range assignments {
		cfg.Assignments[connectionID] = profileID
	}
	return writeNetworkConfig(ctx, tx, revision, &cfg)
}

// RemoveConnectionNetworkAssignmentInTx can run before or after deleting the
// connection in the same transaction. Missing assignments are a no-op.
func RemoveConnectionNetworkAssignmentInTx(ctx context.Context, tx *sql.Tx, connectionID string) error {
	if tx == nil {
		return errors.New("network configuration transaction is required")
	}
	if connectionID == "" || len(connectionID) > 128 || strings.TrimSpace(connectionID) != connectionID {
		return errors.New("network assignment requires a trimmed connection ID")
	}
	cfg, err := readNetworkConfig(ctx, tx)
	if err != nil {
		return err
	}
	if _, exists := cfg.Assignments[connectionID]; !exists {
		return nil
	}
	delete(cfg.Assignments, connectionID)
	return writeNetworkConfig(ctx, tx, cfg.Revision, &cfg)
}

// Clear all children in one revision before the provider's cascading deletion.
func removeProviderNetworkAssignmentsInTx(ctx context.Context, tx *sql.Tx, providerID string) error {
	cfg, err := readNetworkConfig(ctx, tx)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM connections WHERE provider_node_id=?`, providerID)
	if err != nil {
		return err
	}
	changed := false
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		if _, exists := cfg.Assignments[id]; exists {
			delete(cfg.Assignments, id)
			changed = true
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	return writeNetworkConfig(ctx, tx, cfg.Revision, &cfg)
}

// All validation happens before the single SQL write, so validation failures
// leave no network change even if a helper's caller commits its transaction.
func writeNetworkConfig(ctx context.Context, tx *sql.Tx, revision uint64, cfg *netpolicy.Config) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if revision == math.MaxUint64 {
		return errors.New("network configuration revision exhausted")
	}
	cfg.Revision = revision + 1
	if err := cfg.ValidateShape(); err != nil {
		return err
	}
	profiles := make(map[string]bool, len(cfg.Profiles))
	for _, profile := range cfg.Profiles {
		profiles[profile.ID] = true
	}
	missing := make(map[string]bool, len(cfg.Assignments))
	for connectionID, profileID := range cfg.Assignments {
		if !profiles[profileID] {
			return errors.New("network assignment references an unavailable profile")
		}
		missing[connectionID] = true
	}
	if len(missing) > 0 {
		rows, err := tx.QueryContext(ctx, `SELECT id FROM connections`)
		if err != nil {
			return networkStorageError(ctx)
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return networkStorageError(ctx)
			}
			delete(missing, id)
		}
		err = rows.Err()
		closeErr := rows.Close()
		if err != nil || closeErr != nil {
			return networkStorageError(ctx)
		}
		if len(missing) > 0 {
			return errors.New("network assignment references an unavailable connection")
		}
	}
	encoded, err := json.Marshal(cfg)
	if err != nil {
		return errors.New("network configuration cannot be encoded")
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO settings(key,value_json) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json`, networkConfigSetting, string(encoded)); err != nil {
		return networkStorageError(ctx)
	}
	return nil
}

// SQLite errors (including trigger text) are not a private-options diagnostic
// channel. Context cancellation remains recognizable with errors.Is.
func networkStorageError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return errors.New("network configuration storage operation failed")
}
