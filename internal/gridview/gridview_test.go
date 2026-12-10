package gridview

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/theme"
)

func TestFit(t *testing.T) {
	for _, tc := range []struct {
		n, nameW, w, h int
		want           Layout
	}{
		// A few units: wide tiles, two rows of three.
		{6, 7, 120, 30, Layout{Mode: ModeTile, Per: 1, CellW: 40, TileH: 14, Cols: 3, Rows: 2, Cells: 6}},
		// Too short for boxed tiles: a name each, packed into as many
		// columns as fit (7 for the name, 2 for the glyph, 2 between).
		// Too short for boxed tiles, but a line each fits: a line each.
		{10, 7, 100, 10, Layout{Mode: ModeLine, Per: 1, CellW: 100, TileH: 1, Cols: 1, Rows: 10, Cells: 10}},
		{10, 7, 100, 9, Layout{Mode: ModeRow, Per: 1, CellW: 11, TileH: 1, Cols: 9, Rows: 2, Cells: 10}},
		{100, 7, 200, 40, Layout{Mode: ModeRow, Per: 1, CellW: 11, TileH: 1, Cols: 18, Rows: 6, Cells: 100}},
		{300, 7, 100, 40, Layout{Mode: ModeRow, Per: 1, CellW: 11, TileH: 1, Cols: 9, Rows: 34, Cells: 300}},
		// Long names that do not fit as rows: chips, their short names.
		{300, 20, 100, 40, Layout{Mode: ModeChip, Per: 1, CellW: ChipW, TileH: 1, Cols: 11, Rows: 28, Cells: 300}},
		{300, 7, 100, 20, Layout{Mode: ModeDot, Per: 1, CellW: 2, TileH: 1, Cols: 50, Rows: 6, Cells: 300}},
		{600, 7, 100, 10, Layout{Mode: ModeDot, Per: 1, CellW: 1, TileH: 1, Cols: 100, Rows: 6, Cells: 600}},
		{10000, 7, 100, 20, Layout{Mode: ModeDot, Per: 5, CellW: 1, TileH: 1, Cols: 100, Rows: 20, Cells: 2000}},
		{10001, 7, 100, 20, Layout{Mode: ModeDot, Per: 6, CellW: 1, TileH: 1, Cols: 100, Rows: 17, Cells: 1667}},
	} {
		got := Fit(tc.n, tc.nameW, tc.w, tc.h)
		if got != tc.want {
			t.Errorf("Fit(%d, %d, %d, %d) = %+v, want %+v", tc.n, tc.nameW, tc.w, tc.h, got, tc.want)
		}
		if got.Rows*got.TileH > tc.h || got.Cols*got.CellW > tc.w {
			t.Errorf("Fit(%d) needs %dx%d of %dx%d", tc.n, got.Cols*got.CellW, got.Rows*got.TileH, tc.w, tc.h)
		}
	}
}

