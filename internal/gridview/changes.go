package gridview

// What's new: g on the map opens lattice's own changelog as a
// page, read and scrolled like the report; esc or q goes back. g is the
// map's only: in the findings and on every page it goes to the start.

import (
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	ailattice "github.com/actava-ai/lattice"
	"github.com/actava-ai/lattice/internal/whatsnew"
)

// changesTitle heads the what's new page.
const changesTitle = "What's new in lattice"

// changesHang is where an entry's wrapped rows start: past its date and
// its new mark ("2026-12-08  ✦  ").
const changesHang = len(whatsnew.DateLayout) + 5

// readChanges is the what's new list as `lattice changes` prints it, its
// new entries then marked seen; a test replaces it.
var readChanges = func() (string, error) {
	es := whatsnew.List(ailattice.Changelog, whatsnew.Repo())
	text := whatsnew.Text(whatsnew.Version(), es, whatsnew.NewIDs(es))
	return text, whatsnew.MarkSeen(es)
}

type changesMsg struct {
	text string
	err  error
}

// openChanges reads what's new into the reader.
func (m *Model) openChanges() tea.Cmd {
	m.note = "reading what's new…"
	return func() tea.Msg {
		text, err := readChanges()
		return changesMsg{text, err}
	}
}

func (m *Model) changesOpened(msg changesMsg) {
	m.note = ""
	if msg.text == "" && msg.err != nil {
		m.note = "what's new: " + msg.err.Error()
		return
	}
	// An error marking them seen still shows the list: the marks stay new.
	m.reader = &reader{title: changesTitle, text: strings.TrimRight(msg.text, "\n"), hang: changesHang}
}

// flash says text on the help bar until a tick at least flashFor later
// takes it away: what a key that does nothing here says.
func (m *Model) flash(text string) {
	m.note, m.flashed, m.flashAt = text, text, m.clock()
}

// flashFor is the least time a flash stays.
const flashFor = 2 * time.Second

// unflash takes a flash away on a tick once it has been up flashFor; a
// note that took its place since stays.
func (m *Model) unflash() {
	if m.flashed == "" || m.clock().Sub(m.flashAt) < flashFor {
		return
	}
	if m.note == m.flashed {
		m.note = ""
	}
	m.flashed = ""
}
