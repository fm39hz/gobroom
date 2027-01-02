package tui

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/fm39hz/gobroom/internal/control"
)

// standings holds the daemon's ranking of Physical models and how the person
// wants to see it.
type standings struct {
	view   control.ModelStandings
	byID   map[string]control.ModelStanding
	epoch  int // counts loads
	choice modelChoice
}

type standingsMsg struct {
	result control.StandingsRefresh
	err    error
}

func (s *standings) load(raw json.RawMessage) error {
	var view control.ModelStandings
	if err := json.Unmarshal(raw, &view); err != nil {
		return err
	}
	s.epoch++
	s.view, s.byID = view, make(map[string]control.ModelStanding, len(view.Models))
	for _, model := range view.Models {
		s.byID[model.ID] = model
	}
	return nil
}

// ranked reports whether any leaderboard has been downloaded.
func (s standings) ranked() bool { return len(s.view.Boards) > 0 && len(s.view.Needs) > 0 }

// need is the chosen task, or the first one.
func (s standings) need() control.RankingNeed {
	for _, need := range s.view.Needs {
		if need.ID == s.choice.Task {
			return need
		}
	}
	if len(s.view.Needs) > 0 {
		return s.view.Needs[0]
	}
	return control.RankingNeed{}
}

// label names what the list is ordered by.
func (s standings) label() string {
	switch {
	case s.choice.CheapestFirst:
		return "Cost"
	case s.ranked():
		return s.need().Label
	}
	return ""
}

// order places a model by cost first when asked to, then by ability.
func (s standings) order(item entry) (cost, ability int) {
	value, ok := item.payload.(physicalModel)
	model, known := s.byID[value.ID]
	if !ok || !known {
		return math.MaxInt, math.MaxInt // newer than the ranking
	}
	if s.choice.CheapestFirst && !model.Pinned {
		cost = model.CostPosition
	}
	if s.ranked() || model.Pinned {
		ability = model.Needs[s.need().ID].Position
	}
	return cost, ability
}

// sort applies the chosen order. Models the cost choice leaves out come last, so
// a picker that shows them anyway does not offer them first.
func (s standings) sort(physical []entry) {
	slices.SortStableFunc(physical, func(a, b entry) int {
		if a.pinned != b.pinned {
			return map[bool]int{true: -1, false: 1}[a.pinned]
		}
		if first, second := s.shows(a), s.shows(b); first != second {
			return map[bool]int{true: -1, false: 1}[first]
		}
		costA, abilityA := s.order(a)
		costB, abilityB := s.order(b)
		return cmp.Or(cmp.Compare(costA, costB), cmp.Compare(abilityA, abilityB), strings.Compare(a.title, b.title))
	})
}

// inUseFirst makes an unranked catalog of hundreds of names useful.
func (s standings) inUseFirst(physical []entry) {
	if s.ranked() || s.choice.CheapestFirst {
		return
	}
	group := func(item entry) int {
		switch {
		case item.pinned:
			return 0
		case item.inUse:
			return 1
		}
		return 2
	}
	slices.SortStableFunc(physical, func(a, b entry) int { return cmp.Compare(group(a), group(b)) })
}

// shows reports whether the cost choice lets a model into the list. Pinned
// models always stay.
func (s standings) shows(item entry) bool {
	value, ok := item.payload.(physicalModel)
	model, known := s.byID[value.ID]
	return !ok || !known || s.choice.allows(model)
}

func (s standings) visible(physical []entry) []entry {
	return slices.DeleteFunc(physical, func(item entry) bool { return !s.shows(item) })
}

// left counts the models the cost choice leaves out.
func (s standings) left() int {
	count := 0
	for _, model := range s.view.Models {
		if !s.choice.allows(model) {
			count++
		}
	}
	return count
}

// costText is a model's cost in a few words; a price is input/output in USD per
// million tokens.
func costText(class control.AccessClass, price *control.AccessPrice) string {
	switch class {
	case control.AccessFree:
		return "free"
	case control.AccessPlan:
		return "in plan"
	case control.AccessLocked:
		return "locked"
	case control.AccessUnknown:
		return "price unknown"
	case control.AccessMetered:
		if price == nil {
			return "paid"
		}
		return "$" + priceText(price.Input) + "/" + priceText(price.Output)
	}
	return ""
}

func priceText(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}

func waitText(until *time.Time) string {
	if until == nil {
		return "out of quota"
	}
	layout := "15:04"
	if time.Until(*until) > 20*time.Hour {
		layout = "Jan 2 15:04"
	}
	return "out of quota until " + until.Local().Format(layout)
}

// costReport lists what each account would charge, cheapest first.
func (s standings) costReport(r *report, id string, routes map[string]entry) {
	offers := s.byID[id].Access.Offers
	if len(offers) == 0 {
		return
	}
	r.section("Cost · USD per million tokens, input/output")
	for _, offer := range offers {
		name := offer.RouteID
		if row, ok := routes[offer.RouteID]; ok {
			name = row.title
			if route, ok := row.payload.(discoveredRoute); ok {
				for _, account := range route.ConnectionAvailability {
					if account.ConnectionID == offer.ConnectionID {
						name += " · " + account.ConnectionName
					}
				}
			}
		}
		r.row(costText(offer.Class, offer.Price), name)
		price := ""
		if offer.Class != control.AccessMetered && offer.Price != nil && !offer.Price.Zero() {
			price = costText(control.AccessMetered, offer.Price)
		}
		r.quiet("   " + join(price, offer.Reason, when(offer.Waiting, waitText(offer.Until))))
	}
}

