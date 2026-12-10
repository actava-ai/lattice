package gridview

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// homeCase is one of the home's mockups, drawn by a model at w×h.
type homeCase struct {
	name string
	m    func(t *testing.T, w, h int) *Model
}

// homeCases are the home's mockups: an empty first run, an empty session
// with earlier campaigns, one and three campaigns, 40, and 400 with the
// earlier ones shown.
func homeCases() []homeCase {
	plain := func(cells func() []Cell) func(t *testing.T, w, h int) *Model {
		return func(t *testing.T, w, h int) *Model { t.Helper(); return inGrid(sizedModel(t, homeSnap(cells()), w, h)) }
	}
	withEarlier := func(session func() []Cell, earlier int, on bool) func(t *testing.T, w, h int) *Model {
		return func(t *testing.T, w, h int) *Model {
			t.Helper()
			src := &earlierSrc{session: session(), earlier: earlierOf(manySites(earlier)), on: on}
			m := inGrid(New(t.Context(), src))
			s, _ := src.Snapshot(t.Context())
			update(t, m, tea.WindowSizeMsg{Width: w, Height: h}, snapMsg{s: s})
			return m
		}
	}
	return []homeCase{
		{"empty, first run", plain(func() []Cell { return nil })},
		{"empty, earlier campaigns", withEarlier(func() []Cell { return nil }, 14, false)},
		{"one campaign", plain(func() []Cell { return threeSites()[:1] })},
		{"three campaigns", plain(threeSites)},
		{"local agents and two campaigns", plain(func() []Cell {
			local := Cell{ID: "local agents", State: Waiting, Word: "waiting", Line: "4 agents · 1 waiting · 2 working"}
			return append([]Cell{local}, threeSites()[:2]...)
		})},
		{"40 campaigns", plain(func() []Cell { return manySites(40) })},
		{"400 campaigns", plain(func() []Cell { return manySites(400) })},
		{"40 and 360 earlier", withEarlier(func() []Cell { return manySites(40) }, 360, true)},
	}
}

// TestHomePreview draws every mockup of the home at 100x30, 60x20, 200x50
// and 80x24, and on the dashboard's narrowest and shortest panes, and
// fails on a row wider than its pane or a frame taller. With -v it prints
// the larger ones: go test ./internal/gridview -run TestHomePreview -v
func TestHomePreview(t *testing.T) {
	for _, tc := range homeCases() {
		for _, size := range [][2]int{{100, 30}, {60, 20}, {200, 50}, {32, 24}, {54, 24}, {80, 24}, {70, 12}} {
			w, h := size[0], size[1]
			out := ansi.Strip(tc.m(t, w, h).View())
			rows := strings.Split(out, "\n")
			if len(rows) > h {
				t.Errorf("%s at %dx%d: %d rows", tc.name, w, h, len(rows))
			}
			for i, r := range rows {
				if ansi.StringWidth(r) > w-1 {
					t.Errorf("%s at %dx%d: row %d is %d wide: %q", tc.name, w, h, i, ansi.StringWidth(r), r)
				}
			}
			if w >= 60 && h >= 20 { // the dashboard's narrowest panes are checked, not printed
				t.Logf("\n── %s, %dx%d %s\n%s", tc.name, w, h, strings.Repeat("─", 20), out)
			}
		}
	}
}
