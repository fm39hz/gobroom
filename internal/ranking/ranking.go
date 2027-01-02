// Package ranking orders models for people. It turns public leaderboards into
// one tier per need. The result decides how lists are sorted and nothing else:
// routing, Combo order and exposure never read it.
package ranking

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/fm39hz/gobroom/internal/modelgraph"
)

const (
	NeedCode    = "code"
	NeedGeneral = "general"
)

type Need struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// Needs lists what a model can be ranked for. The first one is the default.
var Needs = []Need{{ID: NeedCode, Label: "Code"}, {ID: NeedGeneral, Label: "General"}}

// boardDefinition says how to read one leaderboard. Boards use unrelated
// scales, so raw scores are never combined: each becomes a closeness, 1 for the
// board's leader and 0 for a model span points behind it. The spans were set on
// the boards of 2026-12-28 so that a model on several boards lands at about the
// same closeness on each.
type boardDefinition struct {
	id, need, label, url, attribution string
	span                              float64
}

const (
	boardAACoding     = "aa-coding-agent"
	boardAAIntellect  = "aa-intelligence"
	boardDesignCode   = "design-arena-code"
	boardArenaWebDev  = "arena-webdev"
	boardArenaAgent   = "arena-agent"
	boardArenaText    = "arena-text"
	creditAA          = "Artificial Analysis, published by OpenRouter"
	creditDesignArena = "Design Arena, published by OpenRouter"
	creditArena       = "Arena, CC BY 4.0"
)

var boardDefinitions = []boardDefinition{
	{boardAACoding, NeedCode, "AA coding agent", "https://artificialanalysis.ai", creditAA, 28},
	{boardArenaWebDev, NeedCode, "Arena WebDev", "https://arena.ai/leaderboard", creditArena, 450},
	{boardArenaAgent, NeedCode, "Arena Agent", "https://arena.ai/leaderboard", creditArena, 0.5},
	{boardDesignCode, NeedCode, "Design Arena code", "https://www.designarena.ai", creditDesignArena, 300},
	{boardAAIntellect, NeedGeneral, "AA intelligence", "https://artificialanalysis.ai", creditAA, 38},
	{boardArenaText, NeedGeneral, "Arena Text", "https://arena.ai/leaderboard", creditArena, 135},
}

// Snapshot is what one source published at one moment.
type Snapshot struct {
	Source    string    `json:"source"`
	FetchedAt time.Time `json:"fetchedAt"`
	Boards    []Scores  `json:"boards"`
	// Catalog holds facts a source publishes about models besides scores.
	Catalog map[string]CatalogModel `json:"catalog,omitempty"`
	// Aliases maps a floating "vendor/name" to the model it points at now.
	Aliases map[string]string `json:"aliases,omitempty"`
}

// Scores is one leaderboard. Models are keyed by modelKey.
type Scores struct {
	Board       string           `json:"board"`
	PublishedAt string           `json:"publishedAt,omitempty"`
	Models      map[string]Score `json:"models"`
}

type Score struct {
	Name  string  `json:"name"` // as the board spells it
	Value float64 `json:"value"`
}

type CatalogModel struct {
	Vendors []string `json:"vendors"`
	// Media marks models that generate something other than text or that cannot
	// read text, such as image, speech and video models.
	Media bool `json:"media,omitempty"`
}

// Model is the part of a Physical model that ranking needs.
type Model struct{ ID, Name, Canonical string }

type View struct {
	Needs  []Need     `json:"needs"`
	Boards []Board    `json:"boards"`
	Models []Standing `json:"models"`
}

type Board struct {
	ID          string    `json:"id"`
	Label       string    `json:"label"`
	Need        string    `json:"need"`
	URL         string    `json:"url"`
	Attribution string    `json:"attribution"`
	PublishedAt string    `json:"publishedAt,omitempty"`
	FetchedAt   time.Time `json:"fetchedAt"`
	Leader      string    `json:"leader"`
	LeaderValue float64   `json:"leaderValue"`
	Models      int       `json:"models"`
}

type Standing struct {
	ID     string                `json:"id"`
	Name   string                `json:"name"`
	Pinned bool                  `json:"pinned,omitempty"`
	Chat   bool                  `json:"chat"`
	Needs  map[string]NeedResult `json:"needs"`
}

