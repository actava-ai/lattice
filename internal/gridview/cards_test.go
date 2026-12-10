package gridview

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/theme"
)

// At 160 columns or more the cards stand: Done, Running, Failed, Spend and
// Ends, No result only above zero, the cost of a unit and the pace in the
// bottom borders of Spend and Ends, right-aligned. They never cut a
// value: when the row cannot hold them whole the progress lines stand in.
func TestCards(t *testing.T) {
	long := runningSnapshot()
	long.Stats[3].Value = strings.Repeat("$71.30 of $150.00 ", 10)
	hollow := runningSnapshot()
	hollow.Stats = slices.Insert(hollow.Stats, 3, Stat{Label: "No result", Value: "2", States: []string{Hollow}})
	heading := runningSnapshot()
	heading.Stats[3].Warn = "heading for $163"
	for _, tc := range []struct {
		name   string
		snap   Snapshot
		w      int
		labels []string // nil: the progress lines stand in
		values []string
	}{
		{"200 columns", runningSnapshot(), 200, []string{"Done", "Running", "Failed", "Spend", "Ends"}, []string{"37 of 47", "5", "1", "$71.30 of $150", "about 16:20"}},
		{"160 columns", runningSnapshot(), 160, []string{"Done", "Running", "Failed", "Spend", "Ends"}, []string{"37 of 47", "5", "1", "$71.30 of $150", "about 16:20"}},
		{"units without a result", hollow, 160, []string{"Done", "Running", "Failed", "No result", "Spend", "Ends"}, []string{"37 of 47", "5", "1", "2", "$71.30 of $150", "about 16:20"}},
		{"heading past the budget", heading, 160, []string{"Done", "Running", "Failed", "Spend", "Ends"}, []string{"37 of 47", "5", "1", "$71.30 of $150, heading for $163", "about 16:20"}},
		{"a value too long for the row", long, 200, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := runningModel(t, tc.snap, tc.w)
			view := m.View()
			rows := strings.Split(ansi.Strip(view), "\n")
			head := strings.Join(rows[:6], "\n")
			if tc.labels == nil {
				if strings.Contains(head, "│ Done") || !strings.Contains(rows[1], "37 of 47 done, 5 running") {
					t.Fatalf("no progress lines in place of the cards:\n%s", head)
				}
				return
			}
			cell := func(row string) []string {
				var out []string
				for c := range strings.SplitSeq(strings.Trim(row, " │"), "││") {
					out = append(out, strings.TrimSpace(c))
				}
				return out
			}
			if got := cell(rows[2]); !slices.Equal(got, tc.labels) {
				t.Errorf("labels %q, want %q", got, tc.labels)
			}
			if got := cell(rows[3]); !slices.Equal(got, tc.values) {
				t.Errorf("values %q, want %q", got, tc.values)
			}
			if !strings.HasPrefix(rows[1], " ┌─") || strings.Contains(head, "…") {
				t.Errorf("no boxes, or a cut one:\n%s", head)
			}
			// The notes close the bottom borders of Spend and Ends.
			var borders []string
			for _, c := range strings.SplitAfter(strings.TrimSpace(rows[4]), "┘") {
				if c != "" {
					borders = append(borders, c)
				}
			}
			n := len(tc.labels)
			if len(borders) != n || !strings.HasSuffix(borders[n-2], "─ $1.93 a unit ┘") || !strings.HasSuffix(borders[n-1], "─ 6 units in 10 min ┘") {
				t.Errorf("bottom borders %q lack the notes", borders)
			}
			for _, b := range borders[:n-2] {
				if strings.Trim(b, "└─┘") != "" {
					t.Errorf("a card without a note has %q in its border", b)
				}
			}
			for i, r := range rows[1:5] {
				if lipgloss.Width(r) != lipgloss.Width(rows[1]) || lipgloss.Width(r) > tc.w-1 {
					t.Errorf("card row %d is %d wide, the first %d", i, lipgloss.Width(r), lipgloss.Width(rows[1]))
				}
			}
			if tc.snap.Stats[3].Warn != "" && !strings.Contains(view, fg(theme.Waiting).Bold(true).Render("heading for $163")) {
				t.Error("the spend it heads for is not in the Waiting colour")
			}
			if !strings.HasPrefix(rows[5], " accounts") && len(tc.snap.Accounts) > 0 {
				t.Errorf("no accounts line under the cards: %q", rows[5])
			}
		})
	}
}

