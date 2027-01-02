package tui

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fm39hz/gobroom/internal/control"
)

func TestLogRowsShowTheReason(t *testing.T) {
	raw := json.RawMessage(`[
		{"level":"warn","message":"route failed","requestId":"r1","model":"junior","route":"orca/glm","connection":"c1","upstreamStatus":400,"cause":"request_invalid","next":"stop","error":"prompt is too long"},
		{"level":"error","message":"HTTP request","requestId":"r1","method":"POST","path":"/v1/chat/completions","status":502,"model":"junior","error":"orca/glm: prompt is too long"}]`)
	rows, err := makeEntries(control.LogsList.Name(), raw, nil)
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	if rows[0].title != "route failed · orca/glm" || rows[0].summary != "prompt is too long" || !strings.Contains(rows[0].detail, "Upstream   400") {
		t.Errorf("route row=%+v", rows[0])
	}
	if rows[1].title != "502 POST /v1/chat/completions" || rows[1].summary != "junior · orca/glm: prompt is too long" || !strings.Contains(rows[1].detail, "too long") {
		t.Errorf("request row=%+v", rows[1])
	}
}