func TestShortID(t *testing.T) {
	for id, want := range map[string]string{"method-042": "042", "pi-007": "007", "summary": "summa", "u-00001": "00001", "x-": "x-"} {
		if got := ShortID(id, 5); got != want {
			t.Errorf("ShortID(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestBucketShowsTheMostUrgent(t *testing.T) {
	cells := []Cell{{ID: "a", State: Done}, {ID: "b", State: Working}, {ID: "c", State: Done}, {ID: "d", State: Queued}, {ID: "e", State: Failed}, {ID: "f", State: Done}, {ID: "g", State: Done}}
	got := Bucket(cells, 3)
	if len(got) != 3 || got[0] != (Cell{ID: "a", State: Working}) || got[1] != (Cell{ID: "d", State: Failed}) || got[2] != (Cell{ID: "g", State: Done}) {
		t.Fatalf("Bucket = %+v", got)
	}
}

// Every state has a glyph of its own, colour aside:
// working ► is not done ■.
func TestEveryStateHasItsOwnGlyph(t *testing.T) {
	seen := map[string]string{}
	for _, s := range Order {
		lk, ok := looks[s]
		if !ok || lk.Glyph == "" || lk.Word == "" {
			t.Fatalf("state %s has no look", s)
		}
		if other, dup := seen[lk.Glyph]; dup {
			t.Errorf("%s and %s share the glyph %s", s, other, lk.Glyph)
		}
		seen[lk.Glyph] = s
	}
}

func TestCount(t *testing.T) {
	for n, want := range map[int]string{0: "0", 999: "999", 1000: "1,000", 18340: "18,340", 1234567: "1,234,567", -1800: "-1,800"} {
		if got := Count(n); got != want {
			t.Errorf("Count(%d) = %q, want %q", n, got, want)
		}
	}
}

type fakeSource struct{ snap Snapshot }

func (f *fakeSource) Snapshot(context.Context) (Snapshot, error) { return f.snap, nil }
func (f *fakeSource) Detail(_ context.Context, id string) (Detail, error) {
	return Detail{Lines: []string{"detail of " + id}, Files: []string{"# findings"}, Agent: id + "-1", Live: true}, nil
}
func (f *fakeSource) Peek(context.Context, string) (string, error) { return "screen text", nil }
func (f *fakeSource) Attach(string) *exec.Cmd                      { return exec.Command("true") }
func (f *fakeSource) Every() time.Duration                         { return time.Hour }

func bigSnapshot(n int) Snapshot {
	s := Snapshot{Title: "Campaign c1 · pool science", State: "running", Stats: []Stat{{Label: "Units planned", Value: Count(n)}, {Label: "Agent cap", Value: "1,800"}, {Label: "Units finished", Value: "6,000"}, {Label: "Recovered", Value: "311"}}}
	for i := range n {
		st := Done
		switch {
		case i == 4321:
			st = Failed
		case i > 6000 && i < 7800:
			st = Working
		case i >= 7800:
			st = Queued
		}
		s.Cells = append(s.Cells, Cell{ID: fmt.Sprintf("u-%05d", i+1), State: st})
	}
	s.Alerts = []Item{{Unit: "u-04322", State: Failed, Text: "failed after 3 attempts"}, {Unit: "u-00042", State: Failed, Text: "failed after 2 attempts"}}
	s.AlertsTitle = "Failed"
	s.Recent = []Item{{Unit: "u-00007", State: Found, Text: "binding energy contradicts the published value"}, {Unit: "u-00010", State: Done, Text: "a normal finding"}}
	return s
}

// update sends msgs to m and runs what they start. A test's view reads its
// snapshot's time as the time now, unless the test set a clock: nothing
// drawn (the header's age, an account's windows) may depend on when or
// in which time zone the test runs.
func update(t *testing.T, m *Model, msgs ...tea.Msg) {
	t.Helper()
	if m.now == nil {
		m.now = func() time.Time {
			if m.snap.Taken.IsZero() {
				return time.Now()
			}
			return m.snap.Taken
		}
	}
	for _, msg := range msgs {
		_, cmd := m.Update(msg)
		for cmd != nil {
			msg := cmd()
			if _, ok := msg.(tickMsg); ok {
				break
			}
			if batch, ok := msg.(tea.BatchMsg); ok {
				for _, c := range batch {
					if c != nil {
						if inner := c(); inner != nil {
							if _, tick := inner.(tickMsg); !tick {
								m.Update(inner)
							}
						}
					}
				}
				break
			}
			_, cmd = m.Update(msg)
		}
	}
}

// Ten thousand units on a 120×40 screen: buckets, a legend that says so,
// the Failed list, a flagged finding leading Findings, and nothing wider
// than the screen.
func TestViewOfTenThousand(t *testing.T) {
	src := &fakeSource{snap: bigSnapshot(10000)}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 120, Height: 40}, snapMsg{s: src.snap})
	out := ansi.Strip(m.View())
	for _, want := range []string{"Campaign c1", "Units planned", "10,000", "units", "Failed (2)", "binding energy", "2 findings, 1 flagged ★   Tab read", "n next ✖ ★ ●", "? keys", "✖", "★"} {
		if !strings.Contains(out, want) {
			t.Errorf("view lacks %q", want)
		}
	}
	if strings.Contains(strings.ToLower(out), "needs") {
		t.Error("view still asks something of the user")
	}
	lines := strings.Split(out, "\n")
	if len(lines) > 40 {
		t.Errorf("view is %d rows on a 40-row screen", len(lines))
	}
	for i, l := range lines {
		if w := ansi.StringWidth(l); w > 120 {
			t.Errorf("row %d is %d wide: %q", i, w, l)
		}
	}
	lay := m.layout()
	if lay.Per < 2 {
		t.Fatalf("10,000 units on 120×40 should bucket, got %+v", lay)
	}
	m.key("enter") // zoom into the first bucket
	if m.hi-m.lo != lay.Per || !strings.Contains(ansi.Strip(m.View()), "u-00001") {
		t.Errorf("enter on a bucket: lo %d hi %d", m.lo, m.hi)
	}
	m.key("esc")
	if m.hi != 0 {
		t.Error("esc did not zoom out")
	}
}

func TestOpenAnAlertAndPeek(t *testing.T) {
	src := &fakeSource{snap: bigSnapshot(40)}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 100, Height: 30}, snapMsg{s: src.snap})
	_, cmd := m.key("2")
	update(t, m, cmd())
	if m.detail == nil || m.detailFor != "u-00042" || !strings.Contains(ansi.Strip(m.View()), "detail of u-00042") {
		t.Fatalf("detail for %q: %+v", m.detailFor, m.detail)
	}
	_, cmd = m.key("p")
	update(t, m, cmd())
	if !strings.Contains(ansi.Strip(m.View()), "screen text") {
		t.Error("peek did not show the screen")
	}
	m.key("esc")
	if m.detail != nil {
		t.Error("esc did not close the detail")
	}
}

