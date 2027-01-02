package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/fm39hz/gobroom/internal/control"
)

// modelChoice says which Physical models a person wants to see. The task and
// the cost are separate questions: neither answer changes the other. The zero
// value shows every model some account can use, best at the first task first.
type modelChoice struct {
	Task          string  `json:"task,omitempty"`
	NoFree        bool    `json:"noFree,omitempty"`
	NoPlan        bool    `json:"noPlan,omitempty"`
	NoPaid        bool    `json:"noPaid,omitempty"`
	NoUnpriced    bool    `json:"noUnpriced,omitempty"`
	Unusable      bool    `json:"unusable,omitempty"`   // also show models no account can use
	PriceLimit    float64 `json:"priceLimit,omitempty"` // USD per million tokens; 0 is no limit
	CheapestFirst bool    `json:"cheapestFirst,omitempty"`
}

var priceLimits = []float64{0, 1, 3, 10, 30}

func (c modelChoice) allows(model control.ModelStanding) bool {
	if model.Pinned {
		return true
	}
	switch model.Access.Class {
	case control.AccessFree:
		return !c.NoFree
	case control.AccessPlan:
		return !c.NoPlan
	case control.AccessMetered:
		return !c.NoPaid && (c.PriceLimit == 0 || model.Access.Price.Typical() <= c.PriceLimit)
	case control.AccessUnknown:
		return !c.NoUnpriced
	}
	return c.Unusable || !model.Hidden
}

func loadModelChoice(path string) modelChoice {
	var choice modelChoice
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &choice) != nil || !slices.Contains(priceLimits, choice.PriceLimit) {
		return modelChoice{}
	}
	return choice
}

