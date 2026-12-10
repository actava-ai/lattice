package gridview

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// truthSnapshot is a running campaign with a unit in each of the newer
// states: one training between turns, one stalled, two that ended without a
// result, beside working and done units.
func truthSnapshot() Snapshot {
	s := Snapshot{Title: "Campaign c1", State: "running", Now: true, Stats: []Stat{
		{Label: "Done", Value: "4 of 7", States: []string{Done, Recovered, Found, Hollow}},
		{Label: "Running", Value: "3", States: []string{Working, Background, Idle, Waiting, Stalled}},
	}}
	s.Cells = []Cell{
		{ID: "u-1", State: Working, Line: "● Reading the data", Live: true},
		{ID: "u-2", State: Background, Line: "python train.py, 340% CPU, GPU 92%", Live: true},
		{ID: "u-3", State: Stalled, Line: "between turns, nothing has run for 7 min", Live: true},
		{ID: "u-4", State: Hollow, Line: "result: success · 2 turns"},
		{ID: "u-5", State: Hollow, Line: "result: success · 1 turns"},
		{ID: "u-6", State: Done, Line: "binding energy -9.1"},
		{ID: "u-7", State: Done, Line: "binding energy -8.7"},
	}
	s.Progress = &Progress{Planned: 7, Done: 4, Running: 3, Finished: s.Stats[0], Active: s.Stats[1], Spend: "$0.40 spent"}
	s.AlertsTitle = "Failed"
	s.Alerts = []Item{{Unit: "u-4", State: Hollow, Text: "ended without a result", Units: []string{"u-4", "u-5"}, Group: "hollow"}}
	return s
}

// The new states have their own glyphs and legend words, the legend
// counts the units that ended without a result (the one place that counts
// units by state), the Failed list lists them, n stops at a
// stalled unit, and the strip shows it beside the waiting ones.
func TestTruthStatesShow(t *testing.T) {
	m := sizedModel(t, truthSnapshot(), 140, 40)
	out := ansi.Strip(m.View())
	for _, want := range []string{
		"▷ 1 background work", "⧗ 1 stalled", "□ 2 ended without a result", // the legend
		"4 of 7 done, 3 running",             // the progress line
		"ended without a result",             // the Failed list
		"n next ✖ ★ ● ⧗",                     // the help
		"python train.py, 340% CPU, GPU 92%", // a tile's line
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	if got := stripIDs(m); !slices.Equal(got, []string{"u-3", "u-1", "u-2"}) {
		t.Errorf("strip %v, want the stalled unit, then working, then background", got)
	}
	m.nextAlert()
	if c := m.visible()[m.cursor]; c.ID != "u-3" {
		t.Errorf("n went to %s, want the stalled u-3", c.ID)
	}
}

// A click on a new state's legend item shows only its units, and a second
// shows all.
func TestTruthLegendFilters(t *testing.T) {
	for _, tc := range []struct {
		state, want string
	}{
		{Background, "u-2"},
		{Stalled, "u-3"},
		{Hollow, "u-4 u-5"},
	} {
		m := sizedModel(t, truthSnapshot(), 140, 40)
		z, ok := m.find(t, "legend:"+tc.state)
		if !ok {
			t.Fatalf("%s: no legend item", tc.state)
		}
		clickZone(t, m, z)
		if got := ids(m); got != tc.want {
			t.Errorf("%s: showing %q, want %q", tc.state, got, tc.want)
		}
		z, _ = m.find(t, "legend:"+tc.state)
		clickZone(t, m, z)
		update(t, m, tea.WindowSizeMsg{Width: 140, Height: 40})
		if got := ids(m); got != "u-1 u-2 u-3 u-4 u-5 u-6 u-7" {
			t.Errorf("%s: a second click shows %q", tc.state, got)
		}
	}
}

// On a wide screen a running campaign keeps its cards: the units
// that ended without a result have a card of their own after Failed, and
// a click on it shows only them; a second click, or esc, shows all.
func TestNoResultCard(t *testing.T) {
	const all = "u-1 u-2 u-3 u-4 u-5 u-6 u-7"
	for _, w := range []int{160, 200} {
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			s := truthSnapshot()
			s.Stats = append(s.Stats,
				Stat{Label: "Failed", Value: "0", States: []string{Failed}},
				Stat{Label: "No result", Value: "2", States: []string{Hollow}},
				Stat{Label: "Spend", Value: "$71.30 of $150", Note: "$17.83 a unit"},
			)
			m := sizedModel(t, s, w, 40)
			rows := strings.Split(ansi.Strip(m.View()), "\n")
			if m.showProgress() {
				t.Fatalf("at %d columns the cards gave way to the progress lines:\n%s", w, strings.Join(rows[:5], "\n"))
			}
			labels, values := rows[2], rows[3]
			failed, card, spend := strings.Index(labels, "Failed"), strings.Index(labels, "No result"), strings.Index(labels, "Spend")
			if failed < 0 || card < failed || spend < card {
				t.Fatalf("cards %q: want No result after Failed and before Spend", labels)
			}
			for _, want := range []string{"│ 2 ", "$71.30 of $150"} {
				if !strings.Contains(values, want) {
					t.Errorf("card values %q lack %q whole", values, want)
				}
			}
			for i, l := range rows {
				if lipgloss.Width(l) > w-1 {
					t.Errorf("row %d is %d wide on %d columns", i, lipgloss.Width(l), w)
				}
			}
			z, ok := m.find(t, "card:No result")
			if !ok {
				t.Fatal("the No result card is not clickable")
			}
			clickZone(t, m, z)
			if got := ids(m); got != "u-4 u-5" {
				t.Errorf("a click shows %q, want the units without a result", got)
			}
			if out := ansi.Strip(m.View()); !strings.Contains(out, "showing 2 no result, click again or Esc for all") {
				t.Errorf("the legend does not say the filter:\n%s", out)
			}
			z, _ = m.find(t, "card:No result")
			clickZone(t, m, z)
			if got := ids(m); got != all {
				t.Errorf("a second click shows %q", got)
			}
			z, _ = m.find(t, "card:No result")
			clickZone(t, m, z)
			send(t, m, "esc")
			if got := ids(m); got != all {
				t.Errorf("esc shows %q", got)
			}
		})
	}
}
