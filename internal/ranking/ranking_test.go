package ranking

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestKeysJoinSpellingsOfOneModelOnly(t *testing.T) {
	for _, pair := range [][2]string{
		{"Claude Opus 5.6 (Max)", "claude-opus-5-6"},
		{"Claude Opus 4.1 (Thinking 16K, 20250805)", "claude-opus-4.1-20250805"},
		{"GPT-4o (2024-08-06)", "gpt-4o-2024-08-06"},
		{"Qwen3.7-Max", "qwen-3.7-max"},
		{"Kimi K3.2 Flash", "kimi-k3.2-flash"},
	} {
		key, ok := displayKey(pair[0])
		if want := modelKey(pair[1]); !ok || key != want {
			t.Errorf("%q has key %q, %q has %q", pair[0], key, pair[1], want)
		}
	}
	for _, name := range []string{"GPT-5.5 (xHigh, Codex Harness)", "Nemotron (NVFP4)"} {
		if key, ok := displayKey(name); ok {
			t.Errorf("%q describes another setup but was read as %q", name, key)
		}
	}
	for _, pair := range [][2]string{{"glm-4.5", "glm-45"}, {"qwen3.8-flash", "Qwen3.8-Flash-Next"}, {"glm-5", "glm-5.3"}} {
		if modelKey(pair[0]) == modelKey(pair[1]) {
			t.Errorf("%q and %q are different models", pair[0], pair[1])
		}
	}
}

func scoresOf(id string, scores map[string]float64) Scores {
	board := Scores{Board: id, Models: map[string]Score{}}
	for name, value := range scores {
		key, _ := displayKey(name)
		board.Models[key] = Score{Name: name, Value: value}
	}
	return board
}

func order(view View, need string) string {
	models := slices.Clone(view.Models)
	slices.SortFunc(models, func(a, b Standing) int { return a.Needs[need].Position - b.Needs[need].Position })
	names := make([]string, len(models))
	for index, model := range models {
		score := ""
		if result := model.Needs[need]; result.Rated() {
			score = fmt.Sprint(result.Score())
		}
		if !model.Chat {
			score = "x"
		}
		names[index] = model.Name + "=" + score
	}
	return strings.Join(names, " ")
}

func models(ids ...string) []Model {
	result := make([]Model, 0, len(ids))
	for _, id := range ids {
		_, name, _ := strings.Cut(id, "/")
		result = append(result, Model{ID: "phy_" + name, Name: name, Canonical: id})
	}
	return result
}

func TestRankOrder(t *testing.T) {
	snapshot := Snapshot{
		Boards: []Scores{
			scoresOf(boardAACoding, map[string]float64{"Claude Opus 5.6": 60, "GLM-5.3": 40}),
			scoresOf(boardArenaWebDev, map[string]float64{"GPT-6.3": 1900, "Claude Opus 5.6": 1890, "GLM-5.3": 1600}),
			scoresOf(boardArenaText, map[string]float64{"GLM-5.3": 1500, "Claude Opus 5.6": 1420}),
		},
		Catalog: map[string]CatalogModel{"gpt-image-2": {Vendors: []string{"openai"}, Media: true}},
	}
	all := models("aion-labs/aion-3.5", "z-ai/glm-5.3", "z-ai/glm-9", "openai/gpt-image-2", "anthropic/claude-opus-5.6", "openai/gpt-6.3", "someone/mystery-tts")
	view := Rank(all, []string{"phy_aion-3.5"}, []Snapshot{snapshot})
	if got, want := order(view, NeedCode), "aion-3.5= gpt-6.3=100 claude-opus-5.6=100 glm-5.3=66 glm-9= gpt-image-2=x mystery-tts=x"; got != want {
		t.Errorf("code order\n got %s\nwant %s", got, want)
	}
	// Scores of one need say nothing about the other.
	if got, want := order(view, NeedGeneral), "aion-3.5= glm-5.3=100 claude-opus-5.6=70 glm-9= gpt-6.3= gpt-image-2=x mystery-tts=x"; got != want {
		t.Errorf("general order\n got %s\nwant %s", got, want)
	}
	// Without leaderboards nothing is rated, and pins still hold.
	if got := order(Rank(all, []string{"phy_glm-9"}, nil), NeedCode); !strings.HasPrefix(got, "glm-9= ") || strings.Contains(got, "=1") {
		t.Errorf("unranked order %s", got)
	}
}

