package gridview

// A finding's history (h in the findings view): its replace chain and every
// change aimed at it, drawn as a page like the report reader.

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

type historyMsg struct {
	id    string
	lines []string
	err   error
}

// canHistory says h works: the source is a Historian and the selected
// finding has an id.
func (m *Model) canHistory() bool {
	if _, ok := m.src.(Historian); !ok {
		return false
	}
	it, ok := m.selected()
	return ok && it.ID != ""
}

// openHistory asks the source for the selected finding's history.
func (m *Model) openHistory() tea.Cmd {
	hs, ok := m.src.(Historian)
	if !ok || !m.canHistory() {
		return nil
	}
	it, _ := m.selected()
	m.note = "reading its history…"
	ctx, id := m.ctx, it.ID
	return func() tea.Msg {
		lines, err := hs.History(ctx, id)
		return historyMsg{id, lines, err}
	}
}

func (m *Model) historyOpened(msg historyMsg) {
	if it, ok := m.selected(); !ok || !m.inList || m.detail != nil || it.ID != msg.id {
		return // the user left the list or moved on while it was read
	}
	m.note = ""
	if msg.err != nil {
		m.note = "history: " + msg.err.Error()
		return
	}
	// R closes it too, as it closes the report; h is the findings' key.
	m.reader = &reader{title: "History of " + msg.id, text: strings.Join(msg.lines, "\n"), key: "R"}
}
