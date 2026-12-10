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

// nowSnapshot is runningSnapshot as a campaign source sends it: with the
// strip on. Its units working, waiting or retrying are u-38,
// u-39, u-40 (working), u-42 (waiting) and u-45 (retrying).
func nowSnapshot() Snapshot {
	s := runningSnapshot()
	s.Now = true
	return s
}

func sizedModel(t *testing.T, s Snapshot, w, h int) *Model {
	t.Helper()
	src := &fakeSource{snap: s}
	m := New(t.Context(), src)
	update(t, m, tea.WindowSizeMsg{Width: w, Height: h}, snapMsg{s: s})
	return m
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// stripIDs are the units of the strip's zones, left to right; ▲ the
// retrying units' tile.
func stripIDs(m *Model) []string {
	m.View()
	var out []string
	for _, z := range m.zones {
		if z.kind == zNow {
			out = append(out, cmpOr(z.key, "▲"))
		}
	}
	return out
}

// While a campaign runs, a strip above the map holds the units waiting,
// then working, as many as one row of tiles holds and at most 16, the
// retrying ones folded into one last tile; a dim line when nothing moves;
// nothing for an ended campaign or a view that is not a campaign's.
func TestNowStrip(t *testing.T) {
	quiet := nowSnapshot()
	for i, c := range quiet.Cells {
		if slices.Contains([]string{Working, Waiting, Retrying}, c.State) {
			quiet.Cells[i].State = Done
		}
	}
	ended := nowSnapshot()
	ended.Summary = "finished 12:28 · ran 16 min"
	home := runningSnapshot() // State running, but not a campaign's own view
	many := nowSnapshot()
	for i := range 30 {
		many.Cells = append(many.Cells, Cell{ID: fmt.Sprintf("w-%02d", i), State: Working})
		many.Cells = append(many.Cells, Cell{ID: fmt.Sprintf("r-%02d", i), State: Retrying})
	}
	for _, tc := range []struct {
		name string
		snap Snapshot
		w    int
		want []string
	}{
		{"waiting, working, retrying folded", nowSnapshot(), 120, []string{"u-42", "u-38", "u-39", "u-40", "▲"}},
		{"what fits at 80", nowSnapshot(), 80, []string{"u-42", "u-38", "▲"}},
		{"at most 16", many, 400, []string{"u-42", "u-38", "u-39", "u-40", "w-00", "w-01", "w-02", "w-03", "w-04", "w-05", "w-06", "w-07", "w-08", "w-09", "w-10", "▲"}},
		{"nothing moves", quiet, 120, nil},
		{"ended", ended, 120, nil},
		{"not a campaign", home, 120, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := sizedModel(t, tc.snap, tc.w, 40)
			if got := stripIDs(m); !slices.Equal(got, tc.want) {
				t.Errorf("strip %v, want %v", got, tc.want)
			}
			reserved := tc.name == "nothing moves" || len(tc.want) > 0
			if got := m.stripRows() > 0; got != reserved {
				t.Errorf("strip rows %d, want them kept: %v", m.stripRows(), reserved)
			}
			if out := ansi.Strip(m.View()); strings.Contains(out, "nothing running") != (tc.name == "nothing moves") {
				t.Errorf("quiet line wrong:\n%s", out)
			} else if tc.name == "nothing moves" && !strings.Contains(out, "nothing running · 2 queued") {
				t.Errorf("quiet line lacks the queued count:\n%s", out)
			}
			lines := strings.Split(ansi.Strip(m.View()), "\n")
			if len(lines) > 40 {
				t.Errorf("view is %d rows on a 40-row screen", len(lines))
			}
			for i, l := range lines {
				if lw := lipgloss.Width(l); lw > tc.w-1 {
					t.Errorf("row %d is %d wide: %q", i, lw, l)
				}
			}
			if len(tc.want) == 0 {
				return
			}
			// The strip is above the map, and its tiles show their units.
			var strip, cell zone
			for _, z := range m.zones {
				switch {
				case z.kind == zNow && strip.kind != zNow:
					strip = z
				case z.kind == zCell && z.i == 0:
					cell = z
				}
			}
			if strip.y1 > cell.y0 {
				t.Errorf("strip rows %d..%d, map starts at %d", strip.y0, strip.y1, cell.y0)
			}
			if got := strings.Join(lines[strip.y0:strip.y1], "\n"); !strings.Contains(got, tc.want[0]) || !strings.Contains(got, "waiting") {
				t.Errorf("first strip tile lacks %s:\n%s", tc.want[0], got)
			}
		})
	}
}

