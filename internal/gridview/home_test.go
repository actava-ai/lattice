package gridview

import (
	"math"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// The 95% Wilson interval, in whole percent.
func TestWilson(t *testing.T) {
	for _, tc := range []struct {
		s, n   int
		lo, hi int
		ok     bool
	}{
		{9, 11, 52, 95, true},
		{45, 47, 86, 99, true},
		{0, 1, 0, 79, true},
		{1, 1, 21, 100, true},
		{0, 0, 0, 0, false},
		{3, 2, 0, 0, false},
	} {
		lo, hi, ok := Wilson(tc.s, tc.n)
		if ok != tc.ok || ok && (pct(lo) != tc.lo || pct(hi) != tc.hi) {
			t.Errorf("Wilson(%d, %d) = %d–%d %v, want %d–%d %v", tc.s, tc.n, pct(lo), pct(hi), ok, tc.lo, tc.hi, tc.ok)
		}
		if ok && (lo < 0 || hi > 1 || math.IsNaN(lo)) {
			t.Errorf("Wilson(%d, %d) = %v–%v, out of [0, 1]", tc.s, tc.n, lo, hi)
		}
	}
}

// homeModel is a home over src at w×h.
func homeModel(t *testing.T, src *earlierSrc, w, h int) *Model {
	t.Helper()
	m := inGrid(New(t.Context(), src))
	s, _ := src.Snapshot(t.Context())
	update(t, m, tea.WindowSizeMsg{Width: w, Height: h}, snapMsg{s: s})
	return m
}

// The empty lattice teaches and is not a zone: no cell, and a click on it
// does nothing. Under 70 columns the lattice goes and the words stay.
func TestEmptyHomeLatticeIsNotAZone(t *testing.T) {
	m := homeModel(t, &earlierSrc{}, 100, 30)
	out := ansi.Strip(m.View())
	for _, want := range []string{"∘───∘", "No campaigns yet.", "Every unit fills one site", `"Score the S&P 500`, "► working", "A accounts · g what's new · ? keys"} {
		if !strings.Contains(out, want) {
			t.Errorf("the empty home lacks %q:\n%s", want, out)
		}
	}
	for _, z := range m.zones {
		if z.kind == zCell {
			t.Errorf("the empty lattice has a cell zone: %+v", z)
		}
	}
	for y := 2; y < 10; y++ {
		if _, cmd := m.click(8, y); cmd != nil || m.cursor != 0 {
			t.Errorf("a click on the lattice at row %d did something", y)
		}
	}
	narrow := ansi.Strip(homeModel(t, &earlierSrc{}, 60, 20).View())
	if strings.Contains(narrow, "∘") || !strings.Contains(narrow, "No campaigns yet.") || strings.Contains(narrow, "site of the lattice") {
		t.Errorf("the empty home at 60 columns:\n%s", narrow)
	}
}

// With earlier campaigns on this machine the empty home says so, and e
// shows them as a second section, not mixed in; e again hides them. With
// none, e says so and the Keys page leaves it out.
func TestHomeEarlierToggles(t *testing.T) {
	src := &earlierSrc{session: threeSites(), earlier: earlierOf(manySites(5))}
	m := homeModel(t, src, 100, 40)
	if len(m.snap.Cells) != 3 || strings.Contains(ansi.Strip(m.View()), "Earlier ·") {
		t.Fatalf("before e: %d cells", len(m.snap.Cells))
	}
	send(t, m, "e")
	out := ansi.Strip(m.View())
	if len(m.snap.Cells) != 8 || !strings.Contains(out, "This session · 3") || !strings.Contains(out, "Earlier · 5") || !strings.Contains(lastRow(m.View()), "e this session only") ||
		!strings.Contains(out, "3 this session, 5 earlier; each most urgent first") {
		t.Errorf("after e: %d cells:\n%s", len(m.snap.Cells), out)
	}
	send(t, m, "e")
	if len(m.snap.Cells) != 3 || src.on {
		t.Errorf("e again: %d cells, source on %v", len(m.snap.Cells), src.on)
	}
	empty := homeModel(t, &earlierSrc{earlier: earlierOf(manySites(14))}, 100, 30)
	if out := ansi.Strip(empty.View()); !strings.Contains(out, "Earlier: 14 campaigns, the last lr-sweep") || lastRow(empty.View()) != "e earlier · ? keys · q leave grid" {
		t.Errorf("an empty session with earlier campaigns:\n%s", out)
	}
	none := homeModel(t, &earlierSrc{session: threeSites()}, 100, 30)
	send(t, none, "e")
	if bar := lastRow(none.View()); !strings.HasPrefix(bar, "e: no earlier campaigns · ") {
		t.Errorf("e with no earlier campaigns: %q", bar)
	}
	send(t, none, "?")
	if page := ansi.Strip(none.View()); strings.Contains(page, "from before this session") || !strings.Contains(page, "search the campaigns by name, id or headline") {
		t.Errorf("the Keys page of a home with no earlier campaigns:\n%s", page)
	}
}

// / on the home searches the campaigns by name, id and headline and
// narrows the map; Esc shows them all again.
func TestHomeSearch(t *testing.T) {
	for _, tc := range []struct{ query, want string }{{"melt", "c1208"}, {"c1213", "c1213"}, {"nist", "c1208"}, {"zzz", ""}} {
		m := homeModel(t, &earlierSrc{session: threeSites()}, 100, 30)
		send(t, m, "/")
		if bar := lastRow(m.View()); !strings.HasPrefix(bar, "type to search: ") {
			t.Fatalf("/ on the home: %q", bar)
		}
		for _, r := range tc.query {
			send(t, m, string(r))
		}
		send(t, m, "enter")
		if got := ids(m); got != tc.want {
			t.Errorf("search %q shows %q, want %q", tc.query, got, tc.want)
		}
		if out := ansi.Strip(m.View()); tc.want == "" && !strings.Contains(out, `no campaign matches "zzz"`) {
			t.Errorf("a search that matches nothing:\n%s", out)
		}
		send(t, m, "esc")
		if len(m.visible()) != 3 || m.siteQuery != "" {
			t.Errorf("esc after %q: %q", tc.query, ids(m))
		}
	}
}

// Tiles move in two dimensions and a click selects one, a second opens it.
func TestHomeTilesMoveAndClick(t *testing.T) {
	src := &earlierSrc{session: manySites(7)}
	m := homeModel(t, src, 100, 40)
	if lay := m.layout(); lay.Mode != ModeSite || lay.Cols != 5 || lay.Rows != 2 {
		t.Fatalf("7 campaigns at 100x40: %+v", lay)
	}
	for _, tc := range []struct {
		key  string
		want int
	}{{"right", 1}, {"down", 6}, {"down", 6}, {"l", 6}, {"up", 1}, {"left", 0}, {"left", 0}, {"j", 5}} {
		send(t, m, tc.key)
		if m.cursor != tc.want {
			t.Errorf("%s: cursor %d, want %d", tc.key, m.cursor, tc.want)
		}
	}
	m.View()
	var at zone
	for _, z := range m.zones {
		if z.kind == zCell && z.i == 3 {
			at = z
		}
	}
	if _, cmd := m.click(at.x0+2, at.y0+3); cmd != nil || m.cursor != 3 {
		t.Fatalf("the first click on tile 3: cursor %d", m.cursor)
	}
	if _, cmd := m.click(at.x0+2, at.y0+3); cmd == nil {
		t.Error("the second click on tile 3 did not open it")
	} else if msg, ok := cmd().(drillMsg); !ok || msg.cell != src.session[3].ID {
		t.Errorf("the second click opened %+v, want %s", msg, src.session[3].ID)
	}
}

// A bond joins two tiles side by side on one pool, and nothing else; the
// caption says what it means only when one is drawn. The cursor's tile
// is the heavy box.
func TestHomeBondsAndTheSelectedTile(t *testing.T) {
	m := homeModel(t, &earlierSrc{session: threeSites()}, 100, 30)
	rows := strings.Split(ansi.Strip(m.View()), "\n")
	top := 3 // the header, the accounts line, a blank
	if !strings.HasPrefix(strings.TrimSpace(rows[top]), "┏") || strings.Count(rows[top], "┌") != 2 {
		t.Fatalf("the first tile is not the heavy box:\n%s", strings.Join(rows, "\n"))
	}
	if bond := rows[top+bondRow]; strings.Count(bond, "────") != 1 || !strings.Contains(bond, "┃────│") {
		t.Errorf("the bond row %q: want one bond, between the two science tiles", bond)
	}
	if !strings.Contains(strings.Join(rows, "\n"), "a bond joins campaigns on one pool") {
		t.Error("the caption leaves out the bond")
	}
	apart := threeSites()
	apart[1].Site.Pool = "other"
	out := ansi.Strip(homeModel(t, &earlierSrc{session: apart}, 100, 30).View())
	if strings.Contains(out, "────│") || strings.Contains(out, "a bond joins") {
		t.Errorf("tiles on three pools are bonded:\n%s", out)
	}
}

// The record under the map: a running campaign's counts, how many
// succeeded with the interval, its finding and its bar; an ended one's
// Δt; one line under 80 columns.
func TestHomeRecord(t *testing.T) {
	m := homeModel(t, &earlierSrc{session: threeSites()}, 100, 30)
	out := ansi.Strip(m.View())
	for _, want := range []string{
		"▸ lr-sweep  c1211 · running · science · n = 40 · 9 done · 12 working · 17 queued · 2 failed",
		"succeeded 9/11 (82%, 95% CI 52–95%) · ★ 1 · $7.00 of $50.00 · Δt 22m",
		"★ lr 3e-4 diverges after step 800",
		"███",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the record lacks %q:\n%s", want, out)
		}
	}
	send(t, m, "right")
	out = ansi.Strip(m.View())
	if !strings.Contains(out, "▸ melting-pts  c1208 · finished · science · n = 47 · Δt 12m") || !strings.Contains(out, "succeeded 47/47 (95% CI 92–100%) · ★ 4 · $1.34 a unit · $63.00 spent") ||
		!strings.Contains(out, "Melting points agree with NIST") {
		t.Errorf("an ended campaign's record:\n%s", out)
	}
	narrow := ansi.Strip(homeModel(t, &earlierSrc{session: threeSites()}, 60, 20).View())
	if !strings.Contains(narrow, "▸ lr-sweep  succeeded 9/11 (52–95%) · ★ 1 · 22m") || strings.Contains(narrow, "95% CI") {
		t.Errorf("the record at 60 columns:\n%s", narrow)
	}
}

