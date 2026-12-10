package gridview

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// quitModel is a view on screen, with OnQuit counting its calls when
// inGrid.
func quitModel(t *testing.T, inGrid bool) (*Model, *int) {
	t.Helper()
	src := &fakeSource{snap: endedSnapshot()}
	m := New(t.Context(), src)
	calls := 0
	if inGrid {
		m.onQuit = func(context.Context) error { calls++; return nil }
	}
	update(t, m, tea.WindowSizeMsg{Width: 120, Height: 40}, snapMsg{s: src.snap})
	return m, &calls
}

// The views q and ctrl+c are pressed in: each opens one over m and
// returns the view on screen.
var quitViews = []struct {
	name string
	open func(m *Model) *Model
}{
	{"grid", func(m *Model) *Model { return m }},
	{"findings", func(m *Model) *Model { m.inList = true; return m }},
	{"unit", func(m *Model) *Model {
		m.detail, m.detailFor = &Detail{Lines: []string{"detail"}}, "u-1"
		return m
	}},
	// A drilled view leaves the way its root does.
	{"drilled", func(m *Model) *Model {
		child := New(m.ctx, m.src)
		// Wide enough for its longer help (esc all campaigns) to keep q.
		child.parent, child.w, child.h, child.snap = m, 160, m.h, m.snap
		return child
	}},
}

// In a grid (OnQuit set) q and ctrl+c ask through OnQuit and the view
// keeps running; on its own q quits.
func TestQuitAsksInAGridAndQuitsOnItsOwn(t *testing.T) {
	for _, v := range quitViews {
		for _, key := range []string{"q", "ctrl+c"} {
			for _, inGrid := range []bool{true, false} {
				m, calls := quitModel(t, inGrid)
				_, cmd := v.open(m).key(key)
				if cmd == nil {
					t.Fatalf("%s %s grid=%v: no command", v.name, key, inGrid)
				}
				_, quits := cmd().(tea.QuitMsg)
				if quits == inGrid || (*calls == 1) != inGrid {
					t.Errorf("%s %s grid=%v: quit %v, OnQuit called %d times", v.name, key, inGrid, quits, *calls)
				}
			}
		}
	}
}

// The report reader: q goes back, as esc does; ctrl+c leaves as the grid
// does.
func TestReaderQGoesBackAndCtrlCLeaves(t *testing.T) {
	for _, inGrid := range []bool{true, false} {
		m, calls := quitModel(t, inGrid)
		m.reader = &reader{title: "Report", text: "the report"}
		if _, cmd := m.key("q"); cmd != nil || m.reader != nil || *calls != 0 {
			t.Errorf("grid=%v: q in the reader: cmd %v, reader open %v, OnQuit %d", inGrid, cmd != nil, m.reader != nil, *calls)
		}
		m.reader = &reader{title: "Report", text: "the report"}
		_, cmd := m.key("ctrl+c")
		_, quits := cmd().(tea.QuitMsg)
		if quits == inGrid || (*calls == 1) != inGrid {
			t.Errorf("grid=%v: ctrl+c in the reader: quit %v, OnQuit called %d times", inGrid, quits, *calls)
		}
	}
}

// The help says what q does: leave the grid (a click asks, as q does) or
// quit the view.
func TestQuitHelp(t *testing.T) {
	for _, v := range quitViews {
		for _, inGrid := range []bool{true, false} {
			m, calls := quitModel(t, inGrid)
			m = v.open(m)
			out := ansi.Strip(m.View())
			want, not := "q quit", "q leave grid"
			if inGrid {
				want, not = not, want
			}
			if !strings.Contains(out, want) || strings.Contains(out, not) {
				t.Errorf("%s grid=%v: help lacks %q or has %q:\n%s", v.name, inGrid, want, not, out)
			}
			if inGrid {
				clickZone(t, m, zoneOf(t, m, zKey, 0, "q"))
				if *calls != 1 {
					t.Errorf("%s: a click on %q called OnQuit %d times", v.name, want, *calls)
				}
			}
		}
	}
}

// What OnQuit could not do is shown in the help line.
func TestQuitErrorIsTheNote(t *testing.T) {
	m, _ := quitModel(t, false)
	m.onQuit = func(context.Context) error { return errors.New("no tmux") }
	_, cmd := m.key("q")
	update(t, m, cmd())
	if !strings.Contains(ansi.Strip(m.View()), "leave: no tmux") {
		t.Errorf("note %q", m.note)
	}
}