// The map keeps every unit where it was: the same cells in spec order, at
// the same places under the strip as without it.
func TestStripLeavesTheMapAlone(t *testing.T) {
	without := sizedModel(t, runningSnapshot(), 120, 40)
	with := sizedModel(t, nowSnapshot(), 120, 40)
	a, atop := mapCells(without)
	b, btop := mapCells(with)
	if without.layout() != with.layout() {
		t.Fatalf("layouts differ: %+v and %+v", without.layout(), with.layout())
	}
	if len(a) != len(b) || btop-atop != with.stripRows() || with.stripRows() == 0 {
		t.Fatalf("%d cells at row %d, %d at row %d under a strip of %d", len(a), atop, len(b), btop, with.stripRows())
	}
	for i := range a {
		if a[i].i != b[i].i || a[i].x0 != b[i].x0 || a[i].y0-atop != b[i].y0-btop {
			t.Errorf("cell %d moved: %+v → %+v", i, a[i], b[i])
		}
		if got := textAt(with, b[i]); !strings.Contains(got, with.snap.Cells[b[i].i].ID) {
			t.Errorf("cell zone %d shows %q, want %s", i, got, with.snap.Cells[b[i].i].ID)
		}
	}
}

// A click on a strip tile selects its unit, on the map too; a second
// opens it, as a click on the map does.
func TestClickAStripTile(t *testing.T) {
	m := sizedModel(t, nowSnapshot(), 120, 40)
	var tile zone
	m.View()
	for _, z := range m.zones {
		if z.kind == zNow && z.key == "u-40" {
			tile = z
		}
	}
	if tile.kind != zNow {
		t.Fatal("no strip tile for u-40")
	}
	clickZone(t, m, tile)
	if m.detail != nil || m.cursor != 39 {
		t.Fatalf("first click: cursor %d, detail %v; want cursor 39 (u-40) and nothing open", m.cursor, m.detail)
	}
	clickZone(t, m, tile)
	if m.detail == nil || m.detailFor != "u-40" {
		t.Errorf("second click opened %q, want u-40", m.detailFor)
	}
}

// The strip's running agents are the first screens read.
func TestStripAgentsTailFirst(t *testing.T) {
	s := nowSnapshot()
	for i, c := range s.Cells {
		s.Cells[i].Agent, s.Cells[i].Live = c.ID+"-1", c.State == Working || c.State == Waiting
	}
	m := sizedModel(t, s, 120, 40)
	if got, want := m.wantTails(), []string{"u-42-1", "u-38-1", "u-39-1", "u-40-1"}; !slices.Equal(got, want) {
		t.Errorf("tails %v, want %v", got, want)
	}
	if out := ansi.Strip(m.View()); !strings.Contains(out, "screen text") {
		t.Errorf("strip tiles lack the live screen:\n%s", out)
	}
}

// mapCells are the map's cell zones and the row it starts at.
func mapCells(m *Model) (out []zone, top int) {
	m.View()
	top = -1
	for _, z := range m.zones {
		if z.kind == zCell {
			if top < 0 {
				top = z.y0
			}
			out = append(out, z)
		}
	}
	return out, top
}

