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

// standings orders Physical models by the daemon's ranking for one need.
type standings struct {
	view  control.ModelStandings
	byID  map[string]control.ModelStanding
	need  int // index into view.Needs
	epoch int // counts loads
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
	if s.need >= len(view.Needs) {
		s.need = 0
	}
	return nil
}

// ranked reports whether any leaderboard has been downloaded.
func (s standings) ranked() bool { return len(s.view.Boards) > 0 && len(s.view.Needs) > 0 }

func (s standings) needID() string {
	if s.need < len(s.view.Needs) {
		return s.view.Needs[s.need].ID
	}
	return ""
}

func (s standings) label() string {
	if !s.ranked() {
		return ""
	}
	return s.view.Needs[s.need].Label
}

func (s standings) position(item entry) int {
	if value, ok := item.payload.(physicalModel); ok {
		if result, ok := s.byID[value.ID].Needs[s.needID()]; ok {
			return result.Position
		}
	}
	return math.MaxInt // newer than the ranking
}

// sort applies the daemon's order. Until a leaderboard is downloaded, names
// follow the pinned models.
func (s standings) sort(physical []entry) {
	slices.SortStableFunc(physical, func(a, b entry) int {
		if !s.ranked() && !a.pinned && !b.pinned {
			return strings.Compare(a.title, b.title)
		}
		return cmp.Or(cmp.Compare(s.position(a), s.position(b)), strings.Compare(a.title, b.title))
	})
}

// inUseFirst makes an unranked catalog of hundreds of names useful.
func (s standings) inUseFirst(physical []entry) {
	if s.ranked() {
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

// annotate shows a model's standing on its row.
func (s standings) annotate(item *entry, id string) {
	model, ok := s.byID[id]
	if !ok {
		return
	}
	item.pinned = model.Pinned
	result := model.Needs[s.needID()]
	switch {
	case model.Pinned:
		item.mark = "★"
		item.summary = join(when(result.Tier != "", "tier "+result.Tier), item.summary)
	case !s.ranked():
	case !model.Chat:
		item.mark = " "
		item.summary = join("not a chat model", item.summary)
	case result.Tier == "":
		item.mark = "–"
		item.summary = join("unrated", item.summary)
	default:
		item.mark = result.Tier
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
	var credits []string
	for _, need := range s.view.Needs {
		result := model.Needs[need.ID]
		if result.Tier == "" {
			r.row(need.Label, "unrated · on none of its leaderboards")
			continue
		}
		verdict := "tier " + result.Tier
		if count := len(result.Evidence); count > 1 {
			verdict += " · median of " + plural(count, "leaderboard")
		}
		r.row(need.Label, verdict)
		for _, evidence := range result.Evidence {
			board := boards[evidence.Board]
			r.line(fmt.Sprintf("   %-18s %s of %s · %s", board.Label, scoreText(evidence.Value), scoreText(board.LeaderValue), evidence.RatedAs))
			day := board.PublishedAt
			if day == "" {
				day = "fetched " + board.FetchedAt.Local().Format(time.DateOnly)
			}
			if credit := join(board.Attribution, day); !slices.Contains(credits, credit) {
				credits = append(credits, credit)
			}
		}
	}
	for _, credit := range credits {
		r.quiet(credit)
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

func (m *app) cycleNeed() tea.Cmd {
	if !m.standings.ranked() {
		m.status = "no ranking yet · R downloads the public leaderboards"
		return nil
	}
	m.standings.need = (m.standings.need + 1) % len(m.standings.view.Needs)
	m.active().list.GoToStart()
	m.status = "Physical models ordered for " + m.standings.label()
	return m.applyStandings()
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
	return join(plural(boards, "leaderboard")+" updated", when(len(failed) > 0, strings.Join(failed, ", ")+" failed, its earlier data stays"))
}
