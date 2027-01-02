// Package ranking orders models for people. It answers two questions that do not
// depend on each other: how good a model is at a task, from public leaderboards,
// and how its cost compares. The result decides how lists are sorted and nothing
// else: routing, Combo order and exposure never read it.
package ranking

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/fm39hz/gobroom/internal/access"
	"github.com/fm39hz/gobroom/internal/modelgraph"
)

const (
	NeedCode    = "code"
	NeedGeneral = "general"
)

// Need is a task a model can be good at, with the boards that measure it.
type Need struct {
	ID     string   `json:"id"`
	Label  string   `json:"label"`
	Boards []string `json:"boards"`
}

// Needs lists the tasks models are rated for. The first one is the default.
var Needs = []Need{
	{NeedCode, "Code", []string{boardAACoding, boardArenaCoding, boardArenaWebDev, boardDesignCode}},
	{"agents", "Agents", []string{boardArenaAgent}},
	{"web-design", "Web design", []string{boardArenaWebDev, boardDesignWebsite, boardDesignUI}},
	{"writing", "Writing", []string{boardArenaCreative, boardArenaLiterature}},
	{"reasoning", "Math and reasoning", []string{boardAAEngineering, boardArenaMath, boardArenaHard}},
	{"languages", "Languages besides English", []string{boardAAMultilingual, boardArenaNonEnglish}},
	{"vision", "Reading images", []string{boardArenaVision}},
	{"business", "Business and finance", []string{boardAAFinance, boardArenaBusiness}},
	{"law", "Law", []string{boardAALegal, boardArenaLegal}},
	{"medicine", "Medicine", []string{boardAAHealth, boardArenaMedicine}},
	{NeedGeneral, "General", []string{boardAAIntellect, boardArenaText}},
}

// boardDefinition says how to read one leaderboard. Boards use unrelated
// scales, so raw scores are never combined: each becomes a closeness, 1 for the
// board's leader and 0 for a model span points behind it. The spans were set on
// the boards of 2027-01-02 so that a model on several boards lands at about the
// same closeness on each, and a model 270 Arena points behind reaches 0.
type boardDefinition struct {
	id, label, url, attribution string
	span                        float64
}

const (
	boardAACoding        = "aa-coding-agent"
	boardAAIntellect     = "aa-intelligence"
	boardAAEngineering   = "aa-engineering"
	boardAAMultilingual  = "aa-multilingual"
	boardAAFinance       = "aa-finance"
	boardAALegal         = "aa-legal"
	boardAAHealth        = "aa-health"
	boardDesignCode      = "design-arena-code"
	boardDesignWebsite   = "design-arena-website"
	boardDesignUI        = "design-arena-ui"
	boardArenaWebDev     = "arena-webdev"
	boardArenaAgent      = "arena-agent"
	boardArenaVision     = "arena-vision"
	boardArenaText       = "arena-text"
	boardArenaCoding     = "arena-coding"
	boardArenaCreative   = "arena-creative-writing"
	boardArenaLiterature = "arena-literature"
	boardArenaMath       = "arena-math"
	boardArenaHard       = "arena-hard-prompts"
	boardArenaNonEnglish = "arena-non-english"
	boardArenaBusiness   = "arena-business"
	boardArenaLegal      = "arena-legal"
	boardArenaMedicine   = "arena-medicine"

	creditAA          = "Artificial Analysis, published by OpenRouter"
	creditDesignArena = "Design Arena, published by OpenRouter"
	creditArena       = "Arena, CC BY 4.0"
	siteAA            = "https://artificialanalysis.ai"
	siteDesignArena   = "https://www.designarena.ai"
	siteArena         = "https://arena.ai/leaderboard"
)

var boardDefinitions = []boardDefinition{
	{boardAACoding, "AA coding agent", siteAA, creditAA, 47},
	{boardAAIntellect, "AA intelligence", siteAA, creditAA, 64},
	{boardAAEngineering, "AA engineering", siteAA, creditAA, 59},
	{boardAAMultilingual, "AA multilingual", siteAA, creditAA, 17},
	{boardAAFinance, "AA finance", siteAA, creditAA, 49},
	{boardAALegal, "AA legal", siteAA, creditAA, 51},
	{boardAAHealth, "AA health", siteAA, creditAA, 77},
	{boardDesignCode, "Design Arena code", siteDesignArena, creditDesignArena, 660},
	{boardDesignWebsite, "Design Arena website", siteDesignArena, creditDesignArena, 410},
	{boardDesignUI, "Design Arena UI", siteDesignArena, creditDesignArena, 440},
	{boardArenaWebDev, "Arena WebDev", siteArena, creditArena, 1140},
	{boardArenaAgent, "Arena Agent", siteArena, creditArena, 1.02},
	{boardArenaVision, "Arena Vision", siteArena, creditArena, 290},
	{boardArenaText, "Arena Text", siteArena, creditArena, 270},
	{boardArenaCoding, "Arena coding", siteArena, creditArena, 270},
	{boardArenaCreative, "Arena creative writing", siteArena, creditArena, 350},
	{boardArenaLiterature, "Arena literature", siteArena, creditArena, 320},
	{boardArenaMath, "Arena math", siteArena, creditArena, 280},
	{boardArenaHard, "Arena hard prompts", siteArena, creditArena, 270},
	{boardArenaNonEnglish, "Arena non-English", siteArena, creditArena, 270},
	{boardArenaBusiness, "Arena business", siteArena, creditArena, 270},
	{boardArenaLegal, "Arena legal", siteArena, creditArena, 270},
	{boardArenaMedicine, "Arena medicine", siteArena, creditArena, 270},
}

