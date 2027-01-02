package store

import (
	"encoding/json"
	"fmt"

	"github.com/fm39hz/gobroom/internal/access"
)

// Billing and account reports only decide how lists are sorted and what they
// hide. Nothing that builds a routing snapshot reads them.
func (s *Store) migrateAccessSchema() error {
	_, err := s.DB.Exec(`CREATE TABLE IF NOT EXISTS account_reports (
  connection_id TEXT PRIMARY KEY REFERENCES connections(id) ON DELETE CASCADE,
  principal TEXT NOT NULL, report_json TEXT NOT NULL
)`)
	if err != nil {
		return err
	}
	var present int
	if err := s.DB.QueryRow(`SELECT count(*) FROM pragma_table_info('connections') WHERE name='billing'`).Scan(&present); err != nil || present > 0 {
		return err
	}
	_, err = s.DB.Exec(`ALTER TABLE connections ADD COLUMN billing TEXT NOT NULL DEFAULT ''`)
	return err
}

// SaveAccountReport stores what a provider said about the account that held
// the given principal.
func (s *Store) SaveAccountReport(connectionID, principal string, report access.Report) error {
	encoded, err := json.Marshal(report)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(`INSERT INTO account_reports(connection_id,principal,report_json) VALUES(?,?,?)
		ON CONFLICT(connection_id) DO UPDATE SET principal=excluded.principal, report_json=excluded.report_json`, connectionID, principal, string(encoded))
	return err
}

// AccountReports returns reports by connection. A report about a key that was
// replaced since says nothing about the new one and is left out.
func (s *Store) AccountReports() (map[string]access.Report, error) {
	rows, err := s.DB.Query(`SELECT a.connection_id,a.report_json FROM account_reports a JOIN connection_principals r ON r.connection_id=a.connection_id AND r.revision=a.principal`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]access.Report{}
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var report access.Report
		if err := json.Unmarshal([]byte(raw), &report); err != nil {
			return nil, fmt.Errorf("account report of %q: %w", id, err)
		}
		result[id] = report
	}
	return result, rows.Err()
}

// RoutePrices returns the prices providers publish in their model lists, by
// catalog route.
func (s *Store) RoutePrices() (map[string]*access.Price, error) {
	rows, err := s.DB.Query(`SELECT id,COALESCE(json_extract(raw_json,'$.pricing'),''),COALESCE(json_extract(raw_json,'$.billing'),'') FROM model_catalog WHERE enabled=1 AND json_type(raw_json,'$.pricing')='object'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]*access.Price{}
	for rows.Next() {
		var id, pricing, billing string
		if err := rows.Scan(&id, &pricing, &billing); err != nil {
			return nil, err
		}
		if price := access.PublishedPrice(pricing, billing); price != nil {
			result[id] = price
		}
	}
	return result, rows.Err()
}
