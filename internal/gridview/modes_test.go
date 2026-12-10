package gridview

// The map's modes as drawn: working's own glyph, the focus
// line, the legend's notes, a line per unit.

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// glyphSizes put two units, the first working and the second done, in
// each mode of the map.
func glyphSizes() []struct {
	mode string
	snap Snapshot
	w, h int
} {
	cells := func(n, nameW int) Snapshot {
		s := Snapshot{Title: "Campaign g", State: "running"}
		for i := range n {
			st := Done
			if i == 0 {
				st = Working
			}
			id := fmt.Sprintf("%0*d", nameW, i)
			s.Cells = append(s.Cells, Cell{ID: id, State: st, Line: "step of " + id})
		}
		return s
	}
	return []struct {
		mode string
		snap Snapshot
		w, h int
	}{
		{ModeTile, cells(2, 4), 120, 40},
		{ModeLine, cells(10, 4), 80, 24},
		{ModeRow, cells(47, 4), 120, 30},
		{ModeChip, cells(300, 20), 100, 40},
		{ModeDot, cells(300, 7), 100, 20},
	}
}

// zoneText is the screen's text in every row of a zone.
func zoneText(m *Model, z zone) string {
	rows := strings.Split(ansi.Strip(m.View()), "\n")
	var out []string
	for y := z.y0; y < min(z.y1, len(rows)); y++ {
		out = append(out, ansi.Cut(rows[y], z.x0, z.x1))
	}
	return strings.Join(out, "\n")
}

// A working unit's glyph is a static ► in every mode, a done one's ■, and
// an unchanged board draws the same bytes refresh after refresh: nothing
// animates.
func TestWorkingGlyph(t *testing.T) {
	for _, tc := range glyphSizes() {
		t.Run(tc.mode, func(t *testing.T) {
			m := sizedModel(t, tc.snap, tc.w, tc.h)
			if got := m.layout().Mode; got != tc.mode {
				t.Fatalf("mode %s, want %s", got, tc.mode)
			}
			working := zoneText(m, zoneOf(t, m, zCell, 0, ""))
			done := zoneText(m, zoneOf(t, m, zCell, 1, ""))
			if !strings.Contains(working, "►") || strings.Contains(working, "■") {
				t.Errorf("working cell %q, want ►", working)
			}
			if !strings.Contains(done, "■") || strings.Contains(done, "►") {
				t.Errorf("done cell %q, want ■", done)
			}
			before := m.View()
			update(t, m, snapMsg{s: tc.snap})
			if after := m.View(); after != before {
				t.Errorf("an unchanged board drew a different frame:\n%s\n---\n%s", ansi.Strip(before), ansi.Strip(after))
			}
		})
	}
}

// The legend, the strip and the lists draw ► too.
func TestWorkingGlyphEverywhere(t *testing.T) {
	s := nowSnapshot()
	s.Alerts = append(s.Alerts, Item{Unit: "u-38", State: Working, Text: "busy"})
	m := sizedModel(t, s, 120, 40)
	out := ansi.Strip(m.View())
	for _, want := range []string{"► 3 working", "2 ► u-38"} { // the legend, the Alerts list
		if !strings.Contains(out, want) {
			t.Errorf("view lacks %q:\n%s", want, out)
		}
	}
	var strip zone
	for _, z := range m.zones {
		if z.kind == zNow && z.key == "u-38" {
			strip = z
		}
	}
	if !strings.Contains(zoneText(m, strip), "►") {
		t.Errorf("strip tile lacks ►: %q", zoneText(m, strip))
	}
}

// focusRow is the legend under the map, its lines joined by a newline,
// and the row under it.
func focusRow(t *testing.T, m *Model) (legend, focus string) {
	t.Helper()
	rows := strings.Split(ansi.Strip(m.View()), "\n")
	y := -1
	for _, z := range m.zones {
		if z.kind == zLegend && (y < 0 || z.y0 < y) { // its first line: the items start there
			y = z.y0
		}
	}
	if y < 0 {
		t.Fatal("no legend item on screen")
	}
	lines, _ := m.legendSet(m.layout())
	return strings.Join(rows[y:y+len(lines)], "\n"), rows[y+len(lines)]
}