// The strip keeps its rows while the campaign runs: the map stays put when
// the last unit stops working and when one starts again.
func TestStripKeepsItsRows(t *testing.T) {
	busy := nowSnapshot()
	quiet := nowSnapshot()
	for i, c := range quiet.Cells {
		if slices.Contains([]string{Working, Waiting, Retrying}, c.State) {
			quiet.Cells[i].State = Queued
		}
	}
	for _, size := range [][2]int{{120, 40}, {80, 24}, {200, 60}} {
		m := sizedModel(t, busy, size[0], size[1])
		lay := m.layout()
		a, atop := mapCells(m)
		update(t, m, snapMsg{s: quiet})
		b, btop := mapCells(m)
		if m.layout() != lay || atop != btop || !slices.Equal(a, b) {
			t.Errorf("%dx%d: the map moved when nothing was left working: %+v at %d → %+v at %d", size[0], size[1], lay, atop, m.layout(), btop)
		}
		if n := len(strings.Split(m.View(), "\n")); n > size[1] {
			t.Errorf("%dx%d: quiet view is %d rows", size[0], size[1], n)
		}
	}
}

// A click on the retrying tile shows only the retrying units, as their
// legend item does; a second shows all.
func TestClickTheRetryingTile(t *testing.T) {
	m := sizedModel(t, nowSnapshot(), 120, 40)
	m.View()
	var fold zone
	for _, z := range m.zones {
		if z.kind == zNow && z.key == "" {
			fold = z
		}
	}
	if fold.kind != zNow {
		t.Fatal("no retrying tile")
	}
	if got := zoneText(m, fold); !strings.Contains(got, "▲ 1 unit") || !strings.Contains(got, "retrying") || !strings.Contains(got, "u-45") {
		t.Errorf("retrying tile:\n%s", got)
	}
	clickZone(t, m, fold)
	if got := ids(m); got != "u-45" {
		t.Errorf("shows %q, want u-45", got)
	}
	clickZone(t, m, fold)
	if len(m.visible()) != len(m.snap.Cells) {
		t.Errorf("second click shows %q, want all", ids(m))
	}
}

// A strip tile picked while its unit is not on the map stays picked only
// until the cursor moves; the strip selects nothing while the findings
// take the keys; and the map keeps minMapRows under a focus line.
func TestStripSelection(t *testing.T) {
	m := sizedModel(t, nowSnapshot(), 120, 40)
	z, _ := m.find(t, "legend:"+Done)
	clickZone(t, m, z) // u-38 is no longer on the map
	m.View()
	for _, z := range m.zones {
		if z.kind == zNow && z.key == "u-38" {
			clickZone(t, m, z)
		}
	}
	if m.picked != nowPick("u-38") {
		t.Fatalf("picked %q, want u-38's tile", m.picked)
	}
	for _, k := range []string{"down"} { // n does nothing here: no unit on the filtered map calls for a look
		m.picked = nowPick("u-38")
		m.key(k)
		if m.picked != "" {
			t.Errorf("%s left the tile picked", k)
		}
	}
	for name, act := range map[string]func(){"a filter click": m.clickRetrying, "esc": m.clearFilter} {
		m.picked = nowPick("u-38")
		act()
		if m.picked != "" {
			t.Errorf("%s left the tile picked", name)
		}
	}
	m.clearFilter()
	if m.cursorUnit() == "" {
		t.Fatal("no unit under the cursor")
	}
	m.inList = true
	if got := m.cursorUnit(); got != "" {
		t.Errorf("cursor unit %q while the findings take the keys", got)
	}
	m.clickNow("u-40")
	if m.inList || m.cursorUnit() != "u-40" {
		t.Errorf("a strip click left the keys in the findings (%v) or the cursor off u-40 (%q)", m.inList, m.cursorUnit())
	}
	for h := 14; h <= 40; h++ {
		m := sizedModel(t, nowSnapshot(), 120, h)
		if m.stripRows() == 0 {
			continue
		}
		if left := h - m.chromeRows() - m.listRows() - m.stripRows() - 1; left < minMapRows {
			t.Errorf("height %d: the map keeps %d rows under a strip of %d and a focus line", h, left, m.stripRows())
		}
		if n := len(strings.Split(m.View(), "\n")); n > h {
			t.Errorf("height %d: view is %d rows", h, n)
		}
	}
}