// Many campaigns fall back to rows of names with the record between
// rules; more still to dots.
func TestHomeFallsBackToNames(t *testing.T) {
	for _, tc := range []struct {
		n, w, h int
		mode    string
	}{{3, 100, 30, ModeSite}, {3, 60, 20, ModeLine}, {40, 100, 30, ModeRow}, {400, 100, 30, ModeDot}} {
		m := homeModel(t, &earlierSrc{session: manySites(tc.n)}, tc.w, tc.h)
		if lay := m.layout(); lay.Mode != tc.mode {
			t.Errorf("%d campaigns at %dx%d: %s, want %s", tc.n, tc.w, tc.h, lay.Mode, tc.mode)
		}
		if out := ansi.Strip(m.View()); !strings.Contains(out, "▸ tox-panel-0") || !strings.Contains(out, counted(tc.n, "campaign")+", most urgent first") {
			t.Errorf("%d campaigns at %dx%d:\n%s", tc.n, tc.w, tc.h, out)
		}
	}
}

// The home's keys follow the tables' rules: none bound twice, e and / in
// plain words on the Keys page, n stops only where a campaign calls for
// a look.
func TestHomeKeysTable(t *testing.T) {
	m := homeModel(t, &earlierSrc{session: manySites(7), earlier: earlierOf(manySites(2))}, 120, 40)
	seen := map[string]bool{}
	for _, b := range m.binds(onMap) {
		for _, k := range b.keys {
			if seen[k] {
				t.Errorf("the home binds %q twice", k)
			}
			seen[k] = true
		}
	}
	send(t, m, "?")
	page := flat(ansi.Strip(strings.Join(m.keysLines(), "\n")))
	for _, want := range []string{"e show the campaigns from before this session too", "/ search the campaigns by name, id or headline"} {
		if !strings.Contains(page, want) {
			t.Errorf("the Keys page lacks %q:\n%s", want, page)
		}
	}
	send(t, m, "esc", "n")
	if m.cursor != 1 {
		t.Errorf("n from the first went to %d, want 1, the other failing campaign", m.cursor)
	}
	send(t, m, "n")
	if m.cursor != 2 {
		t.Errorf("n went to %d, want 2, the stopped runner", m.cursor)
	}
}

