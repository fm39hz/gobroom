package tui

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/fm39hz/gobroom/internal/control"
)

func TestEventsReadOnlyWhatIsShown(t *testing.T) {
	m := rankedApp(t) // the Requests and Health tabs are open, Logs and Quota are not
	reading := func(id sectionID) bool { _, ok := m.fetching[id]; return ok }
	m.started, m.live = true, true
	m.handleEvent(eventMsg{event: control.Event{Topics: []control.Topic{control.TopicUsage, control.TopicLogs}}})
	if !reading(sectionUsage) || reading(sectionLogs) || reading(sectionPhysical) {
		t.Errorf("reads in flight: %v", m.fetching)
	}
	pressKeys(m, "3", "]")
	if !reading(sectionLogs) {
		t.Error("the opened Logs tab kept its old rows")
	}
	pressKeys(m, "[")

	// Changes during a read cause one more read, not one each.
	for range 5 {
		if m.fetch(sectionUsage) != nil {
			t.Error("a second read started beside the first")
		}
	}
	_, again := m.Update(fetchMsg{section: sectionUsage, result: json.RawMessage(`[]`)})
	if again == nil || !reading(sectionUsage) {
		t.Error("the change during the read was lost")
	}
	m.Update(fetchMsg{section: sectionUsage, result: json.RawMessage(`[]`)})
	if reading(sectionUsage) {
		t.Error("an idle section is read again")
	}
}

func TestBackgroundAnswersKeepStatusAndRows(t *testing.T) {
	m := rankedApp(t)
	m.status = "pinned to the top"
	rows := rowNames(m)
	m.Update(fetchMsg{section: sectionPhysical, result: json.RawMessage(`[{"id":"p1","name":"renamed","enabled":true}]`)})
	if m.status != "pinned to the top" || rowNames(m) != "renamed" {
		t.Errorf("status %q, rows %s", m.status, rowNames(m))
	}
	m.Update(fetchMsg{section: sectionPhysical, err: errors.New("socket closed")})
	if m.active().err != "" || rowNames(m) != "renamed" {
		t.Errorf("a failed update removed the rows: %s (before %s)", m.active().err, rows)
	}
}

func TestTUIReconnectsAndReadsEverythingAgain(t *testing.T) {
	m := rankedApp(t)
	if m.handleEvent(eventMsg{err: errors.New("no daemon")}) == nil || len(m.fetching) != len(sections) {
		t.Error("without events the first load did not run")
	}
	clear(m.fetching)
	m.handleEvent(eventMsg{event: control.Event{Topics: control.Topics}})
	if !m.live || len(m.fetching) != len(sections) {
		t.Errorf("after connecting %d of %d sections are read", len(m.fetching), len(sections))
	}
	m.handleEvent(eventMsg{err: errors.New("closed")})
	if m.live || m.status != "daemon connection lost · trying again" {
		t.Errorf("live=%v status=%q", m.live, m.status)
	}
}
