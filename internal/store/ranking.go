package store

import (
	"encoding/json"
	"fmt"

	"github.com/fm39hz/gobroom/internal/ranking"
)

// Rankings and pins only decide how lists are sorted. Nothing that builds a
// routing snapshot reads these tables.
func (s *Store) migrateRankingSchema() error {
	_, err := s.DB.Exec(`
CREATE TABLE IF NOT EXISTS ranking_snapshots (
  source TEXT PRIMARY KEY, snapshot_json TEXT NOT NULL, fetched_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS model_pins (
  position INTEGER PRIMARY KEY AUTOINCREMENT, physical_id TEXT NOT NULL UNIQUE
);`)
	return err
}

// SaveRankingSnapshot replaces what one source said before.
func (s *Store) SaveRankingSnapshot(snapshot ranking.Snapshot) error {
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	defer s.forgetRankings()
	_, err = s.DB.Exec(`INSERT INTO ranking_snapshots(source,snapshot_json,fetched_at) VALUES(?,?,?)
		ON CONFLICT(source) DO UPDATE SET snapshot_json=excluded.snapshot_json, fetched_at=excluded.fetched_at`,
		snapshot.Source, string(encoded), snapshot.FetchedAt.Format("2006-01-02T15:04:05Z07:00"))
	return err
}

func (s *Store) forgetRankings() {
	s.rankingMu.Lock()
	defer s.rankingMu.Unlock()
	s.rankings = nil
}

// RankingSnapshots returns what every source said last. The result is shared
// and must not be changed: decoding whole leaderboards for each reader is slow.
func (s *Store) RankingSnapshots() ([]ranking.Snapshot, error) {
	s.rankingMu.Lock()
	defer s.rankingMu.Unlock()
	if s.rankings == nil {
		snapshots, err := s.readRankingSnapshots()
		if err != nil {
			return nil, err
		}
		s.rankings = snapshots
	}
	return s.rankings, nil
}

func (s *Store) readRankingSnapshots() ([]ranking.Snapshot, error) {
	rows, err := s.DB.Query(`SELECT source,snapshot_json FROM ranking_snapshots ORDER BY source`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []ranking.Snapshot
	for rows.Next() {
		var source, raw string
		if err := rows.Scan(&source, &raw); err != nil {
			return nil, err
		}
		var snapshot ranking.Snapshot
		if err := json.Unmarshal([]byte(raw), &snapshot); err != nil {
			return nil, fmt.Errorf("ranking snapshot %q: %w", source, err)
		}
		result = append(result, snapshot)
	}
	return result, rows.Err()
}

// PinnedModels returns the IDs of pinned Physical models, first pinned first.
func (s *Store) PinnedModels() ([]string, error) {
	rows, err := s.DB.Query(`SELECT p.physical_id FROM model_pins p JOIN physical_models m ON m.id=p.physical_id ORDER BY p.position`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	pins := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		pins = append(pins, id)
	}
	return pins, rows.Err()
}

// PinModel puts a Physical model, given by ID or name, above every ranking or
// releases it. Pinning a pinned model keeps its place.
func (s *Store) PinModel(model string, pinned bool) (string, error) {
	var id string
	if err := s.DB.QueryRow(`SELECT id FROM physical_models WHERE id=? OR name=?`, model, model).Scan(&id); err != nil {
		return "", err
	}
	statement := `DELETE FROM model_pins WHERE physical_id=?`
	if pinned {
		statement = `INSERT INTO model_pins(physical_id) VALUES(?) ON CONFLICT(physical_id) DO NOTHING`
	}
	_, err := s.DB.Exec(statement, id)
	return id, err
}
