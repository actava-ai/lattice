package gridview

import (
	"context"

	tea "github.com/charmbracelet/bubbletea"
)

// Drill is a Source whose cells open into views of their own: the home of
// lattice grid, with one cell per campaign. ⏎ on a
// cell opens its view and esc comes back.
type Drill interface {
	// Open is the view of cell; done releases what it holds.
	Open(ctx context.Context, cell string) (src Source, done func(), err error)
	// Follow is the cell to open on its own now, such as a campaign that
	// has just started; "" leaves the screen as it is. The view asks after
	// every refresh, also while another cell is open.
	Follow() string
}

type drillMsg struct {
	cell string
	src  Source
	done func()
	err  error
}

// root is the view the user started in.
func (m *Model) root() *Model {
	r := m
	for r.parent != nil {
		r = r.parent
	}
	return r
}

// drill opens cell of the root view in the background.
func (m *Model) drill(cell string) tea.Cmd {
	d, ok := m.root().src.(Drill)
	if !ok {
		return nil
	}
	m.note = "opening " + cell + "…"
	ctx := m.ctx
	return func() tea.Msg {
		src, done, err := d.Open(ctx, cell)
		return drillMsg{cell, src, done, err}
	}
}

// opened shows a drilled view in place of the one open now.
func (m *Model) opened(msg drillMsg) (tea.Model, tea.Cmd) {
	m.note = ""
	if msg.err != nil {
		m.note = "open " + msg.cell + ": " + msg.err.Error()
		return m, nil
	}
	r := m.root()
	m.close()
	child := New(r.ctx, msg.src)
	child.parent, child.cell, child.done = r, msg.cell, msg.done
	child.w, child.h = r.w, r.h
	return child, child.Init()
}

// close releases a drilled view and every one above it up to the root.
func (m *Model) close() {
	for v := m; v.parent != nil; v = v.parent {
		if v.done != nil {
			v.done()
			v.done = nil
		}
	}
}

// up leaves a drilled view for the root.
func (m *Model) up() (tea.Model, tea.Cmd) {
	r := m.root()
	m.close()
	r.note = ""
	// The terminal's size went to the drilled view while it was open: a
	// root drawn at its old size spills past the pane, its top cut off.
	r.w, r.h = m.w, m.h
	// Its clock stopped while the drilled view was on screen.
	return r, tea.Batch(r.fetch(), r.tick())
}

// follow opens the root's Follow cell when it changed and is not the one
// open already.
func (m *Model) follow() tea.Cmd {
	r := m.root()
	d, ok := r.src.(Drill)
	if !ok {
		return nil
	}
	cell := d.Follow()
	if cell == "" || cell == r.followed {
		return nil
	}
	r.followed = cell
	if m.cell == cell {
		return nil
	}
	return m.drill(cell)
}

// Close releases the views a finished program left open.
func Close(final tea.Model) {
	if m, ok := final.(*Model); ok {
		m.close()
	}
}
