package gridview

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func filterSnapshot() Snapshot {
	s := Snapshot{Title: "Campaign c1", State: "running", Stats: []Stat{
		{Label: "Units planned", Value: "7", States: slices.Clone(Order)},
		{Label: "Running", Value: "3", States: []string{Working, Idle, Waiting}},
		{Label: "Units finished", Value: "3", States: []string{Done, Recovered, Found}},
		{Label: "Failed", Value: "1", States: []string{Failed}},
		{Label: "Spend", Value: "$1.00"},
	}}
	s.Cells = []Cell{{ID: "u-1", State: Failed}, {ID: "u-2", State: Working}, {ID: "u-3", State: Working},
		{ID: "u-4", State: Found}, {ID: "u-5", State: Done}, {ID: "u-6", State: Done}, {ID: "u-7", State: Idle}}
	s.Alerts = []Item{{Unit: "u-1", State: Failed, Text: "failed after 3 attempts"}}
	s.Recent = []Item{{Unit: "u-4", State: Found, Text: "finding of u-4"}}
	return s
}

// find is the zone of what a step names: "card:<label>" or "legend:<state>".
func (m *Model) find(t *testing.T, what string) (zone, bool) {
	t.Helper()
	m.View()
	kind, name, _ := strings.Cut(what, ":")
	for _, z := range m.zones {
		switch {
		case kind == "card" && z.kind == zCard && m.snap.Stats[z.i].Label == name:
			return z, true
		case kind == "legend" && z.kind == zLegend && z.key == name:
			return z, true
		}
	}
	return zone{}, false
}

func ids(m *Model) string {
	var out []string
	for _, c := range m.visible() {
		out = append(out, c.ID)
	}
	return strings.Join(out, " ")
}

// A click on a card or a legend item shows only its units; a second click,
// Units planned or esc shows all; Spend does nothing.
func TestCardAndLegendFilter(t *testing.T) {
	const all = "u-1 u-2 u-3 u-4 u-5 u-6 u-7"
	for _, tc := range []struct {
		name  string
		steps []string
		want  string
		say   string // in the legend
	}{
		{"failed card", []string{"card:Failed"}, "u-1", "showing 1 failed, click again or Esc for all"},
		{"running card", []string{"card:Running"}, "u-2 u-3 u-7", "showing 3 running, click again"},
		{"finished card", []string{"card:Units finished"}, "u-4 u-5 u-6", "showing 3 units finished"},
		{"second click clears", []string{"card:Failed", "card:Failed"}, all, ""},
		{"units planned clears", []string{"card:Failed", "card:Units planned"}, all, ""},
		{"spend does nothing", []string{"card:Spend"}, all, ""},
		{"switch card", []string{"card:Failed", "card:Running"}, "u-2 u-3 u-7", "showing 3 running"},
		{"flagged legend", []string{"legend:found"}, "u-4", "showing 1 flagged, click again or Esc for all"},
		{"legend twice", []string{"legend:found", "legend:found"}, all, ""},
		{"esc clears", []string{"card:Failed", "esc"}, all, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := &fakeSource{snap: filterSnapshot()}
			m := New(t.Context(), src)
			update(t, m, tea.WindowSizeMsg{Width: 120, Height: 40}, snapMsg{s: src.snap})
			for _, step := range tc.steps {
				if step == "esc" {
					update(t, m, tea.KeyMsg{Type: tea.KeyEsc})
					continue
				}
				z, ok := m.find(t, step)
				if !ok {
					if step != "card:Spend" {
						t.Fatalf("nothing to click for %s", step)
					}
					continue
				}
				clickZone(t, m, z)
			}
			if got := ids(m); got != tc.want {
				t.Errorf("shows %q, want %q", got, tc.want)
			}
			out := ansi.Strip(m.View())
			if tc.say != "" && !strings.Contains(out, tc.say) {
				t.Errorf("legend lacks %q:\n%s", tc.say, out)
			}
			if tc.say == "" && strings.Contains(out, "showing") {
				t.Errorf("legend says showing with no filter:\n%s", out)
			}
			// The lists are not filtered.
			if !strings.Contains(out, "failed after 3 attempts") || !strings.Contains(out, "finding of u-4") {
				t.Errorf("a list lost its items:\n%s", out)
			}
		})
	}
}

// Spend has no zone; the filter outlives a refresh; esc clears it before
// it does anything else, and the cursor stays among the units shown.
func TestFilterKeptAcrossRefreshAndEscFirst(t *testing.T) {
	src := &fakeSource{snap: filterSnapshot()}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 120, Height: 40}, snapMsg{s: src.snap})
	if _, ok := m.find(t, "card:Spend"); ok {
		t.Error("Spend is clickable")
	}
	z, _ := m.find(t, "card:Running")
	clickZone(t, m, z)
	update(t, m, snapMsg{s: src.snap})
	if got := ids(m); got != "u-2 u-3 u-7" {
		t.Errorf("after a refresh shows %q", got)
	}
	m.key("right")
	m.key("right")
	m.key("right") // stops at the last unit shown
	if m.cursor != 2 {
		t.Errorf("cursor = %d, want 2", m.cursor)
	}
	// In a drilled view esc clears the filter first and only then goes back.
	m.parent = New(t.Context(), src)
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if next != tea.Model(m) || ids(m) != "u-1 u-2 u-3 u-4 u-5 u-6 u-7" {
		t.Errorf("esc with a filter went back or kept it: %q", ids(m))
	}
	if next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc}); next == tea.Model(m) {
		t.Error("a second esc did not go back")
	}
}

