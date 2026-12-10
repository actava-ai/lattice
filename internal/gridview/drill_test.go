package gridview

import (
	"context"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// homeSrc is a Drill over two cells, each opening a view of its own.
type homeSrc struct {
	fakeSource
	follow string
	closed map[string]int
}

func (h *homeSrc) Open(_ context.Context, cell string) (Source, func(), error) {
	return &fakeSource{snap: Snapshot{Title: "campaign " + cell, Cells: []Cell{{ID: cell + "-u1", State: Working}}}},
		func() { h.closed[cell]++ }, nil
}
func (h *homeSrc) Follow() string { f := h.follow; h.follow = ""; return f }

// run delivers cmd's message (one level of batch) to m and returns the
// model on screen afterwards.
func run(m tea.Model, cmd tea.Cmd) tea.Model {
	if cmd == nil {
		return m
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			if c == nil {
				continue
			}
			if inner := c(); inner != nil {
				if _, tick := inner.(tickMsg); !tick {
					m, _ = m.Update(inner)
				}
			}
		}
		return m
	}
	if _, tick := msg.(tickMsg); tick {
		return m
	}
	m, _ = m.Update(msg)
	return m
}

// ⏎ opens a cell's view, esc comes back and releases it, a cell Follow
// names opens by itself, and a refresh the old view asked for never lands
// on the new one.
func TestDrillOpensFollowsAndComesBack(t *testing.T) {
	h := &homeSrc{fakeSource: fakeSource{snap: Snapshot{Title: "home", Cells: []Cell{{ID: "a", State: Done}, {ID: "b", State: Working}}}}, closed: map[string]int{}}
	root := New(t.Context(), h)
	var m tea.Model = root
	m, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = run(m, root.fetch())

	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = run(m, cmd)
	a, ok := m.(*Model)
	if !ok || a.cell != "a" || a.parent != root {
		t.Fatalf("after enter: %+v, want the view of a", m)
	}
	m = run(m, a.fetch())
	if a.snap.Title != "campaign a" {
		t.Fatalf("drilled title %q", a.snap.Title)
	}
	m, _ = m.Update(snapMsg{s: Snapshot{Title: "home"}, from: root}) // late, for the root
	if a.snap.Title != "campaign a" {
		t.Errorf("a refresh for the root replaced the drilled view: %q", a.snap.Title)
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m != root || h.closed["a"] != 1 {
		t.Fatalf("esc: on %p (root %p), a closed %d times", m, root, h.closed["a"])
	}

	h.follow = "b"
	m = run(m, root.follow())
	b, ok := m.(*Model)
	if !ok || b.cell != "b" {
		t.Fatalf("follow b: on %+v", m)
	}
	h.follow = "b" // the same campaign again: nothing moves
	if cmd := b.follow(); cmd != nil {
		t.Error("following the cell already open opened it again")
	}
	Close(b)
	if h.closed["b"] != 1 {
		t.Errorf("Close: b closed %d times", h.closed["b"])
	}
}