func TestOnlyCertainMatchesAreRated(t *testing.T) {
	snapshot := Snapshot{
		Boards: []Scores{scoresOf(boardArenaWebDev, map[string]float64{
			"Leader": 1900, "Nova": 1890, "Shared": 1880,
			"One (20250101)": 1870, "Two (20250101)": 1860, "Two (20250601)": 1850, "Flash-20261214": 1840,
		})},
		Catalog: map[string]CatalogModel{"nova": {Vendors: []string{"acme"}}, "shared": {Vendors: []string{"acme", "other"}}},
		Aliases: map[string]string{"acme/nova-latest": "acme/nova"},
	}
	for id, rated := range map[string]bool{
		"acme/nova": true, "acme/nova:free": true, "nova": true, "nova-latest": true,
		"copycat/nova":    false, // the same name from another vendor
		"shared":          false, // two vendors use the name
		"other/shared":    true,
		"acme/one":        true,  // one dated release
		"acme/two":        false, // which release?
		"two-2025-06-01":  true,
		"acme/flash-1214": true, "acme/flash-1017": false,
	} {
		view := Rank([]Model{{ID: "m", Name: id, Canonical: map[bool]string{true: id}[strings.Contains(id, "/")]}}, nil, []Snapshot{snapshot})
		if got := view.Models[0].Needs[NeedCode].Rated(); got != rated {
			t.Errorf("%s rated = %v, want %v", id, got, rated)
		}
	}
}

func TestOpenRouterSource(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"data":[
			{"id":"~acme/nova-latest","alias_target":{"slug":"acme/nova","name":"Nova"},"benchmarks":{"artificial_analysis":{"intelligence_index":99}}},
			{"id":"acme/nova","architecture":{"input_modalities":["text"],"output_modalities":["text"]},"benchmarks":{"artificial_analysis":{"intelligence_index":44,"coding_agent_index":null},
			 "design_arena":[{"arena":"models","category":"codecategories","elo":1300},{"arena":"models","category":"3d","elo":1999}]}},
			{"id":"acme/painter","architecture":{"input_modalities":["text"],"output_modalities":["image","text"]}},
			{"id":"acme/plain","architecture":{"input_modalities":["text"],"output_modalities":["text"]},"benchmarks":null}]}`)
	}))
	defer server.Close()
	snapshot, err := OpenRouter{URL: server.URL}.Fetch(t.Context(), server.Client())
	if err != nil {
		t.Fatal(err)
	}
	view := Rank(models("acme/nova", "acme/painter", "acme/plain"), nil, []Snapshot{snapshot})
	if len(view.Boards) != 2 || view.Boards[0].LeaderValue != 44 || view.Boards[1].LeaderValue != 1300 {
		t.Errorf("boards %+v", view.Boards)
	}
	if got := order(view, NeedCode); got != "nova=100 plain= painter=x" {
		t.Errorf("order %s", got)
	}
	if snapshot.Aliases["acme/nova-latest"] != "acme/nova" {
		t.Errorf("aliases %v", snapshot.Aliases)
	}
}

func arenaServer(t *testing.T, total int, answer func(call int64, w http.ResponseWriter) bool) *httptest.Server {
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if answer != nil && answer(calls.Add(1), w) {
			return
		}
		offset, rows := 0, []string{}
		_, _ = fmt.Sscan(r.URL.Query().Get("offset"), &offset)
		for index := offset; index < min(total, offset+100); index++ {
			rows = append(rows, fmt.Sprintf(`{"row":{"model_name":"Model %d (High)","organization":"acme","rating":%d,"leaderboard_publish_date":"2026-12-28"}}`, index, 2000-index))
		}
		fmt.Fprintf(w, `{"num_rows_total":%d,"rows":[%s]}`, total, strings.Join(rows, ","))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestArenaSourceReadsEveryPageAndRetries(t *testing.T) {
	server := arenaServer(t, 230, func(call int64, w http.ResponseWriter) bool {
		if call == 2 {
			w.WriteHeader(http.StatusBadGateway)
		}
		return call == 2
	})
	snapshot, err := Arena{URL: server.URL}.Fetch(t.Context(), server.Client())
	if err != nil {
		t.Fatal(err)
	}
	for _, board := range snapshot.Boards {
		if len(board.Models) != 230 || board.PublishedAt != "2026-12-28" {
			t.Errorf("%s has %d models of %s", board.Board, len(board.Models), board.PublishedAt)
		}
	}
}

func TestArenaSourceRefusesPartialData(t *testing.T) {
	var calls atomic.Int64
	refused := arenaServer(t, 100, func(_ int64, w http.ResponseWriter) bool {
		calls.Add(1)
		w.WriteHeader(http.StatusForbidden)
		return true
	})
	if _, err := (Arena{URL: refused.URL}).Fetch(t.Context(), refused.Client()); err == nil || !strings.Contains(err.Error(), "403") || calls.Load() > arenaParallel {
		t.Errorf("a refusal gave %v after %d calls; it must not be repeated", err, calls.Load())
	}
	cut := arenaServer(t, 500, func(_ int64, w http.ResponseWriter) bool {
		fmt.Fprint(w, `{"num_rows_total":500,"rows":[]}`)
		return true
	})
	if _, err := (Arena{URL: cut.URL}).Fetch(t.Context(), cut.Client()); err == nil {
		t.Error("an incomplete leaderboard was accepted")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	hanging := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer hanging.Close()
	if _, err := (Arena{URL: hanging.URL}).Fetch(ctx, hanging.Client()); err == nil || strings.Contains(err.Error(), "dataset=") {
		t.Errorf("a timeout gave %v", err)
	}
}
