package tui

import (
	"bytes"
	"context"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/fm39hz/gobroom/internal/control"
)

// The daemon says what changed and the TUI reads it again. Every read goes
// through fetch, which keeps one request per section in flight, so a burst of
// events costs at most one read after the running one.

const (
	fetchTimeout   = 12 * time.Second
	reconnectAfter = 2 * time.Second
)

type eventMsg struct {
	stream *control.EventStream
	event  control.Event
	err    error
}

type reconnectMsg struct{}

// listen waits for the next event, opening a stream first when there is none.
func (m *app) listen(stream *control.EventStream) tea.Cmd {
	path := m.ipcPath
	return func() tea.Msg {
		if stream == nil {
			opened, err := control.Events(context.Background(), path)
			if err != nil {
				return eventMsg{err: err}
			}
			stream = opened
		}
		event, err := stream.Next()
		if err != nil {
			stream.Close()
			return eventMsg{err: err}
		}
		return eventMsg{stream: stream, event: event}
	}
}

func (m *app) handleEvent(message eventMsg) tea.Cmd {
	if message.err != nil {
		retry := tea.Tick(reconnectAfter, func(time.Time) tea.Msg { return reconnectMsg{} })
		if !m.started {
			// Without events the TUI still works as far as the daemon answers.
			m.started = true
			return tea.Batch(m.fetchAll(), retry)
		}
		if m.live {
			m.live = false
			m.status = "daemon connection lost · trying again"
		}
		return retry
	}
	if m.started && !m.live {
		m.status = "connected to the daemon · changes appear by themselves"
	}
	m.started, m.live = true, true
	commands := []tea.Cmd{m.listen(message.stream)}
	if slices.Contains(message.event.Topics, control.TopicSetup) {
		// Kept for later when the sign-in is still being started or submitted.
		m.setupChanged = true
		commands = append(commands, m.setupPoll())
	}
	if len(message.event.Topics) == len(control.Topics) {
		return tea.Batch(append(commands, m.fetchAll())...)
	}
	for _, item := range sections {
		if item.topic == "" || !slices.Contains(message.event.Topics, item.topic) {
			continue
		}
		if !m.onScreen(item.id) {
			m.stale[item.id] = true
			continue
		}
		commands = append(commands, m.fetch(item.id))
	}
	return tea.Batch(commands...)
}

func (m *app) fetchAll() tea.Cmd {
	commands := make([]tea.Cmd, 0, len(sections))
	for _, item := range sections {
		commands = append(commands, m.fetch(item.id))
	}
	return tea.Batch(commands...)
}

// onScreen reports whether a section is drawn now. Only sections that change
// with every request are worth holding back until their tab opens.
func (m *app) onScreen(id sectionID) bool {
	switch id {
	case sectionHealth, sectionQuota, sectionUsage, sectionLogs:
	default:
		return true
	}
	for block, tab := range m.activeTabs {
		if slices.Contains(m.panels[m.contextIndex(block, tab)].definition.sources, id) {
			return true
		}
	}
	return false
}

// catchUp reads what changed while the opened tab was hidden.
func (m *app) catchUp() tea.Cmd {
	var commands []tea.Cmd
	for _, id := range m.active().definition.sources {
		if m.stale[id] {
			commands = append(commands, m.fetch(id))
		}
	}
	return tea.Batch(commands...)
}

// claimFetch reports whether a section may be read now. While a read is running
// it remembers that the answer will be old already.
func (m *app) claimFetch(id sectionID) bool {
	if started, running := m.fetching[id]; running && time.Since(started) < fetchTimeout {
		m.stale[id] = true
		return false
	}
	m.fetching[id] = time.Now()
	delete(m.stale, id)
	return true
}

// settleFetch ends a read and repeats it if something changed meanwhile.
func (m *app) settleFetch(id sectionID) tea.Cmd {
	if _, running := m.fetching[id]; !running {
		return nil
	}
	delete(m.fetching, id)
	if m.stale[id] && m.onScreen(id) {
		return m.fetch(id)
	}
	return nil
}

// unchanged reports whether an answer repeats what is already shown.
func (m *app) unchanged(message fetchMsg) bool {
	if message.err != nil || len(m.raw[message.section]) == 0 || !bytes.Equal(m.raw[message.section], message.result) {
		return false
	}
	return !slices.ContainsFunc(m.panelsForResource(message.section), func(index int) bool {
		return m.panels[index].loading || m.panels[index].err != ""
	})
}