// A running campaign's record leaves out spend a unit: its spend counts
// attempts under way and retries no unit has to show.
func TestHomeRecordSpendAUnitOnceEnded(t *testing.T) {
	lr := threeSites()[0]
	lines := siteRecord(lr, homeAt)
	if strings.Contains(lines[1], "a unit") {
		t.Errorf("a running campaign's record: %q", lines[1])
	}
	lr.Site.Running, lr.Site.Ended = false, homeAt
	if lines := siteRecord(lr, homeAt); !strings.Contains(lines[1], "$0.64 a unit") {
		t.Errorf("an ended campaign's record: %q", lines[1])
	}
}

// A chip with the ✖ mark keeps a blank before the next chip, its name a
// column shorter.
func TestChipAlertKeepsItsGap(t *testing.T) {
	m := homeModel(t, &earlierSrc{session: manySites(3)}, 100, 30)
	row := ansi.Strip(m.chipGrid(Layout{Mode: ModeChip, Per: 1, CellW: ChipW, TileH: 1, Cols: 3, Rows: 1, Cells: 3}, m.snap.Cells))
	if !strings.Contains(row, "► tox-p✖ ► sp500✖ ● go-126") {
		t.Errorf("chips with alerts: %q", row)
	}
	plain := []Cell{{ID: "method-042", State: Working, Alert: true}, {ID: "method-043", State: Done}}
	if row := ansi.Strip(m.chipGrid(Layout{Mode: ModeChip, Per: 1, CellW: ChipW, Cols: 2, Rows: 1, Cells: 2}, plain)); !strings.Contains(row, "042✖ ") {
		t.Errorf("a unit's chip with an alert: %q", row)
	}
}

