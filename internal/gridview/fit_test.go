package gridview

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// The help bar is the last row of the view at every height: when the
// content is shorter than the pane, the blank rows are above the bar.
func TestHelpBarIsTheLastRow(t *testing.T) {
	few := tidySnapshot()
	few.Recent = few.Recent[:2] // two findings: the list cannot take the rows left
	bare := tidySnapshot()
	bare.Alerts, bare.Recent = nil, nil
	for name, s := range map[string]Snapshot{"the approved layout": tidySnapshot(), "two findings": few, "no lists": bare, "ended": endedTidy()} {
		for _, size := range [][2]int{{54, 30}, {60, 34}, {120, 34}, {120, 50}, {200, 60}} {
			m := tidyModel(t, s, size[0])
			update(t, m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			rows := strings.Split(ansi.Strip(m.View()), "\n")
			if len(rows) != size[1] || !strings.Contains(rows[len(rows)-1], "? keys · q leave grid") {
				t.Errorf("%s at %dx%d: %d rows, the last %q", name, size[0], size[1], len(rows), rows[len(rows)-1])
			}
			if z := zoneOf(t, m, zKey, 0, "?"); z.y0 != size[1]-1 {
				t.Errorf("%s at %dx%d: the zone of ? keys is on row %d", name, size[0], size[1], z.y0)
			}
		}
	}
}

// manyUnits is the approved layout's campaign with n units whose names
// are nameW wide.
func manyUnits(n, nameW int) Snapshot {
	s := tidySnapshot()
	base := s.Cells
	s.Cells = nil
	for i := range n {
		c := base[i%len(base)]
		c.ID = fmt.Sprintf("%s%04d", strings.Repeat("u", nameW-4), i+1)
		s.Cells = append(s.Cells, c)
	}
	return s
}

// A map that would fall from names to dots first takes the spare row and
// then the findings' rows, as a line per unit does: at the dashboard's
// 60 to 64 columns and 30 rows the wrapped legend no longer costs the
// units their names while the findings grow. Only when even those rows
// do not hold the names is the map dots.
func TestMapKeepsNamesBeforeDots(t *testing.T) {
	for _, tc := range []struct {
		n, nameW, w, h int
		mode           string
		findings       int // rows of findings drawn
	}{
		{60, 5, 60, 30, ModeRow, 3},
		{60, 5, 64, 30, ModeRow, 3},
		{60, 10, 62, 30, ModeChip, 3},
		{60, 5, 60, 32, ModeRow, 4}, // with room for both, the findings keep their four
		{60, 5, 60, 27, ModeRow, 0}, // every row of the findings, their title too
		{60, 5, 60, 25, ModeDot, 4}, // not even those hold the names
		{80, 5, 60, 29, ModeDot, 8},
		{80, 5, 60, 30, ModeRow, 0},
	} {
		m := tidyModel(t, manyUnits(tc.n, tc.nameW), tc.w)
		update(t, m, tea.WindowSizeMsg{Width: tc.w, Height: tc.h})
		rows := strings.Split(ansi.Strip(m.View()), "\n")
		found := 0
		for _, r := range rows {
			if strings.Contains(r, "  finding ") {
				found++
			}
		}
		if got := m.layout().Mode; got != tc.mode || found != tc.findings || len(rows) != tc.h {
			t.Errorf("%d units (names %d wide) on %dx%d: map %s with %d findings on %d rows, want %s with %d", tc.n, tc.nameW, tc.w, tc.h, got, found, len(rows), tc.mode, tc.findings)
		}
		if !strings.Contains(rows[len(rows)-1], "? keys") || !strings.Contains(strings.Join(rows, "\n"), " Failed (1)") {
			t.Errorf("%d units on %dx%d: the Failed list or the help bar is gone:\n%s", tc.n, tc.w, tc.h, strings.Join(rows, "\n"))
		}
	}
}

// On a short, narrow pane the frame never overflows: the strip goes
// first, then the findings, then the alerts, and the map keeps a row at
// least. The help bar stays the last row.
func TestShortPaneDoesNotOverflow(t *testing.T) {
	heavy := manyUnits(137, 10)
	heavy.StateNote = "12 at once (cap 24) · acct1, acct3 halved after a rate limit"
	for i := range 7 {
		heavy.Alerts = append(heavy.Alerts, Item{Unit: fmt.Sprintf("x-%d", i), State: Failed, Text: "boom"})
	}
	for name, s := range map[string]Snapshot{"the approved layout": tidySnapshot(), "137 units, a state note, eight alerts": heavy} {
		for w := 44; w <= 46; w++ {
			for h := 14; h <= 40; h++ {
				m := tidyModel(t, s, w)
				update(t, m, tea.WindowSizeMsg{Width: w, Height: h})
				rows := strings.Split(ansi.Strip(m.View()), "\n")
				if len(rows) != h || !strings.Contains(rows[h-1], "q leave grid") {
					t.Fatalf("%s on %dx%d: %d rows, the last %q", name, w, h, len(rows), rows[len(rows)-1])
				}
			}
		}
	}
	// The order of giving up: at 20 rows the findings are gone and the
	// Failed list is whole; at 14 the list has lost lines too, not its
	// no-result line's place, and the map still has a row.
	at := func(h int) (out string, alerts int) {
		m := tidyModel(t, heavy, 45)
		update(t, m, tea.WindowSizeMsg{Width: 45, Height: h})
		out = ansi.Strip(m.View())
		for _, z := range m.zones {
			if z.kind == zAlert {
				alerts++
			}
		}
		return out, alerts
	}
	if out, alerts := at(24); strings.Count(out, "  finding ") != 2 || alerts != 6 {
		t.Errorf("at 24 rows: %d alert lines, want the Failed list whole and two of the findings:\n%s", alerts, out)
	}
	if out, alerts := at(21); strings.Contains(out, "12 findings") || alerts != 6 || !strings.Contains(out, " Failed (8)") {
		t.Errorf("at 21 rows: %d alert lines, want the Failed list whole and no findings:\n%s", alerts, out)
	}
	if out, alerts := at(18); alerts != 3 || !strings.Contains(out, " Failed (8)") || !strings.Contains(out, "■") {
		t.Errorf("at 18 rows: %d alert lines, want three, the list's title and a row of map:\n%s", alerts, out)
	}
}