// In row, chip and dot modes the cursor's unit has a line of its own under
// the legend, read as a row of line mode: its glyph, name, state and
// latest line, no dot between them. It is hidden until the
// cursor first moves, its row kept, so the map and the legend never shift
// when it shows.
func TestFocusLine(t *testing.T) {
	for _, tc := range glyphSizes() {
		t.Run(tc.mode, func(t *testing.T) {
			for i := range tc.snap.Cells {
				tc.snap.Cells[i].Local = i%2 == 0 // a local count for the legend to drop
			}
			m := sizedModel(t, tc.snap, tc.w, tc.h)
			before := strings.Split(ansi.Strip(m.View()), "\n")
			legend, focus := focusRow(t, m)
			if tc.mode == ModeTile || tc.mode == ModeLine {
				if strings.Contains(focus, "▸") || strings.Contains(legend, "▸") {
					t.Errorf("%s mode has a focus line: %q", tc.mode, focus)
				}
				return
			}
			if focus != "" || strings.Contains(strings.Join(before, "\n"), "▸") {
				t.Fatalf("a focus line before the cursor moved: %q", focus)
			}
			send(t, m, "right", "left")
			after := strings.Split(ansi.Strip(m.View()), "\n")
			first, _, _ := strings.Cut(legend, "\n")
			at := slices.Index(after, first) + strings.Count(legend, "\n")
			if at < 0 || slices.Index(after, first) != slices.Index(before, first) || !slices.Equal(before[:at+1], after[:at+1]) || len(before) != len(after) {
				t.Errorf("the map or the legend shifted when the focus line showed (legend on row %d, was %d)", slices.Index(after, first), slices.Index(before, first))
			}
			legend, focus = focusRow(t, m)
			c := tc.snap.Cells[0]
			want := " ▸ ► ⌂" + c.ID + "  working  step of " + c.ID
			if focus != want {
				t.Errorf("focus line %q, want %q", focus, want)
			}
			if strings.Contains(legend, "▸") {
				t.Errorf("the legend holds the focus: %q", legend)
			}
			if lipgloss.Width(focus) > tc.w-1 {
				t.Errorf("focus line is %d wide", lipgloss.Width(focus))
			}
			m.key("right")
			if _, focus := focusRow(t, m); !strings.Contains(focus, Bucket(m.visible(), m.layout().Per)[m.cursor].ID) {
				t.Errorf("focus does not follow the cursor: %q", focus)
			}
		})
	}
}

// At 80 columns the legend keeps the filter note and the bucket hint whole,
// dropping its local count and "one cell per unit" first; what still has
// no room on one line wraps, the note last.
func TestLegendKeepsItsNotes(t *testing.T) {
	filtered := sizedModel(t, nowSnapshot(), 80, 40)
	for i := range filtered.snap.Cells {
		filtered.snap.Cells[i].Local = i%3 == 0
	}
	z, ok := filtered.find(t, "legend:"+Working)
	if !ok {
		t.Fatal("no working legend item")
	}
	clickZone(t, filtered, z)

	var cells []Cell
	for i := range 5000 {
		cells = append(cells, Cell{ID: fmt.Sprintf("u-%05d", i), State: Order[i%len(Order)], Local: i%7 == 0})
	}
	bucketed := sizedModel(t, Snapshot{Title: "Campaign big", State: "running", Cells: cells}, 80, 24)

	for _, tc := range []struct {
		name string
		m    *Model
		want string
	}{
		{"filter", filtered, "showing 3 working, click again or Esc for all"},
		{"buckets", bucketed, fmt.Sprintf("1 cell = %d units", bucketed.layout().Per)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			legend, _ := focusRow(t, tc.m)
			if !strings.Contains(legend, tc.want) {
				t.Errorf("legend %q lacks %q", legend, tc.want)
			}
			if strings.Contains(legend, "local") || strings.Contains(legend, "one cell per") {
				t.Errorf("legend %q kept its local count or wording over its note", legend)
			}
			for l := range strings.SplitSeq(legend, "\n") {
				if lipgloss.Width(l) > 79 {
					t.Errorf("a legend line is %d wide: %q", lipgloss.Width(l), l)
				}
			}
		})
	}
}

