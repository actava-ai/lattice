package gridview

import (
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// The mockups at the dashboard's sizes: no row wider than the
// pane, the cursor's tile the heavy box, every bond's words drawn while
// the map is in bands, and the mode each size gets pinned.
func TestCampaignFixtures(t *testing.T) {
	snaps := []func() Snapshot{antSnap, assaySnap, migrateSnap, pipelineSnap}
	for _, tc := range []struct {
		snap, w, h int
		mode       string
		per        int
		flat       bool
	}{
		{0, 60, 20, ModeChip, 1, false}, {0, 60, 30, ModeLine, 1, false}, {0, 60, 70, ModeLine, 1, false},
		{0, 100, 20, ModeRow, 1, false}, {0, 100, 30, ModeRow, 1, false}, {0, 100, 70, ModeTile, 1, false},
		{0, 250, 20, ModeRow, 1, false}, {0, 250, 30, ModeRow, 1, false}, {0, 250, 70, ModeTile, 1, false},
		{1, 60, 20, ModeDot, 9, true}, {1, 60, 30, ModeDot, 5, false}, {1, 60, 70, ModeDot, 1, false},
		{1, 100, 20, ModeDot, 3, true}, {1, 100, 30, ModeDot, 6, false}, {1, 100, 70, ModeDot, 1, false},
		{1, 250, 20, ModeDot, 1, true}, {1, 250, 30, ModeDot, 1, true}, {1, 250, 70, ModeRow, 1, false},
		{2, 60, 20, ModeDot, 1, false}, {2, 60, 30, ModeChip, 1, false}, {2, 60, 70, ModeLine, 1, false},
		{2, 100, 20, ModeDot, 1, false}, {2, 100, 30, ModeChip, 1, false}, {2, 100, 70, ModeLine, 1, false},
		{2, 250, 20, ModeChip, 1, false}, {2, 250, 30, ModeRow, 1, false}, {2, 250, 70, ModeTile, 1, false},
		{3, 60, 20, ModeDot, 2, true}, {3, 60, 30, ModeDot, 2, false}, {3, 60, 70, ModeDot, 1, false},
		{3, 100, 20, ModeDot, 1, true}, {3, 100, 30, ModeDot, 3, false}, {3, 100, 70, ModeChip, 1, false},
		{3, 250, 20, ModeDot, 1, true}, {3, 250, 30, ModeDot, 1, true}, {3, 250, 70, ModeRow, 1, false},
	} {
		s := snaps[tc.snap]()
		m := campaignModel(t, s, tc.w, tc.h)
		name := s.Title
		out := ansi.Strip(m.View())
		checkFrame(t, name, out, tc.w, tc.h)
		p := m.bandPlan()
		if p.mode != tc.mode || p.per != tc.per || (p.flat > 0) != tc.flat {
			t.Errorf("%s at %dx%d: mode %s per %d flat %d, want %s per %d flat %v", name, tc.w, tc.h, p.mode, p.per, p.flat, tc.mode, tc.per, tc.flat)
		}
		if p.mode == ModeTile && !strings.Contains(out, "┏ "+s.Cells[0].label()) {
			t.Errorf("%s at %dx%d: the cursor's tile is not the heavy box:\n%s", name, tc.w, tc.h, out)
		}
		if p.flat > 0 {
			if !strings.Contains(out, "layers: a unit's needs") {
				t.Errorf("%s at %dx%d: the flat map does not say where the needs are:\n%s", name, tc.w, tc.h, out)
			}
			continue
		}
		for _, b := range s.Bands {
			if b.Bond != "" && !strings.Contains(out, b.Bond[:min(len(b.Bond), 14)]) {
				t.Errorf("%s at %dx%d: bond %q not drawn:\n%s", name, tc.w, tc.h, b.Bond, out)
			}
		}
	}
}

// ↓ from a band's last row lands on the next band, ↑ comes back.
func TestDownCrossesBands(t *testing.T) {
	m := campaignModel(t, antSnap(), 100, 45)
	m.goUnit("research-008")
	update(t, m, tea.KeyMsg{Type: tea.KeyDown})
	if c, _, _ := m.slotCell(m.cursor); c.ID != "synthesis" {
		t.Fatalf("down from research-008 is on %s", c.ID)
	}
	update(t, m, tea.KeyMsg{Type: tea.KeyUp})
	if c, _, _ := m.slotCell(m.cursor); !strings.HasPrefix(c.ID, "research-00") {
		t.Errorf("up from synthesis is on %s", c.ID)
	}
	m.goUnit("research-001")
	update(t, m, tea.KeyMsg{Type: tea.KeyRight})
	if c, _, _ := m.slotCell(m.cursor); c.ID != "research-002" {
		t.Errorf("right from research-001 is on %s", c.ID)
	}
}

// [ goes to what the unit needs, the most urgent first, and again to the
// next; ] with nothing that needs the unit says so.
func TestNeedsKeys(t *testing.T) {
	m := campaignModel(t, migrateSnap(), 100, 45)
	m.goUnit("verify")
	press := func(k string) string {
		update(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)})
		c, _, _ := m.slotCell(m.cursor)
		return c.ID
	}
	first := press("[")
	if c, _, _ := m.slotCell(m.cursor); c.State != Failed {
		t.Fatalf("[ from verify is on %s, %s; want a failed unit", first, c.State)
	}
	if second := press("["); second == first || second == "" {
		t.Errorf("[ again stays on %s", second)
	}
	m.goUnit("verify")
	press("]")
	if !strings.Contains(m.note, "]: nothing needs verify") {
		t.Errorf("] on verify says %q", m.note)
	}
	m.goUnit("migrate-001")
	if got := press("]"); got != "verify" {
		t.Errorf("] from migrate-001 is on %s", got)
	}
}