type NeedResult struct {
	Position  int        `json:"position"`       // 1 is the top of the list
	Tier      string     `json:"tier,omitempty"` // S, A, B or C; empty when unrated
	Closeness float64    `json:"closeness,omitempty"`
	Evidence  []Evidence `json:"evidence,omitempty"`
}

// Evidence is one board's opinion. RatedAs names the entry it comes from.
type Evidence struct {
	Board     string  `json:"board"`
	RatedAs   string  `json:"ratedAs"`
	Value     float64 `json:"value"`
	Closeness float64 `json:"closeness"`
}

func tierOf(closeness float64) string {
	switch {
	case closeness >= 0.75:
		return "S"
	case closeness >= 0.5:
		return "A"
	case closeness >= 0.25:
		return "B"
	}
	return "C"
}

type board struct {
	boardDefinition
	Board
	scores map[string]Score
	// dated maps a name without its release date to the dated entries.
	dated map[string][]string
}

// Rank orders every model for every need: pinned ones in pin order, then rated
// ones, then unrated ones by how strong their vendor is, then models that do
// not chat.
func Rank(models []Model, pins []string, snapshots []Snapshot) View {
	boards := make([]board, 0, len(boardDefinitions))
	catalog, aliases := map[string]CatalogModel{}, map[string]string{}
	published := map[string]board{}
	for _, snapshot := range snapshots {
		for key, value := range snapshot.Catalog {
			catalog[key] = value
		}
		for from, to := range snapshot.Aliases {
			aliases[from] = to
		}
		for _, scores := range snapshot.Boards {
			if len(scores.Models) > 0 {
				published[scores.Board] = newBoard(scores, snapshot.FetchedAt)
			}
		}
	}
	view := View{Needs: Needs, Boards: []Board{}, Models: make([]Standing, 0, len(models))}
	for _, definition := range boardDefinitions {
		if item, ok := published[definition.id]; ok {
			item.boardDefinition = definition
			item.ID, item.Label, item.Need = definition.id, definition.label, definition.need
			item.URL, item.Attribution = definition.url, definition.attribution
			boards = append(boards, item)
			view.Boards = append(view.Boards, item.Board)
		}
	}

	vendors := make([]string, len(models))
	for index, model := range models {
		name := resolve(model, aliases)
		vendors[index] = name.Vendor
		key := modelKey(name.Model)
		fact, known := catalog[key]
		if known && name.Vendor == "" && len(fact.Vendors) == 1 {
			vendors[index] = fact.Vendors[0]
		}
		standing := Standing{ID: model.ID, Name: model.Name, Pinned: slices.Contains(pins, model.ID), Needs: map[string]NeedResult{}}
		standing.Chat = !fact.Media
		if !known {
			standing.Chat = !mediaName(name.Model)
		}
		// Another vendor's model of the same name is a different model.
		foreign := known && name.Vendor != "" && !slices.Contains(fact.Vendors, name.Vendor)
		ambiguous := known && name.Vendor == "" && len(fact.Vendors) > 1
		for _, need := range Needs {
			result := NeedResult{}
			if standing.Chat && !foreign && !ambiguous {
				result = rate(key, need.ID, boards)
			}
			standing.Needs[need.ID] = result
		}
		view.Models = append(view.Models, standing)
	}
	for _, need := range Needs {
		place(view.Models, vendors, pins, need.ID)
	}
	return view
}

func newBoard(scores Scores, fetched time.Time) board {
	item := board{scores: scores.Models, dated: map[string][]string{}}
	item.PublishedAt, item.FetchedAt, item.Models = scores.PublishedAt, fetched, len(scores.Models)
	first := true
	for key, score := range scores.Models {
		if first || score.Value > item.LeaderValue || score.Value == item.LeaderValue && score.Name < item.Leader {
			item.Leader, item.LeaderValue, first = score.Name, score.Value, false
		}
		if base, _, ok := strings.Cut(key, "@"); ok {
			item.dated[base] = append(item.dated[base], key)
		}
	}
	return item
}