// Ten units at 80×24 of a running campaign: a line each, with its state
// and its latest line, under the strip; the findings give their rows to
// the lines, the Failed list keeps its own.
func TestLineMode(t *testing.T) {
	base := Snapshot{Title: "Campaign c10 · pool science", State: "running", Now: true, Progress: &Progress{Planned: 10, Done: 7, Running: 3}}
	for i := range 10 {
		st := Done
		switch {
		case i < 2:
			st = Working
		case i == 2:
			st = Waiting
		}
		base.Cells = append(base.Cells, Cell{ID: fmt.Sprintf("method-%03d", i+1), State: st, Line: fmt.Sprintf("method-%03d: result %d of the sweep", i+1, i)})
	}
	findings := base
	for i := range 6 {
		findings.Recent = append(findings.Recent, Item{Unit: base.Cells[i].ID, State: Done, Text: fmt.Sprintf("finding %d", i)})
	}
	failed := findings
	failed.Alerts, failed.AlertsTitle = []Item{{Unit: "method-010", State: Failed, Text: "failed after 3 attempts"}}, "Failed"
	for _, tc := range []struct {
		name string
		s    Snapshot
		want []string
	}{
		{"no lists", base, nil},
		{"findings", findings, nil},
		{"findings and failed", failed, []string{"Failed (1)", "failed after 3 attempts"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := tc.s
			s.Cells = slices.Clone(s.Cells)
			m := sizedModel(t, s, 80, 24)
			if lay := m.layout(); lay.Mode != ModeLine {
				t.Fatalf("10 units at 80×24: %+v, want a line each", lay)
			}
			if m.stripRows() == 0 {
				t.Error("no strip")
			}
			out := ansi.Strip(m.View())
			lines := strings.Split(out, "\n")
			if len(lines) > 24 {
				t.Errorf("view is %d rows:\n%s", len(lines), out)
			}
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Errorf("view lacks %q:\n%s", want, out)
				}
			}
			for i, c := range s.Cells {
				z := zoneOf(t, m, zCell, i, "")
				row := lines[z.y0]
				for _, want := range []string{c.ID, cellWord(c), fmt.Sprintf("result %d of the sweep", i)} {
					if !strings.Contains(row, want) {
						t.Errorf("line %q lacks %q", row, want)
					}
				}
				if lipgloss.Width(row) > 79 {
					t.Errorf("line %d is %d wide", i, lipgloss.Width(row))
				}
			}
			// A line too long for the screen ends in …
			s.Cells[3].Line = strings.Repeat("long words ", 20)
			update(t, m, snapMsg{s: s})
			if row := strings.Split(ansi.Strip(m.View()), "\n")[zoneOf(t, m, zCell, 3, "").y0]; !strings.HasSuffix(row, "…") {
				t.Errorf("a long line is not cut with …: %q", row)
			}
		})
	}
}

// On a cell that stands for several units the focus line says what the
// bucket holds, with a comma before what ⏎ does: no dot.
func TestFocusLineOfABucket(t *testing.T) {
	var cells []Cell
	for i := range 5000 {
		cells = append(cells, Cell{ID: fmt.Sprintf("u-%05d", i), State: Order[i%len(Order)]})
	}
	m := sizedModel(t, Snapshot{Title: "Campaign big", State: "running", Cells: cells}, 100, 24)
	per := m.layout().Per
	if per < 2 {
		t.Fatalf("5,000 units on 100×24 do not bucket: %+v", m.layout())
	}
	send(t, m, "right", "left")
	_, focus := focusRow(t, m)
	if want := fmt.Sprintf(" ▸ ✖ u-00000–u-%05d  %d units, the most urgent failed, Enter zooms in", per-1, per); focus != want {
		t.Errorf("focus line %q, want %q", focus, want)
	}
}