// An ended campaign shows a summary line, not cards: its legend filters.
func TestLegendFiltersAnEndedCampaign(t *testing.T) {
	src := &fakeSource{snap: endedSnapshot()}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: 120, Height: 40}, snapMsg{s: src.snap})
	z, ok := m.find(t, "legend:found")
	if !ok {
		t.Fatal("no flagged legend item")
	}
	clickZone(t, m, z)
	if got := len(m.visible()); got != 10 {
		t.Errorf("shows %d units, want the 10 flagged", got)
	}
	if out := ansi.Strip(m.View()); !strings.Contains(out, "showing 10 flagged") {
		t.Errorf("legend lacks its note:\n%s", out)
	}
}

func newFilterModel(t *testing.T, s Snapshot, w int) *Model {
	t.Helper()
	src := &fakeSource{snap: s}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: w, Height: 40}, snapMsg{s: s})
	return m
}

// A card counts the whole campaign: a click in a zoom leaves the zoom.
func TestCardClickLeavesTheZoom(t *testing.T) {
	m := newFilterModel(t, filterSnapshot(), 120)
	m.lo, m.hi = 2, 5 // u-3..u-5: no failed unit in it
	z, _ := m.find(t, "card:Failed")
	clickZone(t, m, z)
	if got := ids(m); got != "u-1" {
		t.Errorf("shows %q, want u-1", got)
	}
}

// A zoom entered under a filter goes when the filter does.
func TestZoomUnderFilterEndsWithIt(t *testing.T) {
	m := newFilterModel(t, filterSnapshot(), 120)
	z, _ := m.find(t, "card:Running")
	clickZone(t, m, z)
	m.lo, m.hi, m.zoomFiltered = 1, 4, true
	update(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.hi != 0 || len(m.filter) > 0 {
		t.Errorf("zoom %d..%d, filter %v after esc", m.lo, m.hi, m.filter)
	}
	// A zoom entered without one stays.
	m.lo, m.hi = 1, 4
	z, _ = m.find(t, "legend:working")
	clickZone(t, m, z)
	clickZone(t, m, z)
	if m.hi != 4 {
		t.Errorf("zoom lost: %d..%d", m.lo, m.hi)
	}
}

func TestEscHelpSaysWhatEscDoes(t *testing.T) {
	m := newFilterModel(t, filterSnapshot(), 160)
	m.parent = New(t.Context(), m.src)
	for _, tc := range []struct {
		setup func()
		want  string
	}{
		{func() {}, "Esc all campaigns"},
		{func() { m.lo, m.hi = 1, 3 }, "Esc zoom out"},
		{func() { m.filter = []string{Failed} }, "Esc show all"},
	} {
		tc.setup()
		if out := ansi.Strip(m.View()); !strings.Contains(out, tc.want) {
			t.Errorf("help lacks %q:\n%s", tc.want, out)
		}
	}
}

// A legend item whose end was cut for an ellipsis is not clickable.
func TestLegendZonesStayOnWholeText(t *testing.T) {
	s := filterSnapshot()
	for i, st := range Order { // every state has an item: a long legend
		s.Cells = append(s.Cells, Cell{ID: fmt.Sprintf("x-%d", i), State: st})
	}
	for w := 30; w <= 130; w++ {
		m := newFilterModel(t, s, w)
		m.View()
		for _, z := range slices.Clone(m.zones) {
			if z.kind == zLegend && strings.Contains(textAt(m, z), "…") {
				t.Fatalf("width %d: zone for %s covers %q", w, z.key, textAt(m, z))
			}
		}
	}
}

// Two items share a state but say different words: each filters to its own.
func TestLegendItemFiltersByItsWord(t *testing.T) {
	s := filterSnapshot()
	s.Cells = []Cell{{ID: "a", State: Done, Word: "stopped"}, {ID: "b", State: Done}, {ID: "c", State: Done, Word: "stopped"}}
	m := newFilterModel(t, s, 120)
	m.View()
	for _, z := range m.zones {
		if z.kind == zLegend && z.word == "stopped" {
			clickZone(t, m, z)
			break
		}
	}
	if got := ids(m); got != "a c" {
		t.Errorf("shows %q, want a c", got)
	}
	if out := ansi.Strip(m.View()); !strings.Contains(out, "showing 2 stopped") {
		t.Errorf("legend:\n%s", out)
	}
}