// annotate shows a model's standing on its row.
func (s standings) annotate(item *entry, id string) {
	model, ok := s.byID[id]
	if !ok {
		return
	}
	item.pinned = model.Pinned
	item.summary = join(costText(model.Access.Class, model.Access.Price), when(model.Access.Waiting, waitText(model.Access.Until)), item.summary)
	result := model.Needs[s.need().ID]
	score := fmt.Sprintf("%3d", result.Score())
	switch {
	case model.Pinned:
		item.mark = "  ★"
		item.summary = join(when(result.Rated(), "score "+strings.TrimSpace(score)), item.summary)
	case !s.ranked():
	case !model.Chat:
		item.mark = "   "
		item.summary = join("not a chat model", item.summary)
	case !result.Rated():
		item.mark = "  –"
		item.summary = join("unrated", item.summary)
	default:
		item.mark = score
	}
}

// report says where a model stands and which leaderboards say so.
func (s standings) report(r *report, id string) {
	model, ok := s.byID[id]
	if !ok || !s.ranked() && !model.Pinned {
		return
	}
	r.section("Ranking")
	if model.Pinned {
		r.line("Pinned to the top by you")
	}
	if !s.ranked() {
		return
	}
	if !model.Chat {
		r.line("Not a chat model · listed last, never rated")
		return
	}
	boards := make(map[string]control.RankingBoard, len(s.view.Boards))
	for _, board := range s.view.Boards {
		boards[board.ID] = board
	}
	chosen := s.need()
	result := model.Needs[chosen.ID]
	r.row(chosen.Label, scoreLine(result))
	var credits []string
	for _, evidence := range result.Evidence {
		board := boards[evidence.Board]
		r.line(fmt.Sprintf("   %-22s %s of %s · %s", board.Label, scoreText(evidence.Value), scoreText(board.LeaderValue), evidence.RatedAs))
		day := board.PublishedAt
		if day == "" {
			day = "fetched " + board.FetchedAt.Local().Format(time.DateOnly)
		}
		if credit := join(board.Attribution, day); !slices.Contains(credits, credit) {
			credits = append(credits, credit)
		}
	}
	for _, credit := range credits {
		r.quiet(credit)
	}
	r.section("Other tasks")
	for _, need := range s.view.Needs {
		if need.ID != chosen.ID {
			r.row(need.Label, scoreLine(model.Needs[need.ID]))
		}
	}
}

func scoreLine(result control.NeedResult) string {
	switch count := len(result.Evidence); count {
	case 0:
		return "unrated"
	case 1:
		return fmt.Sprintf("%d of 100 · one leaderboard", result.Score())
	default:
		return fmt.Sprintf("%d of 100 · median of %d leaderboards", result.Score(), count)
	}
}

func scoreText(value float64) string {
	if math.Abs(value) < 10 {
		return strconv.FormatFloat(value, 'f', 2, 64)
	}
	return strconv.FormatFloat(value, 'f', 0, 64)
}

// applyStandings redraws the lists that follow the ranking. A cursor still at
// the top stays there instead of following its row down the new order.
func (m *app) applyStandings() tea.Cmd {
	var cmds []tea.Cmd
	for index := range m.panels {
		view := m.panels[index].definition.view
		if view != "physical" && view != "combos" || !m.panelReady(index) {
			continue
		}
		top := m.panels[index].list.Index() == 0
		cmds = append(cmds, m.rebuildDashboardPane(index))
		if top {
			m.panels[index].list.GoToStart()
		}
	}
	if m.workspace != nil {
		m.syncWorkspace()
	}
	m.syncDetail()
	return tea.Batch(cmds...)
}

func (m *app) togglePin() tea.Cmd {
	selected := m.selectedEntry()
	if selected == nil {
		return nil
	}
	value, ok := selected.payload.(physicalModel)
	if !ok {
		return nil
	}
	return invoke(m, control.PhysicalModelsPin, control.PinParams{ID: value.ID, Pinned: !selected.pinned})
}

// refreshStandings downloads the leaderboards beside other work: it may take a
// while, so it reports through the status line and never closes a form.
func (m *app) refreshStandings() tea.Cmd {
	path := m.ipcPath
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
		defer cancel()
		result, err := control.Call(ctx, path, control.PhysicalModelsRefreshStandings, control.None{})
		return standingsMsg{result: result, err: err}
	}
}

func standingsSummary(message standingsMsg) string {
	if message.err != nil {
		return "rankings not updated · " + message.err.Error()
	}
	boards, failed := 0, []string{}
	for _, source := range message.result.Sources {
		if source.Error != "" {
			failed = append(failed, source.ID)
			continue
		}
		boards += source.Boards
	}
	accounts, unread := 0, []string{}
	for _, account := range message.result.Accounts {
		if account.Error != "" {
			unread = append(unread, account.Name)
			continue
		}
		accounts++
	}
	return join(plural(boards, "leaderboard")+" updated", when(accounts > 0, plural(accounts, "account balance")+" read"), when(len(unread) > 0, "no balance from "+strings.Join(unread, ", ")), when(len(failed) > 0, strings.Join(failed, ", ")+" failed, its earlier data stays"))
}
