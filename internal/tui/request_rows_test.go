package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"charm.land/bubbles/v2/list"

	"github.com/fm39hz/gobroom/internal/control"
)

func TestUsageShowsOneRowPerRequestWithItsRoute(t *testing.T) {
	raw := json.RawMessage(`[
		{"id":4,"invocationId":"b","logicalModel":"junior","providerNodeId":"p2","status":"error","latencyMs":300},
		{"id":3,"invocationId":"a","logicalModel":"junior","providerNodeId":"p2","externalModel":"nemotron","connectionName":"main","status":"ok","latencyMs":9000,"inputTokens":1000,"cachedReadTokens":860,"outputTokens":20,
			"compatibilityPlan":{"supported":true,"fidelity":"lossy","mappings":[{"facet":"messages","disposition":"preserved"},{"facet":"reasoning.effort","disposition":"degraded"}]},
			"compatibilityLosses":[{"id":"codex.effort-rounded","requested":{"effort":"xhigh","reasoning_effort":"xhigh"},"effective":"high","semanticPaths":["reasoning.effort"]}]},
		{"id":2,"invocationId":"a","logicalModel":"junior","providerNodeId":"p1","externalModel":"deepseek","status":"error","latencyMs":1000,"failure":{"cause":"rate_limited","status":429}}]`)
	rows, err := makeEntries(control.UsageList.Name(), raw, []providerNode{{ID: "p1", Name: "Orca"}, {ID: "p2", Name: "OpenRouter"}})
	if err != nil || len(rows) != 2 {
		t.Fatalf("%d rows, err=%v", len(rows), err)
	}
	if !strings.Contains(rows[0].summary, "reason not recorded") {
		t.Errorf("failed request: %q", rows[0].summary)
	}
	if rows[1].key != "3" || !strings.Contains(rows[1].summary, "10.0 s · OpenRouter after Orca") {
		t.Errorf("request with a fallback: %s %q", rows[1].key, rows[1].summary)
	}
	previous := -1
	for _, want := range []string{"Answered by OpenRouter after 1 failed attempt", "1,000 in (86% from cache) · 20 out", "✗ Orca · deepseek · 1.0 s", "rate limited (HTTP 429)", "✓ OpenRouter · nemotron · 9.0 s", "account  main", "! effort rounded · asked xhigh · got high"} {
		at := strings.Index(rows[1].detail, want)
		if at <= previous {
			t.Errorf("%q missing or out of order:\n%s", want, rows[1].detail)
		}
		previous = at
	}
	if strings.Contains(rows[1].detail, "messages") || strings.Contains(rows[1].detail, "reasoning.effort") {
		t.Errorf("preserved or repeated facets are listed:\n%s", rows[1].detail)
	}
}

func TestLastPageOfAListIsFull(t *testing.T) {
	items := make([]list.Item, 10)
	for index := range items {
		items[index] = entry{key: fmt.Sprint(index), title: fmt.Sprintf("row-%d", index)}
	}
	view := list.New(items, itemDelegate{}, 20, 5)
	view.SetShowTitle(false)
	view.SetShowFilter(true)
	view.SetShowStatusBar(false)
	view.SetShowPagination(false)
	view.SetShowHelp(false)
	view.SetDelegate(itemDelegate{}) // pages are counted without the title
	if view.Paginator.PerPage != 4 {
		t.Fatalf("page of %d rows", view.Paginator.PerPage)
	}
	for selected, top := range map[int]int{0: 0, 3: 0, 5: 4, 8: 6, 9: 6} {
		view.Select(selected)
		rows := listView(&view, itemDelegate{})
		if listTop(&view) != top || strings.Count(rows, "row-") != 4 || !strings.Contains(rows, fmt.Sprintf("› row-%d", selected)) {
			t.Errorf("selected %d: top=%d\n%s", selected, listTop(&view), rows)
		}
	}
}