// SnapshotFormat grows when a source starts to read more boards, so snapshots
// stored by an older version are downloaded again.
const SnapshotFormat = 2

// Snapshot is what one source published at one moment.
type Snapshot struct {
	Format    int       `json:"format,omitempty"`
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
type Model struct {
	ID, Name, Canonical string
	Access              access.Summary
	// Hidden marks a model that no account can use and nobody put to use.
	Hidden bool
}

type View struct {
	Needs  []Need     `json:"needs"`
	Boards []Board    `json:"boards"`
	Models []Standing `json:"models"`
}

type Board struct {
	ID          string    `json:"id"`
	Label       string    `json:"label"`
	URL         string    `json:"url"`
	Attribution string    `json:"attribution"`
	PublishedAt string    `json:"publishedAt,omitempty"`
	FetchedAt   time.Time `json:"fetchedAt"`
	Leader      string    `json:"leader"`
	LeaderValue float64   `json:"leaderValue"`
	Models      int       `json:"models"`
}

type Standing struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Pinned bool   `json:"pinned,omitempty"`
	Chat   bool   `json:"chat"`
	// Hidden models have no account that can use them and are not in use.
	Hidden bool           `json:"hidden,omitempty"`
	Access access.Summary `json:"access"`
	// CostPosition is 1 for the cheapest; models of equal cost share it.
	CostPosition int                   `json:"costPosition"`
	Needs        map[string]NeedResult `json:"needs"`
}

type NeedResult struct {
	Position int `json:"position"` // 1 is the top
	// Closeness is 1 for the leader. It means nothing without evidence.
	Closeness float64    `json:"closeness,omitempty"`
	Evidence  []Evidence `json:"evidence,omitempty"`
}

// Rated reports whether any board of the need lists the model.
func (r NeedResult) Rated() bool { return len(r.Evidence) > 0 }

// Score is the closeness from 0 to 100.
func (r NeedResult) Score() int { return int(math.Round(100 * max(0, r.Closeness))) }

// Evidence is one board's opinion. RatedAs names the entry it comes from.
type Evidence struct {
	Board     string  `json:"board"`
	RatedAs   string  `json:"ratedAs"`
	Value     float64 `json:"value"`
	Closeness float64 `json:"closeness"`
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
			item.ID, item.Label = definition.id, definition.label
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
		standing := Standing{ID: model.ID, Name: model.Name, Pinned: slices.Contains(pins, model.ID), Hidden: model.Hidden, Access: model.Access, Needs: map[string]NeedResult{}}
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
				result = rate(key, need.Boards, boards)
			}
			standing.Needs[need.ID] = result
		}
		view.Models = append(view.Models, standing)
	}
	for _, need := range Needs {
		place(view.Models, vendors, pins, need.ID)
	}
	placeCost(view.Models)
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

func rate(key string, measuredBy []string, boards []board) NeedResult {
	var result NeedResult
	var values []float64
	for _, item := range boards {
		if !slices.Contains(measuredBy, item.id) {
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
	return result
}

func rounded(value float64) float64 { return math.Round(value*1000) / 1000 }

// place numbers the models for one need by ability alone.
func place(models []Standing, vendors, pins []string, need string) {
	strongest := map[string]float64{}
	for index, model := range models {
		if result := model.Needs[need]; result.Rated() {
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
		case !model.Needs[need].Rated():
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

// placeCost numbers the models from cheapest to dearest. Equal costs share a
// number, so another order can decide between them.
func placeCost(models []Standing) {
	compare := func(a, b access.Summary) int { return access.Compare(a.Class, a.Price, b.Class, b.Price) }
	order := make([]int, len(models))
	for index := range order {
		order[index] = index
	}
	slices.SortFunc(order, func(i, j int) int { return compare(models[i].Access, models[j].Access) })
	rank := 0
	for position, index := range order {
		if position == 0 || compare(models[order[position-1]].Access, models[index].Access) != 0 {
			rank++
		}
		models[index].CostPosition = rank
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
