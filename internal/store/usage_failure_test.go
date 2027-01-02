package store

import (
	"context"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/kernel"
)

func TestUsageFailureColumnsExtendAnExistingHistory(t *testing.T) {
	path := t.TempDir() + "/usage-failure.db"
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2027, time.January, 2, 10, 0, 0, 0, time.UTC)
	if err := s.SaveUsageEvent(context.Background(), kernel.UsageEvent{At: at, AttemptID: "old", Status: "error"}); err != nil {
		t.Fatal(err)
	}
	for _, column := range []string{"failure_cause", "failure_status"} {
		if _, err := s.DB.Exec(`ALTER TABLE usage_events DROP COLUMN ` + column); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	failed := kernel.UsageEvent{At: at, AttemptID: "new", Status: "error", Failure: &kernel.AttemptFailure{Cause: kernel.CauseRateLimited, Status: 429}}
	if err := s.SaveUsageEvent(context.Background(), failed); err != nil {
		t.Fatal(err)
	}
	rows, err := s.UsageEvents(10)
	if err != nil || len(rows) != 2 || s.UsageResetCounts().Events != 0 {
		t.Fatalf("history was not kept: %d rows, reset=%+v, err=%v", len(rows), s.UsageResetCounts(), err)
	}
	if rows[0].Failure == nil || *rows[0].Failure != *failed.Failure || rows[1].Failure != nil {
		t.Fatalf("failures: %+v, %+v", rows[0].Failure, rows[1].Failure)
	}
}