// find returns the board's entry for a model. A model named without a release
// date matches a dated entry only when there is exactly one.
func (b board) find(key string) (Score, bool) {
	if score, ok := b.scores[key]; ok {
		return score, true
	}
	if revisions := b.dated[key]; len(revisions) == 1 {
		return b.scores[revisions[0]], true
	}
	// "-1214" and a full date of that day are the same release.
	if cut := strings.LastIndexByte(key, '-'); cut > 0 && len(key)-cut == 5 {
		var match []string
		for _, entry := range b.dated[key[:cut]] {
			if strings.HasSuffix(entry, key[cut+1:]) {
				match = append(match, entry)
			}
		}
		if len(match) == 1 {
			return b.scores[match[0]], true
		}
	}
	return Score{}, false
}

func rate(key, need string, boards []board) NeedResult {
	var result NeedResult
	var values []float64
	for _, item := range boards {
		if item.need != need {
			continue
		}
		if score, ok := item.find(key); ok {
			closeness := 1 - (item.LeaderValue-score.Value)/item.span
			values = append(values, closeness)
			result.Evidence = append(result.Evidence, Evidence{Board: item.id, RatedAs: score.Name, Value: score.Value, Closeness: rounded(closeness)})
		}
	}
	if len(values) == 0 {
		return result
	}
	slices.Sort(values)
	middle := len(values) / 2
	median := values[middle]
	if len(values)%2 == 0 {
		median = (values[middle-1] + values[middle]) / 2
	}
	result.Closeness = rounded(median)
	result.Tier = tierOf(result.Closeness)
	return result
}

func rounded(value float64) float64 { return math.Round(value*1000) / 1000 }

func place(models []Standing, vendors, pins []string, need string) {
	strongest := map[string]float64{}
	for index, model := range models {
		if result := model.Needs[need]; result.Tier != "" {
			if best, ok := strongest[vendors[index]]; !ok || result.Closeness > best {
				strongest[vendors[index]] = result.Closeness
			}
		}
	}
	group := func(model Standing) int {
		switch {
		case model.Pinned:
			return 0
		case !model.Chat:
			return 3
		case model.Needs[need].Tier == "":
			return 2
		}
		return 1
	}
	vendorStrength := func(index int) float64 {
		if best, ok := strongest[vendors[index]]; ok && vendors[index] != "" {
			return best
		}
		return math.Inf(-1)
	}
	order := make([]int, len(models))
	for index := range order {
		order[index] = index
	}
	slices.SortFunc(order, func(i, j int) int {
		a, b := models[i], models[j]
		if result := cmp.Compare(group(a), group(b)); result != 0 {
			return result
		}
		result := 0
		switch group(a) {
		case 0:
			result = cmp.Compare(slices.Index(pins, a.ID), slices.Index(pins, b.ID))
		case 1:
			result = cmp.Compare(b.Needs[need].Closeness, a.Needs[need].Closeness)
		case 2:
			result = cmp.Or(cmp.Compare(vendorStrength(j), vendorStrength(i)), cmp.Compare(vendors[i], vendors[j]))
		}
		return cmp.Or(result, cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
	for position, index := range order {
		result := models[index].Needs[need]
		result.Position = position + 1
		models[index].Needs[need] = result
	}
}

// resolve names the model that is scored: the target of a floating name, and
// the base model of a free, batch or TEE offer.
func resolve(model Model, aliases map[string]string) modelgraph.UpstreamName {
	name, ok := modelgraph.ParseUpstreamName(modelgraph.UpstreamModelID(cmp.Or(model.Canonical, model.Name)))
	if !ok {
		return modelgraph.UpstreamName{Model: strings.ToLower(model.Name)}
	}
	if !name.Dynamic {
		return name
	}
	target := ""
	if name.Vendor != "" {
		target = aliases[name.Vendor+"/"+name.Model]
	} else {
		for from, to := range aliases {
			if _, base, _ := strings.Cut(from, "/"); base == name.Model {
				if target != "" && target != to {
					return name // two vendors float the same name
				}
				target = to
			}
		}
	}
	if resolved, ok := modelgraph.ParseUpstreamName(modelgraph.UpstreamModelID(target)); ok && target != "" {
		return resolved
	}
	return name
}