// The Keys page lists [ ] only where a bond is drawn: a campaign of one
// group has none.
func TestKeysPageListsNeedsOnlyWithABond(t *testing.T) {
	one := antSnap()
	one.Cells, one.Bands = one.Cells[:9], one.Bands[:1]
	for _, tc := range []struct {
		name string
		s    Snapshot
		want bool
	}{{"bonded", antSnap(), true}, {"one group", one, false}} {
		m := campaignModel(t, tc.s, 100, 45)
		listed := slices.ContainsFunc(m.liveBinds(onMap), func(b bind) bool { return b.show == "[ ]" })
		if listed != tc.want {
			t.Errorf("%s: [ ] listed %v, want %v", tc.name, listed, tc.want)
		}
		out := ansi.Strip(m.View())
		if strings.Contains(out, "a bond:") != tc.want || strings.Contains(out, "[ ] needs") != tc.want {
			t.Errorf("%s: the caption or the help bar says a bond: %v, want %v:\n%s", tc.name, !tc.want, tc.want, out)
		}
	}
}

// A click on a band's header shows only its units; Esc shows all again.
func TestBandHeaderClickFilters(t *testing.T) {
	m := campaignModel(t, migrateSnap(), 100, 45)
	out := ansi.Strip(m.View())
	y := slices.IndexFunc(strings.Split(out, "\n"), func(r string) bool { return strings.HasPrefix(r, " verify · n = 1") })
	if y < 0 {
		t.Fatalf("no verify header:\n%s", out)
	}
	update(t, m, tea.MouseMsg{X: 3, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if n := len(m.visible()); n != 1 || !strings.Contains(ansi.Strip(m.View()), "verify only · Esc shows all") {
		t.Fatalf("the click shows %d units:\n%s", n, ansi.Strip(m.View()))
	}
	update(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if n := len(m.visible()); n != 41 {
		t.Errorf("Esc shows %d units", n)
	}
}

// The succeeded interval: shown from five ended units, the percentage
// left out when all succeeded.
func TestSucceeded(t *testing.T) {
	for _, tc := range []struct {
		s, n  int
		short bool
		want  string
	}{
		{0, 0, false, ""},
		{1, 1, false, "succeeded 1/1"},
		{3, 4, false, "succeeded 3/4"},
		{9, 9, false, "succeeded 9/9 (95% CI 70–100%)"},
		{34, 40, false, "succeeded 34/40 (85%, 95% CI 71–93%)"},
		{34, 40, true, "succeeded 34/40 (71–93%)"},
	} {
		if got := Succeeded(tc.s, tc.n, tc.short); got != tc.want {
			t.Errorf("Succeeded(%d, %d) = %q, want %q", tc.s, tc.n, got, tc.want)
		}
	}
}

// The Results table counts a unit's findings in its n column, where the
// list said "+N"; the Failed list keeps its +N for the units of a cause.
func TestResultsHaveAnNColumn(t *testing.T) {
	out := ansi.Strip(campaignModel(t, antSnap(), 100, 45).View())
	for _, want := range []string{"unit           n   at     finding", "★ research-009   5   ", "  synthesis      1   "} {
		if !strings.Contains(out, want) {
			t.Errorf("the table lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "research-009 +4") {
		t.Errorf("the table says +N:\n%s", out)
	}
	if b := ansi.Strip(campaignModel(t, assaySnap(), 100, 45).View()); !strings.Contains(b, "assay-006 +9") {
		t.Errorf("the Failed list lost its +N:\n%s", b)
	}
}

// The report is one line: its title and R; with none, why not.
func TestReportIsOneLine(t *testing.T) {
	a := ansi.Strip(campaignModel(t, antSnap(), 100, 45).View())
	if !strings.Contains(a, " ▤ ANT (Anthropic, PBC): next-week forecast") || !strings.Contains(a, "R report\n") {
		t.Errorf("no report line:\n%s", a)
	}
	c := ansi.Strip(campaignModel(t, migrateSnap(), 100, 45).View())
	if !strings.Contains(c, " ▤ no report: verify, the unit that combines the others, did not run\n") {
		t.Errorf("no why:\n%s", c)
	}
}

// The fixtures agree with themselves, as the real source's numbers do: a
// band counts its own units, findings and spend; a unit's ★N is its
// findings in the list; the progress or the outcome counts the cells; the
// Failed list holds every failed unit once. A preview of them can then
// only show a mismatch the view made.
func TestFixturesAgree(t *testing.T) {
	for _, f := range []func() Snapshot{antSnap, assaySnap, migrateSnap, pipelineSnap} {
		s := f()
		per := map[string]int{}
		for _, it := range s.Recent {
			per[it.Unit]++
		}
		failed := 0
		for _, b := range s.Bands {
			done, fail, found, spent := 0, 0, 0, 0.0
			for _, c := range s.Cells[b.From : b.From+b.N] {
				switch c.State {
				case Done, Found, Recovered, Hollow:
					done++
				case Failed:
					fail++
				}
				if per[c.ID] != c.Unit.Findings {
					t.Errorf("%s: %s has ★%d but %d findings listed", s.Title, c.ID, c.Unit.Findings, per[c.ID])
				}
				found += c.Unit.Findings
				spent += c.Unit.Spent
			}
			if b.Done != done || b.Failed != fail || b.Findings != found || b.Spent != spent {
				t.Errorf("%s: band %s says %d done, %d failed, ★ %d, $%.2f; its units %d, %d, %d, $%.2f", s.Title, b.Name, b.Done, b.Failed, b.Findings, b.Spent, done, fail, found, spent)
			}
			failed += fail
		}
		listed := 0
		for _, it := range s.Alerts {
			listed += max(1, len(it.Units))
		}
		if listed != failed {
			t.Errorf("%s: the Failed list holds %d units, %d failed", s.Title, listed, failed)
		}
		if o := s.Outcome; o != nil && (o.N != len(s.Cells) || o.Findings != len(s.Recent) || o.Ended-o.Done != failed) {
			t.Errorf("%s: outcome %+v disagrees with the cells", s.Title, o)
		}
		if p := s.Progress; p != nil && (p.Planned != len(s.Cells) || p.Failed != failed) {
			t.Errorf("%s: progress %+v disagrees with the cells", s.Title, p)
		}
	}
}

// n walks 5000 units in one layout, not one a unit.
func TestNextAlertAtFiveThousand(t *testing.T) {
	s := Snapshot{Title: "Campaign big", State: "running", Taken: bandsAt}
	bandOf(&s, "prep", 1, "", func(int, *Cell) {})
	bandOf(&s, "assay", 5000, "every assay needs prep", func(i int, c *Cell) {
		if i == 4990 {
			c.State = Failed
		}
	})
	m := campaignModel(t, s, 200, 50)
	start := time.Now()
	update(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("n")})
	if took := time.Since(start); took > 200*time.Millisecond {
		t.Errorf("n took %v", took)
	}
	if c, _, _ := m.slotCell(m.cursor); c.State != Failed {
		t.Errorf("n is on %s, %s", c.ID, c.State)
	}
}

// [ and ] look among every unit, and a filter that hides the one they go
// to goes, as Esc would take it.
func TestNeedsKeysUnderABandFilter(t *testing.T) {
	m := campaignModel(t, migrateSnap(), 100, 45)
	m.clickBand(0) // migrate only: verify is hidden
	m.goUnit("migrate-001")
	update(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("]")})
	if c, _, _ := m.slotCell(m.cursor); c.ID != "verify" || len(m.filter) > 0 {
		t.Errorf("] under the filter is on %s, filter %v, note %q", c.ID, m.filter, m.note)
	}
}

// The flat fallback counts layers, not bands: two bands at one depth are
// one layer. A narrow record keeps the unit's needs, which the legend
// points to.
func TestFlatCountsLayers(t *testing.T) {
	s := antSnap()
	s.Bands[1].Depth = 0 // two bands of one layer, then a third below
	s.Bands = append(s.Bands, Band{Name: "audit", From: len(s.Cells), N: 1, Depth: 1})
	s.Cells = append(s.Cells, Cell{ID: "audit", State: Queued, Unit: &UnitInfo{Group: "audit", NeedsText: "needs synthesis, not done yet"}})
	m := campaignModel(t, s, 60, 16)
	m.goUnit("audit")
	out := ansi.Strip(m.View())
	if m.bandPlan().flat == 0 || !strings.Contains(out, "2 layers: a unit's needs") || !strings.Contains(out, "needs synthesis, not done yet") {
		t.Errorf("a short pane, flat %d:\n%s", m.bandPlan().flat, out)
	}
}

// An ended campaign's outcome fits one line: the end time goes first, then
// the cost a unit, then the budget, then the interval says itself short.
func TestOutcomeFitsOneLine(t *testing.T) {
	o := Outcome{N: 41, Done: 34, Ended: 40, Findings: 3, Spent: 48.2, Budget: 80, Ran: 52 * time.Minute, At: "09:58"}
	full := o.Text()
	for _, tc := range []struct {
		w    int
		want string
	}{
		{200, full},
		{len([]rune(full)) - 1, strings.TrimSuffix(full, " · 09:58")},
		{80, "n = 41 · succeeded 34/40 (85%, 95% CI 71–93%) · ★ 3 · $48.20 of $80.00 · Δt 52m"},
		{70, "n = 41 · succeeded 34/40 (85%, 95% CI 71–93%) · ★ 3 · $48.20 · Δt 52m"},
		{57, "n = 41 · succeeded 34/40 (71–93%) · ★ 3 · $48.20 · Δt 52m"},
	} {
		if got := o.fit(tc.w); len(got) != 1 || got[0] != tc.want {
			t.Errorf("at %d: %q, want %q", tc.w, got, tc.want)
		}
	}
	if got := o.fit(40); len(got) < 2 || strings.Join(got, " · ") != "n = 41 · succeeded 34/40 (71–93%) · ★ 3 · $48.20 · Δt 52m" {
		t.Errorf("at 40, wrapped whole: %q", got)
	}
}
