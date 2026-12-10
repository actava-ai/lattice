package gridview

// t on a unit that failed or ended without a result: run it once
// more, with an optional note for its next attempt, asked for on the help
// line as x asks for a dismiss's reason. On a line of the Failed list that
// stands for several units (one cause, or all that ended without a
// result) it runs them all, after one confirmation that says how many.
// The source does the work (Retrier); the next refresh shows the units
// queued or retrying.

import (
	"context"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// Retrier is a Source whose units can run again (t): a campaign's. units
// are one unit, or those a line of the Failed list stands for; the text
// is one line saying what was queued. The error says why not, such as a
// stopped campaign.
type Retrier interface {
	Retry(ctx context.Context, units []string, note string) (string, error)
}

type retriedMsg struct {
	text string
	err  error
}

// retryPick is what t runs again: one unit, or a Failed line's units, and
// the state they are in (Failed or Hollow), which words the question.
type retryPick struct {
	units []string
	state string
}

// canRetryState says a unit in state can run again.
func canRetryState(state string) bool { return state == Failed || state == Hollow }

// retryTarget is what t runs again: the line of the Failed list drawn
// selected (a click picked it, or the map is filtered to its units), one
// unit's or a group's; else the unit under the grid's cursor. Either must
// have failed or ended without a result.
func (m *Model) retryTarget() (retryPick, bool) {
	if _, ok := m.src.(Retrier); !ok || m.detail != nil || m.inList {
		return retryPick{}, false
	}
	if it, ok := m.selectedAlert(); ok {
		units := it.Units
		if len(units) < 2 {
			units = []string{it.Unit}
		}
		return retryPick{units, it.State}, canRetryState(it.State)
	}
	cells := m.visible()
	if m.layout().Per != 1 || m.cursor >= len(cells) {
		return retryPick{}, false
	}
	return retryPick{[]string{cells[m.cursor].ID}, cells[m.cursor].State}, canRetryState(cells[m.cursor].State)
}

// selectedAlert is the alerts line drawn selected: the one a click
// picked, else the group the map is filtered to.
func (m *Model) selectedAlert() (Item, bool) {
	if it, ok := m.pickedAlert(); ok {
		return it, true
	}
	if m.filterIDs == nil {
		return Item{}, false
	}
	i := slices.IndexFunc(m.snap.Alerts, func(it Item) bool { return m.alertKey(it) == m.filterKey })
	if i < 0 {
		return Item{}, false
	}
	return m.snap.Alerts[i], true
}

// askRetry starts the one-line note prompt for what t runs again.
func (m *Model) askRetry() {
	pick, ok := m.retryTarget()
	if !ok {
		return
	}
	m.askingRetry, m.retry, m.reason = true, pick, ""
	m.note = "" // the prompt needs the whole line
}

// retryKey takes a key while the note is asked for: ⏎ retries, with the
// note when one was typed; esc cancels.
func (m *Model) retryKey(k string) tea.Cmd {
	switch k {
	case "esc":
		m.askingRetry, m.retry, m.reason = false, retryPick{}, ""
	case "enter":
		pick, note := m.retry, strings.TrimSpace(m.reason)
		m.askingRetry, m.retry, m.reason = false, retryPick{}, ""
		return m.writeRetry(pick, note)
	default:
		m.editReason(k)
	}
	return nil
}

// writeRetry asks the source to run the picked units again.
func (m *Model) writeRetry(pick retryPick, note string) tea.Cmd {
	rt, ok := m.src.(Retrier)
	if !ok || len(pick.units) == 0 {
		return nil
	}
	ctx := m.ctx
	m.note = "retrying " + pick.name() + "…"
	return func() tea.Msg {
		text, err := rt.Retry(ctx, pick.units, note)
		return retriedMsg{text, err}
	}
}

// retried shows what the retry did and refreshes, so the cells show it.
func (m *Model) retried(msg retriedMsg) tea.Cmd {
	m.note = msg.text
	if msg.err != nil {
		m.note = msg.err.Error()
	}
	return m.fetch()
}

// name is the unit's name, or how many units: "70 units".
func (p retryPick) name() string {
	if len(p.units) == 1 {
		return p.units[0]
	}
	return Count(len(p.units)) + " units"
}

// question is the prompt before the note. A group's does not repeat its
// cause: the selected line is right above it.
func (p retryPick) question() string {
	switch {
	case len(p.units) == 1:
		return "retry " + p.units[0] + ", note (optional): "
	case p.state == Hollow:
		return "retry " + p.name() + " with no result, note (optional): "
	}
	return "retry " + p.name() + " that failed the same way, note (optional): "
}

// retryPrompt is the help line while the note is asked for.
func (m *Model) retryPrompt() []hk {
	enter := "Enter retry"
	if n := len(m.retry.units); n > 1 {
		enter = "Enter retry all " + Count(n)
	}
	return []hk{{text: m.reasonPrompt(m.retry.question())}, {key: "enter", text: enter}, {key: "esc", text: "Esc cancel"}}
}

// retryHelp is the help bar's t while the selection can run again.
func (m *Model) retryHelp() []hk {
	pick, ok := m.retryTarget()
	switch {
	case !ok:
		return nil
	case len(pick.units) > 1:
		return []hk{{key: "t", text: "t retry " + pick.name()}}
	}
	return []hk{{key: "t", text: "t retry"}}
}