// The legend is the one place that counts units by state, so it never
// drops a state that is on the map: narrow, it wraps onto as many lines
// as it needs, whole items, and a click on an item of any line filters to
// it.
func TestLegendWrapsAndLeavesNoStateOut(t *testing.T) {
	all := []string{"✖ 1 failed", "● 1 waiting", "★ 2 flagged", "▲ 1 retrying", "► 3 working", "○ 1 idle", "◆ 2 recovered", "■ 33 done", "– 1 skipped", "· 2 queued"}
	for _, tc := range []struct {
		w    int
		want []string
	}{
		{54, []string{" ✖ 1 failed  ● 1 waiting  ★ 2 flagged  ▲ 1 retrying", " ► 3 working  ○ 1 idle  ◆ 2 recovered  ■ 33 done", " – 1 skipped  · 2 queued"}},
		{64, []string{" ✖ 1 failed  ● 1 waiting  ★ 2 flagged  ▲ 1 retrying", " ► 3 working  ○ 1 idle  ◆ 2 recovered  ■ 33 done  – 1 skipped", " · 2 queued"}},
		{90, []string{" ✖ 1 failed  ● 1 waiting  ★ 2 flagged  ▲ 1 retrying  ► 3 working  ○ 1 idle  ◆ 2 recovered", " ■ 33 done  – 1 skipped  · 2 queued"}},
		{160, []string{" ✖ 1 failed   ● 1 waiting   ★ 2 flagged   ▲ 1 retrying   ► 3 working   ○ 1 idle   ◆ 2 recovered   ■ 33 done   – 1 skipped   · 2 queued   one cell per unit"}},
	} {
		t.Run(fmt.Sprint(tc.w), func(t *testing.T) {
			m := tidyModel(t, tidySnapshot(), tc.w)
			rows := strings.Split(ansi.Strip(m.View()), "\n")
			if len(rows) != 30 {
				t.Fatalf("the view is %d rows on 30", len(rows))
			}
			at := slices.Index(rows, tc.want[0])
			if at < 0 || !slices.Equal(rows[at:at+len(tc.want)], tc.want) || m.legendRows() != len(tc.want) {
				t.Fatalf("legend (%d rows counted), want %q:\n%s", m.legendRows(), tc.want, strings.Join(rows, "\n"))
			}
			if rows[at+len(tc.want)] != "" || rows[at+len(tc.want)+1] != " Failed (1)" {
				t.Errorf("under the legend %q, want the blank focus row, then the Failed list", rows[at+len(tc.want):at+len(tc.want)+2])
			}
			var zoned []string
			for _, z := range m.zones {
				if z.kind == zLegend {
					zoned = append(zoned, ansi.Cut(rows[z.y0], z.x0, z.x1))
				}
			}
			if !slices.Equal(zoned, all) {
				t.Errorf("the legend's zones cover %q, want every state: %q", zoned, all)
			}
			// A click on an item of the last line filters to its state.
			z, ok := m.find(t, "legend:"+Queued)
			if !ok || z.y0 != at+len(tc.want)-1 {
				t.Fatalf("the queued item's zone %+v is not on the legend's last line (row %d)", z, at+len(tc.want)-1)
			}
			clickZone(t, m, z)
			if got := ids(m); got != "u-43 u-44" {
				t.Errorf("a click on · 2 queued shows %q", got)
			}
			if out := ansi.Strip(m.View()); !strings.Contains(out, "\n showing 2 queued, click again or Esc for all\n") && !strings.Contains(out, "  showing 2 queued, click again or Esc for all\n") {
				t.Errorf("the filter's note is not whole on the legend:\n%s", out)
			}
			if n := len(strings.Split(ansi.Strip(m.View()), "\n")); n != 30 {
				t.Errorf("filtered, the view is %d rows on 30", n)
			}
		})
	}
}