func TestNextAlertMovesTheCursor(t *testing.T) {
	src := &fakeSource{snap: Snapshot{Cells: []Cell{{ID: "a", State: Done}, {ID: "b", State: Done}, {ID: "c", State: Waiting}, {ID: "d", State: Done}}}}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 80, Height: 24}, snapMsg{s: src.snap})
	m.key("n")
	if m.cursor != 2 {
		t.Errorf("cursor %d, want 2 (the waiting cell)", m.cursor)
	}
}

// A few units: a tile each with its name, state and latest line, and a
// running agent's live screen once it has been read.
func TestTilesShowTheLatestUpdates(t *testing.T) {
	src := &fakeSource{snap: Snapshot{Title: "Campaign c2", State: "running", Cells: []Cell{
		{ID: "method-001", State: Working, Agent: "c2-method-001-1", Live: true, Line: "computing"},
		{ID: "method-002", State: Done, Line: "Leibniz series: 3.14159 after 1e6 terms"},
		{ID: "method-003", State: Failed, Line: "python3: not found"},
		{ID: "summary", State: Queued},
	}}}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 120, Height: 40}, snapMsg{s: src.snap})
	if lay := m.layout(); lay.Mode != ModeTile || lay.TileH-3 < tailRows {
		t.Fatalf("4 units on 120×40: %+v, want tall tiles", lay)
	}
	out := ansi.Strip(m.View())
	for _, want := range []string{"method-001", "working", "Leibniz series: 3.14159", "python3: not found", "failed", "summary", "queued", "screen text"} {
		if !strings.Contains(out, want) {
			t.Errorf("tiles lack %q:\n%s", want, out)
		}
	}
	for i, l := range strings.Split(out, "\n") {
		if w := ansi.StringWidth(l); w > 120 {
			t.Errorf("row %d is %d wide", i, w)
		}
	}
}

// 99 units: a name each, packed into as many columns as fit, units named
// alike down one column; no unit's line in the grid but the one under the
// cursor, in the legend; the rows left go to the findings.
func TestRowsNameEveryUnitInFull(t *testing.T) {
	src := &fakeSource{snap: deepSnapshot()}
	for _, size := range [][2]int{{125, 69}, {245, 40}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			w, h := size[0], size[1]
			m := New(t.Context(), src)
			update(t, m, tea.WindowSizeMsg{Width: w, Height: h}, snapMsg{s: src.snap})
			lay := m.layout()
			if lay.Mode != ModeRow || lay.Cols < 6 {
				t.Fatalf("99 units on %dx%d: %+v, want rows packed in 6 or more columns", w, h, lay)
			}
			out := ansi.Strip(m.View())
			lines := strings.Split(out, "\n")
			if len(lines) != h {
				t.Errorf("view is %d rows on a %d-row screen, want all of it", len(lines), h)
			}
			for i, l := range lines {
				if lw := ansi.StringWidth(l); lw > w {
					t.Errorf("row %d is %d wide", i, lw)
				}
			}
			for _, want := range []string{"ant-news-001", "ant-news-011", "macro-011", "red-team-011", "  check this"} {
				if !strings.Contains(out, want) {
					t.Errorf("view lacks %q:\n%s", want, out)
				}
			}
			if got := strings.Count(out, "found something"); got != 0 {
				t.Errorf("%d unit lines on screen before the cursor moved, want none", got)
			}
			send(t, m, "down", "up")
			if got := strings.Count(ansi.Strip(m.View()), "found something"); got != 1 {
				t.Errorf("%d unit lines on screen, want only the one under the cursor's", got)
			}
			if strings.Contains(out, "ant-news-001: check") {
				t.Error("a list line repeats its unit's name beside it")
			}
			m.key("down")
			if m.cursor != 1 {
				t.Errorf("down from the first row: cursor %d, want 1 (the next unit, under it)", m.cursor)
			}
			m.key("right")
			if m.cursor != 1+lay.Rows {
				t.Errorf("right: cursor %d, want %d (the same row of the next column)", m.cursor, 1+lay.Rows)
			}
			if !strings.Contains(ansi.Strip(m.View()), "▸ ★ "+src.snap.Cells[1+lay.Rows].ID) {
				t.Errorf("legend does not name the unit under the cursor, %s", src.snap.Cells[1+lay.Rows].ID)
			}
		})
	}
}