// The empty lattice grows with the pane, from 3x2 sites, and the block
// keeps the accounts line on every pane.
func TestEmptyLatticeGrowsWithThePane(t *testing.T) {
	sites := func(w, h int) int {
		return strings.Count(ansi.Strip(homeModel(t, &earlierSrc{}, w, h).View()), "∘")
	}
	small, big := sites(100, 30), sites(200, 50)
	if small < 6 || big <= small {
		t.Errorf("sites at 100x30: %d, at 200x50: %d; want at least 6, and more on the bigger pane", small, big)
	}
	for _, size := range [][2]int{{70, 12}, {80, 24}, {100, 30}, {200, 50}, {200, 80}} {
		if out := ansi.Strip(homeModel(t, &earlierSrc{}, size[0], size[1]).View()); !strings.Contains(out, "accounts ") {
			t.Errorf("the empty home at %dx%d has no accounts line:\n%s", size[0], size[1], out)
		}
	}
}

// On an empty home / and e do nothing and say why; with campaigns and no
// earlier ones, / works and e says why.
func TestHomeKeysThatDoNothingSaySo(t *testing.T) {
	for _, tc := range []struct {
		name, key, says string
		src             *earlierSrc
	}{
		{"an empty home", "/", "/: no campaigns to search", &earlierSrc{}},
		{"an empty home", "e", "e: no earlier campaigns", &earlierSrc{}},
		{"a home", "e", "e: no earlier campaigns", &earlierSrc{session: threeSites()}},
	} {
		m := homeModel(t, tc.src, 100, 30)
		send(t, m, tc.key)
		if bar := lastRow(m.View()); !strings.HasPrefix(bar, tc.says+" · ") || m.siteTyping {
			t.Errorf("%s, %s: the bar is %q, want %q first", tc.name, tc.key, bar, tc.says)
		}
	}
}
