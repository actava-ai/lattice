package gridview

// x in the findings view: take the selected open finding off its agents'
// board with a reason, or put a dismissed one back with an optional one.
// The source does the writing (Dismisser, Restorer); the view
// asks for the reason on one line, as / asks for a search.

import (
	"context"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// Dismisser is a Source whose findings can be dismissed (x): a running
// campaign's. The error says why not, such as an ended campaign.
type Dismisser interface {
	Dismiss(ctx context.Context, id, reason string) (string, error)
}

// Restorer is a Source whose dismissed findings can be put back (x on one).
type Restorer interface {
	Restore(ctx context.Context, id, reason string) (string, error)
}

type dismissedMsg struct {
	id, text string
	err      error
}

// canDismiss says x dismisses: the source is a Dismisser and the selected
// finding is open and has an id.
func (m *Model) canDismiss() bool {
	if _, ok := m.src.(Dismisser); !ok {
		return false
	}
	it, ok := m.selected()
	return ok && it.ID != "" && it.Status == "" && m.live()
}

// canRestore says x restores: the source is a Restorer and the selected
// finding is a dismissed one.
func (m *Model) canRestore() bool {
	if _, ok := m.src.(Restorer); !ok {
		return false
	}
	it, ok := m.selected()
	return ok && it.ID != "" && it.Status == "dismissed" && m.live()
}

// live says the campaign has agents to reach: running, or its runner stopped.
func (m *Model) live() bool { return m.snap.State == "running" || m.snap.State == "runner stopped" }

// askReason starts the one-line reason prompt for the selected finding.
func (m *Model) askReason(restore bool) {
	it, _ := m.selected()
	m.dismissing, m.restoring, m.reason, m.dismissID = true, restore, "", it.ID
	m.note = "" // the prompt needs the whole line
}

// reasonPrompt is prefix, the typed reason and the cursor, fitted to the
// help line: a long reason loses its start, so the cursor stays in view.
func (m *Model) reasonPrompt(prefix string) string {
	room := max(m.w-2, 1)
	full := prefix + m.reason + "▏"
	over := ansi.StringWidth(full) - room
	if over <= 0 {
		return full
	}
	if avail := room - ansi.StringWidth(prefix) - 1; avail >= 2 {
		// a double-width rune cut in half can leave the result a cell too wide: cut on
		// one more cell until it fits
		cut := ansi.StringWidth(m.reason) - (avail - 1)
		out := ansi.TruncateLeft(m.reason, cut, "…")
		for ansi.StringWidth(out) > avail && cut < ansi.StringWidth(m.reason) {
			cut++
			out = ansi.TruncateLeft(m.reason, cut, "…")
		}
		return prefix + out + "▏"
	}
	return ansi.TruncateLeft(full, over+1, "…")
}

// dismissKey takes a key while the reason is asked for: ⏎ dismisses (an
// empty reason does nothing) or restores (it needs none), esc cancels.
func (m *Model) dismissKey(k string) tea.Cmd {
	switch k {
	case "esc":
		m.dismissing, m.restoring, m.reason, m.dismissID = false, false, "", ""
	case "enter":
		reason, id, restore := strings.TrimSpace(m.reason), m.dismissID, m.restoring
		m.dismissing, m.restoring, m.reason, m.dismissID = false, false, "", ""
		return m.writeChange(restore, id, reason)
	default:
		m.editReason(k)
	}
	return nil
}

// editReason types k into the one-line prompt's text (a reason or a note).
func (m *Model) editReason(k string) {
	switch k {
	case "backspace":
		if r := []rune(m.reason); len(r) > 0 {
			m.reason = string(r[:len(r)-1])
		}
	case "space":
		m.reason += " "
	default:
		if r := []rune(k); len(r) == 1 {
			m.reason += k
		}
	}
}

func (m *Model) dismissed(msg dismissedMsg) {
	m.note = msg.text
	if msg.err != nil {
		m.note = msg.err.Error()
	}
}

// writeChange asks the source to dismiss or restore finding id.
func (m *Model) writeChange(restore bool, id, reason string) tea.Cmd {
	ctx := m.ctx
	if restore {
		rs, ok := m.src.(Restorer)
		if !ok || id == "" {
			return nil
		}
		m.note = "restoring " + id + "…"
		return func() tea.Msg {
			text, err := rs.Restore(ctx, id, reason)
			return dismissedMsg{id, text, err}
		}
	}
	ds, ok := m.src.(Dismisser)
	if !ok || id == "" || reason == "" {
		return nil
	}
	m.note = "dismissing " + id + "…"
	return func() tea.Msg {
		text, err := ds.Dismiss(ctx, id, reason)
		return dismissedMsg{id, text, err}
	}
}
