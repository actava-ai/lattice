package gridview

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/theme"
)

// fitCell is a working unit 41 minutes into the 2 hours it is given.
func fitCell() Cell {
	return Cell{ID: "fit-005", State: Working, Ran: "41m", Limit: "2h", Line: "training epoch 3", Live: true}
}

// A tile's head says how long a running unit has run after its state's
// word. As the room beside the name shrinks, "of 2h" goes first, then the
// word, then the time; past its limit the time stands in place of the
// word, in the Waiting colour.
func TestHeadRightDropsInOrder(t *testing.T) {
	over := Cell{ID: "fit-005", State: Working, Ran: "2h12m", Limit: "2h", Over: true}
	noLimit := Cell{ID: "fit-005", State: Working, Ran: "41m"}
	for _, tc := range []struct {
		name string
		c    Cell
		free int
		want string
	}{
		{"all of it", fitCell(), 18, "working  41m of 2h"},
		{"no room for the limit", fitCell(), 17, "working  41m"},
		{"no room for the word", fitCell(), 11, "41m"},
		{"the time alone", fitCell(), 3, "41m"},
		{"nothing fits", fitCell(), 2, ""},
		{"no limit", noLimit, 40, "working  41m"},
		{"past its limit", over, 11, "2h12m of 2h"},
		{"past its limit, narrow", over, 10, "2h12m"},
		{"not running", Cell{ID: "fit-005", State: Done}, 40, "done"},
		{"not running, narrow", Cell{ID: "fit-005", State: Done}, 3, ""},
	} {
		if got := ansi.Strip(headRight(tc.c, tc.free)); got != tc.want {
			t.Errorf("%s: headRight(%d) = %q, want %q", tc.name, tc.free, got, tc.want)
		}
	}
	if fitCell().clockColor() != theme.Subtext0 || over.clockColor() != theme.Waiting {
		t.Errorf("clock colours: in time %q, past its limit %q", fitCell().clockColor(), over.clockColor())
	}
}

// The tile itself: a wide one shows the word and the whole time, a small
// one the glyph, the name and the time.
func TestTileHeadShowsTheTime(t *testing.T) {
	m := sizedModel(t, Snapshot{Title: "Campaign c1", State: "running", Cells: []Cell{fitCell()}}, 120, 40)
	for _, tc := range []struct {
		cellW int
		want  string
	}{
		{44, "► fit-005" + strings.Repeat(" ", 14) + "working  41m of 2h"},
		{31, "► fit-005 working  41m of 2h"},
		{30, "► fit-005" + strings.Repeat(" ", 6) + "working  41m"},
		{25, "► fit-005 working  41m"},
		{24, "► fit-005" + strings.Repeat(" ", 9) + "41m"},
		{18, "► fit-005   41m"},
	} {
		tile := m.tile(fitCell(), Layout{Mode: ModeTile, Per: 1, CellW: tc.cellW, TileH: 6}, false)
		head := strings.Split(ansi.Strip(tile), "\n")[1]
		if got := strings.Trim(head, "│ "); got != tc.want {
			t.Errorf("tile %d wide: head %q, want %q", tc.cellW, got, tc.want)
		}
	}
}

// lineCells are twelve units, one working and one with background work.
func lineCells() []Cell {
	var cells []Cell
	for i := range 12 {
		cells = append(cells, Cell{ID: fmt.Sprintf("fit-%03d", i+1), State: Done, Line: "binding energy -9.1"})
	}
	cells[4] = fitCell()
	cells[5] = Cell{ID: "fit-006", State: Background, Ran: "5m", Limit: "2h", Line: "python train.py"}
	return cells
}