// With a figure that needs more room than the others (the spend a
// campaign heads for), the slack goes to the short cards first: they stay
// as wide as each other, and only the long one differs.
func TestCardsStayEqualBesideALongOne(t *testing.T) {
	for _, w := range []int{160, 163, 180} {
		s := runningSnapshot()
		s.Stats[3].Warn = "heading for $163"
		m := runningModel(t, s, w)
		ws, _, fit := m.cardWidths()
		long := lipgloss.Width("$71.30 of $150, heading for $163") + 4
		short := (w - 2 - long) / 4
		if !fit || ws[3] != long {
			t.Fatalf("at %d: widths %v (fit %v), want the Spend card %d wide", w, ws, fit, long)
		}
		for i, got := range ws {
			if i != 3 && got != short && got != short+1 {
				t.Errorf("at %d: card %d is %d wide, the others %d: %v", w, i, got, short, ws)
			}
		}
		if sum := ws[0] + ws[1] + ws[2] + ws[3] + ws[4]; sum != w-2 {
			t.Errorf("at %d: the cards take %d of %d columns", w, sum, w-2)
		}
		rows := strings.Split(ansi.Strip(m.View()), "\n")
		if !strings.Contains(rows[3], "│ $71.30 of $150, heading for $163 │") || strings.Contains(strings.Join(rows[1:5], ""), "…") {
			t.Errorf("at %d the Spend card cuts its figure:\n%s", w, strings.Join(rows[1:5], "\n"))
		}
	}
	wide := runningSnapshot() // with room for five cards as wide as the long one, all are equal again
	wide.Stats[3].Warn = "heading for $163"
	if ws, _, _ := runningModel(t, wide, 200).cardWidths(); !slices.Equal(ws, []int{39, 39, 39, 39, 39}) {
		t.Errorf("at 200: widths %v, want five cards of 39", ws)
	}
	ws := []int{12, 11, 10, 36, 21}
	levelOut(ws, 158-90)
	if !slices.Equal(ws, []int{31, 31, 30, 36, 30}) {
		t.Errorf("levelOut = %v, want the four short cards level at 30 or 31 and the long one as it was", ws)
	}
}

// The cards that stand for units filter to them, and a second click
// shows all again: Done, Running, Failed and No result; Spend and Ends
// stand for none.
func TestCardsFilter(t *testing.T) {
	s := runningSnapshot()
	s.Stats = slices.Insert(s.Stats, 3, Stat{Label: "No result", Value: "1", States: []string{Hollow}})
	s.Cells[0].State = Hollow
	// The fixture's Done card names done, recovered and flagged units: 36
	// of them once one has no result.
	for label, want := range map[string]int{"Done": 36, "Running": 5, "Failed": 1, "No result": 1} {
		m := runningModel(t, s, 200)
		z, ok := m.find(t, "card:"+label)
		if !ok {
			t.Fatalf("no %s card", label)
		}
		click(t, m, z.x0, z.y0+1)
		if got := len(m.visible()); got != want {
			t.Errorf("%s shows %d units, want %d", label, got, want)
		}
		m.View()
		click(t, m, z.x0, z.y0+1)
		if len(m.visible()) != len(s.Cells) {
			t.Errorf("a second click on %s did not show all", label)
		}
	}
	m := runningModel(t, s, 200)
	for _, label := range []string{"Spend", "Ends"} {
		if _, ok := m.find(t, "card:"+label); ok {
			t.Errorf("the %s card is clickable", label)
		}
	}
}