// deepSnapshot is 99 units of nine families, every one with a finding,
// 47 of them in the alerts list, as a big campaign's run looks.
func deepSnapshot() Snapshot {
	var cells []Cell
	var alerts []Item
	for _, fam := range []string{"ant-news", "ant-quant", "backtest", "ipo-analog", "nvda-tech", "red-team", "sentiment", "synth", "macro"} {
		for i := range 11 {
			id := fmt.Sprintf("%s-%03d", fam, i+1)
			cells = append(cells, Cell{ID: id, State: Found, Line: id + ": found something worth reading"})
			alerts = append(alerts, Item{Unit: id, State: Found, Text: id + ": check this"})
		}
	}
	recent := []Item{{Unit: "synth-011", State: Done, Text: "the report"}, {Unit: "synth-010", State: Done, Text: "a draft"}, {Unit: "macro-001", State: Done, Text: "a note"}, {Unit: "macro-002", State: Done, Text: "a note"}}
	return Snapshot{Title: "Campaign deep", Cells: cells, Alerts: alerts[:47], Recent: recent}
}

// With no alerts list, the help offers no 1-6, but n, since a ★ cell is on
// the map, and Findings says how many there are.
func TestNoAlertsNoAlertKeys(t *testing.T) {
	src := &fakeSource{snap: Snapshot{Title: "Campaign done", Cells: []Cell{{ID: "a", State: Found}, {ID: "b", State: Done}},
		Recent: []Item{{Unit: "a", State: Found, Text: "flagged"}, {Unit: "b", State: Done, Text: "a note"}}}}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 100, Height: 30}, snapMsg{s: src.snap})
	out := ansi.Strip(m.View())
	if strings.Contains(out, "1-6") || !strings.Contains(out, "n next ✖ ★ ●") {
		t.Errorf("help offers 1-6 with no alerts list, or lacks n with a ★ cell on the map:\n%s", out)
	}
	if !strings.Contains(out, "2 findings, 1 flagged ★") {
		t.Errorf("findings title lacks its count:\n%s", out)
	}
}

// A unit that calls for a look (✖ ● ★) has its name in its state's colour
// as well as its glyph, so one stands out among hundreds; the rest keep
// the plain colour.
func TestUrgentUnitsNameInTheirColour(t *testing.T) {
	const plain = "#plain"
	for _, tc := range []struct {
		state, want string
	}{
		{Failed, theme.Error},
		{Waiting, theme.Waiting},
		{Found, theme.Select},
		{Retrying, plain},
		{Working, plain},
		{Done, plain},
		{Queued, plain},
	} {
		if got := nameColor(tc.state, plain); got != tc.want {
			t.Errorf("%s: name colour %q, want %q", tc.state, got, tc.want)
		}
	}
}

// A finding that no longer stands shows why, dimmed, never ★; f leaves it
// out and n does not stop on its cell.
func TestStaleFindingsAreDimmedAndSkipped(t *testing.T) {
	stale := Item{ID: "s1", Unit: "b", State: Done, Text: "old claim", Status: "superseded", Why: "superseded by attempt 2"}
	open := Item{ID: "o1", Unit: "a", State: Found, Text: "real claim"}
	src := &fakeSource{snap: Snapshot{
		Cells:  []Cell{{ID: "a", State: Done}, {ID: "b", State: Done}, {ID: "c", State: Found}},
		Recent: []Item{open, stale},
	}}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 100, Height: 30}, snapMsg{s: src.snap})

	line := ansi.Strip(m.itemLine(" ", stale, 8, false))
	if !strings.Contains(line, "superseded by attempt 2") || strings.Contains(line, "★") {
		t.Errorf("stale line = %q", line)
	}
	if got := m.itemLine(" ", stale, 8, false); !strings.Contains(got, fg(theme.Gone).Render("old claim · superseded by attempt 2")) {
		t.Errorf("stale line is not dimmed: %q", got)
	}

	m.key("f")
	if got := m.findings(); len(got) != 1 || got[0].ID != "o1" {
		t.Errorf("f keeps %+v, want only the open one", got)
	}
	m.flagged = false
	m.listSel = 1
	if v := ansi.Strip(m.View()); !strings.Contains(v, "id s1") {
		t.Errorf("detail lacks the finding's id:\n%s", v)
	}

	m.inList, m.cursor = false, 0
	m.key("n")
	if m.cursor != 2 {
		t.Errorf("n stopped on cell %d, want the Found cell 2 (b holds only a stale finding)", m.cursor)
	}
}