// A line per unit has a time column after the state word; a unit that is
// not running leaves it empty, one past its limit keeps its word beside
// its time, and a narrow screen drops "of 2h" before the unit's latest
// line is squeezed out.
func TestLineShowsTheTime(t *testing.T) {
	cells := lineCells()
	lay := Layout{Mode: ModeLine, Per: 1, Rows: len(cells), Cells: len(cells)}
	m := sizedModel(t, Snapshot{Title: "Campaign c1", State: "running", Cells: cells}, 100, 30)
	lines := func() string { return ansi.Strip(m.lineGrid(lay, cells)) }
	for _, want := range []string{
		"► fit-005  working     41m of 2h  training epoch 3",
		"▷ fit-006  background  5m of 2h   python train.py",
		"■ fit-001  done" + strings.Repeat(" ", 19) + "binding energy -9.1",
	} {
		if out := lines(); !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	cells[5].Ran, cells[5].Over = "2h12m", true
	if out, want := lines(), "▷ fit-006  background  2h12m of 2h  python train.py"; !strings.Contains(out, want) {
		t.Errorf("past its limit: no %q in\n%s", want, out)
	}
	update(t, m, tea.WindowSizeMsg{Width: 52, Height: 30})
	if out, want := lines(), "► fit-005  working     41m    training epoch 3"; !strings.Contains(out, want) {
		t.Errorf("narrow: no %q in\n%s", want, out)
	}
}

// What runs under a unit's agent is said in its tile's bottom border,
// right-aligned; narrowing drops the process count, then the CPU, and the
// GPU last.
func TestUseBorder(t *testing.T) {
	c := Cell{ID: "fit-005", State: Working, Use: "3 processes, 340% CPU, GPU 92%"}
	for _, tc := range []struct {
		inW  int
		want string
	}{
		{37, "╰───── 3 processes, 340% CPU, GPU 92% ╯"},
		{33, "╰─ 3 processes, 340% CPU, GPU 92% ╯"},
		{32, "╰───────────── 340% CPU, GPU 92% ╯"},
		{20, "╰─ 340% CPU, GPU 92% ╯"},
		{19, "╰────────── GPU 92% ╯"},
		{10, "╰─ GPU 92% ╯"},
		{9, ""},
	} {
		got := ansi.Strip(useBorder(c, lipgloss.RoundedBorder(), theme.Working, tc.inW))
		if got != tc.want {
			t.Errorf("inW %d: border %q, want %q", tc.inW, got, tc.want)
		}
		if got != "" && lipgloss.Width(got) != tc.inW+2 {
			t.Errorf("inW %d: border is %d wide, want %d", tc.inW, lipgloss.Width(got), tc.inW+2)
		}
	}
	if got := useBorder(Cell{ID: "fit-005", State: Working}, lipgloss.RoundedBorder(), theme.Working, 37); got != "" {
		t.Errorf("a unit with nothing under it: border %q", got)
	}
	// A use whose process has no name starts with no comma.
	noName := Cell{ID: "fit-005", State: Working, Use: ", 2 processes, 180% CPU"}
	if got := ansi.Strip(useBorder(noName, lipgloss.RoundedBorder(), theme.Working, 26)); got != "╰─── 2 processes, 180% CPU ╯" {
		t.Errorf("a use with no process name: border %q", got)
	}
}

// A boxed tile draws that border and keeps every row of its screen; a
// tile without a border and a line per unit show none.
func TestTileShowsWhatItsWorkUses(t *testing.T) {
	c := fitCell()
	c.Use = "3 processes, 340% CPU, GPU 92%"
	m := sizedModel(t, Snapshot{Title: "Campaign c1", State: "running", Cells: []Cell{c}}, 120, 40)
	boxed := strings.Split(ansi.Strip(m.tile(c, Layout{Mode: ModeTile, Per: 1, CellW: 40, TileH: 6}, false)), "\n")
	if got := strings.TrimSpace(boxed[len(boxed)-1]); len(boxed) != 6 || got != "└───── 3 processes, 340% CPU, GPU 92% ┘" { // square, as every box
		t.Errorf("boxed tile of %d rows ends %q", len(boxed), got)
	}
	if !strings.Contains(boxed[2], "training epoch 3") {
		t.Errorf("the tile's line gave way to the border: %q", boxed)
	}
	if cursor := ansi.Strip(m.tile(c, Layout{Mode: ModeTile, Per: 1, CellW: 40, TileH: 6}, true)); !strings.Contains(cursor, "┗━━━━━ 3 processes, 340% CPU, GPU 92% ┛") {
		t.Errorf("the cursor's tile lost it:\n%s", cursor)
	}
	if plain := ansi.Strip(m.tile(c, Layout{Mode: ModeTile, Per: 1, CellW: 40, TileH: 3}, false)); strings.Contains(plain, "CPU") {
		t.Errorf("a tile without a border shows it:\n%s", plain)
	}
	cells := lineCells()
	cells[4].Use = c.Use
	if out := ansi.Strip(m.lineGrid(Layout{Mode: ModeLine, Per: 1, Rows: len(cells), Cells: len(cells)}, cells)); strings.Contains(out, "CPU") {
		t.Errorf("a line per unit shows it:\n%s", out)
	}
}

// A unit between turns says what its work uses in its line, so its border
// does not say it again; when its tile shows its screen in place of that
// line, the border is where it is said.
func TestBackgroundTileSaysItsUseOnce(t *testing.T) {
	const use = "3 processes, 340% CPU, GPU 92%"
	c := Cell{ID: "fit-006", Agent: "c1-fit-006-1", State: Background, Live: true, Use: use, Line: "python train.py, 3 processes, 340% CPU, GPU 92%"}
	m := sizedModel(t, Snapshot{Title: "Campaign c1", State: "running", Cells: []Cell{c}}, 120, 40)
	lay := Layout{Mode: ModeTile, Per: 1, CellW: 60, TileH: 7}
	m.tails = nil
	if out := ansi.Strip(m.tile(c, lay, false)); strings.Count(out, "340% CPU") != 1 || strings.Contains(out, "─ "+use+" ╯") {
		t.Errorf("a tile showing its line says its use %d times:\n%s", strings.Count(out, "340% CPU"), out)
	}
	m.tails = tailsMsg{c.Agent: "epoch 3 of 10\nloss 0.41\n"}
	out := ansi.Strip(m.tile(c, lay, false))
	if strings.Count(out, "340% CPU") != 1 || !strings.Contains(out, "─ "+use+" ┘") || !strings.Contains(out, "loss 0.41") {
		t.Errorf("a tile showing its screen says its use %d times:\n%s", strings.Count(out, "340% CPU"), out)
	}
}

// An opened unit keeps a line of its own under its state line while its
// log scrolls: how long it has run and what runs under it.
func TestUnitViewPinsWhatRunsNow(t *testing.T) {
	const state = "running · attempt 1 · $0.100 · pod c1-w001"
	const now = "41m of 2h. Under it now: python train.py, 3 processes, 340% CPU, GPU 92%"
	src := &stepSource{fakeSource: fakeSource{snap: endedSnapshot()}, log: stepLog(100), live: true}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 100, Height: 30}, snapMsg{s: src.snap})
	_, cmd := m.key("enter")
	update(t, m, cmd())
	m.detail.Lines, m.detail.Now = []string{state}, now
	rows := strings.Split(ansi.Strip(m.View()), "\n")
	if len(rows) != 30 || strings.TrimSpace(rows[1]) != state+" · log 12 s old" || strings.TrimSpace(rows[2]) != now {
		t.Errorf("rows under the title of %d:\n%q\n%q", len(rows), rows[1], rows[2])
	}
	if out := strings.Join(rows, "\n"); !strings.Contains(out, "result: done") {
		t.Errorf("the view no longer follows the end of the log:\n%s", out)
	}
}