func (c modelChoice) save(path string) error {
	if path == "" {
		return nil
	}
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

// choosing is the state of the popup. The list behind it follows every change;
// before restores the list when the person backs out.
type choosing struct {
	before modelChoice
	cost   bool // the Cost tab is open instead of Task
	row    int  // cursor of the Cost tab; the Task tab's cursor is the choice
}

func (m *app) openModelChoice() {
	m.choosing = choosing{before: m.standings.choice, cost: !m.standings.ranked()}
	m.mode = modeModelChoice
}

// costOption is one row of the Cost tab.
type costOption struct {
	label  string
	change func(*modelChoice)
	value  func(modelChoice) string
}

func checkbox(on bool) string {
	if on {
		return "[x]"
	}
	return "[ ]"
}

func costOptions(count map[control.AccessClass]int, unusable int) []costOption {
	show := func(label string, models int, off func(*modelChoice) *bool) costOption {
		return costOption{
			label:  fmt.Sprintf("%-27s %4d", label, models),
			change: func(c *modelChoice) { *off(c) = !*off(c) },
			value:  func(c modelChoice) string { return checkbox(!*off(&c)) },
		}
	}
	return []costOption{
		show("Free", count[control.AccessFree], func(c *modelChoice) *bool { return &c.NoFree }),
		show("In a plan you have", count[control.AccessPlan], func(c *modelChoice) *bool { return &c.NoPlan }),
		show("Paid per token", count[control.AccessMetered], func(c *modelChoice) *bool { return &c.NoPaid }),
		show("Price unknown", count[control.AccessUnknown], func(c *modelChoice) *bool { return &c.NoUnpriced }),
		{
			label:  fmt.Sprintf("%-27s %4d", "No account of yours can use", unusable),
			change: func(c *modelChoice) { c.Unusable = !c.Unusable },
			value:  func(c modelChoice) string { return checkbox(c.Unusable) },
		},
		{
			label: "Price limit",
			change: func(c *modelChoice) {
				c.PriceLimit = priceLimits[(slices.Index(priceLimits, c.PriceLimit)+1)%len(priceLimits)]
			},
			value: func(c modelChoice) string {
				if c.PriceLimit == 0 {
					return "none"
				}
				return "$" + priceText(c.PriceLimit) + " per million tokens"
			},
		},
		{
			label:  "Order",
			change: func(c *modelChoice) { c.CheapestFirst = !c.CheapestFirst },
			value: func(c modelChoice) string {
				if c.CheapestFirst {
					return "cheapest first"
				}
				return "best at the task first"
			},
		},
	}
}

func (m *app) costOptions() []costOption {
	count, unusable := map[control.AccessClass]int{}, 0
	for _, model := range m.standings.view.Models {
		count[model.Access.Class]++
		if model.Hidden {
			unusable++
		}
	}
	return costOptions(count, unusable)
}

func (m *app) updateModelChoiceKey(msg tea.KeyPressMsg) tea.Cmd {
	choice, step := m.standings.choice, 0
	switch msg.String() {
	case "ctrl+c":
		return tea.Quit
	case "esc", "q":
		m.mode = modeBrowse
		choice = m.choosing.before
	case "enter", "s":
		m.mode = modeBrowse
		m.status = plural(len(m.standings.view.Models)-m.standings.left(), "model") + " shown"
		if err := choice.save(m.choiceFile); err != nil {
			m.status = "this choice will be lost when you quit · " + err.Error()
		}
		return nil
	case "tab", "shift+tab", "[", "]", "h", "l", "left", "right":
		m.choosing.cost = !m.choosing.cost
		return nil
	case "R":
		m.status = "downloading leaderboards…"
		return m.refreshStandings()
	case "j", "down":
		step = 1
	case "k", "up":
		step = -1
	case "space":
		if m.choosing.cost {
			m.costOptions()[m.choosing.row].change(&choice)
		}
	}
	if step != 0 && m.choosing.cost {
		m.choosing.row = min(max(0, m.choosing.row+step), len(m.costOptions())-1)
	} else if needs := m.standings.view.Needs; step != 0 && m.standings.ranked() {
		current := slices.IndexFunc(needs, func(need control.RankingNeed) bool { return need.ID == m.standings.need().ID })
		choice.Task = needs[min(max(0, current+step), len(needs)-1)].ID
	}
	if choice == m.standings.choice {
		return nil
	}
	m.standings.choice = choice
	for index := range m.panels {
		if m.panels[index].definition.view == "physical" {
			m.panels[index].list.GoToStart()
		}
	}
	return m.applyStandings()
}

func (m *app) renderModelChoice(width, height int) string {
	width = min(76, width)
	tabs := []string{"Task", "Cost"}
	open := 0
	content, keys := m.taskChoices(width-4), "j/k choose · tab cost · enter keep · esc undo"
	if m.choosing.cost {
		open = 1
		content, keys = m.costChoices(width-4), "j/k move · space change · tab task · enter keep · esc undo"
	}
	for index, tab := range tabs {
		if index == open {
			tabs[index] = accentStyle.Render(tab)
		} else {
			tabs[index] = muted.Render(tab)
		}
	}
	title := boldStyle.Render("Show models by") + "  " + strings.Join(tabs, muted.Render(" · "))
	return frame(title, strings.Join(content, "\n"), keys, width, min(height, modelChoiceRows(m)+2), true)
}

// modelChoiceRows keeps the popup the same size on both tabs and every row. A
// task's note takes up to three lines.
func modelChoiceRows(m *app) int {
	return max(len(m.standings.view.Needs)+5, len(m.costChoices(72)))
}

func choiceRow(text string, current bool, width int) string {
	if current {
		return selectedStyle.Render(fitLine("› "+text, width))
	}
	return "  " + text
}

func (m *app) taskChoices(width int) []string {
	s := m.standings
	if !s.ranked() {
		return []string{"No scores yet. Press R to download the public leaderboards."}
	}
	chosen := s.need()
	rows := []string{muted.Render(fitLine(fmt.Sprintf("  %-26s %5s   %s", "What are they for?", "rated", "best shown"), width))}
	for _, need := range s.view.Needs {
		rated, best := 0, control.ModelStanding{}
		for _, model := range s.view.Models {
			result := model.Needs[need.ID]
			if !result.Rated() || !s.choice.allows(model) {
				continue
			}
			rated++
			if best.ID == "" || result.Closeness > best.Needs[need.ID].Closeness {
				best = model
			}
		}
		rows = append(rows, choiceRow(fmt.Sprintf("%-26s %5d   %s", need.Label, rated, best.Name), need.ID == chosen.ID, width))
	}
	var sources []string
	for _, board := range s.view.Boards {
		if slices.Contains(chosen.Boards, board.ID) {
			sources = append(sources, board.Label)
		}
	}
	note := plainStyle.Width(width).Render("Scores run to 100, the best model on the leaderboards: " + strings.Join(sources, ", ") + ".")
	rows = append(rows, "")
	for _, line := range strings.Split(note, "\n") {
		rows = append(rows, muted.Render(line))
	}
	return rows
}

func (m *app) costChoices(width int) []string {
	rows := []string{muted.Render("Which ones may appear?")}
	for index, option := range m.costOptions() {
		text := option.value(m.standings.choice) + " " + option.label
		if index >= 5 {
			text = fmt.Sprintf("%-12s %s", option.label, option.value(m.standings.choice))
		}
		if index == 5 {
			rows = append(rows, "")
		}
		rows = append(rows, choiceRow(text, index == m.choosing.row, width))
	}
	return append(rows, "", muted.Render("The limit counts three input tokens for each output token."), muted.Render("Pinned models always appear. Routing does not change."))
}
