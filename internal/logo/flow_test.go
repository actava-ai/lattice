package logo

import (
	"testing"
)

// flowRun draws a w×h flow at 12 fps for secs seconds and calls each with the
// frame's time and its cells.
func flowRun(t *testing.T, f *Flow, secs float64, each func(tt float64, cells []FlowCell)) {
	t.Helper()
	cells := make([]FlowCell, f.w*f.h)
	for n := 0; float64(n) <= secs*12; n++ {
		tt := float64(n) / 12
		f.Frame(tt, cells)
		each(tt, cells)
	}
}

// TestFlowLatticeStays: every atom and bond cell is lit in every frame, so
// the lattice never flickers out; only the pulses change what is bright.
func TestFlowLatticeStays(t *testing.T) {
	f := NewFlow(120, 30)
	flowRun(t, f, 20, func(tt float64, cells []FlowCell) {
		for k, b := range f.base {
			if b > 0 && cells[k].Col < 0 {
				t.Fatalf("t=%.2f: lattice cell %d went blank", tt, k)
			}
			if b == 0 && cells[k].Col >= 0 {
				t.Fatalf("t=%.2f: cell %d off the lattice is lit", tt, k)
			}
		}
	})
}

// TestFlowShape: atoms sit DX columns apart on a row, every other row offset
// by half a step, and an inner atom has six bonds.
func TestFlowShape(t *testing.T) {
	f := NewFlow(100, 30)
	if f.atoms[1].k-f.atoms[0].k != latticeDX {
		t.Errorf("first two atoms %d apart, want %d", f.atoms[1].k-f.atoms[0].k, latticeDX)
	}
	six := 0
	for _, a := range f.atoms {
		if len(a.next) > 6 {
			t.Fatalf("atom at %d has %d bonds", a.k, len(a.next))
		}
		if len(a.next) == 6 {
			six++
		}
	}
	if six == 0 {
		t.Error("no inner atom has six bonds: the rows are not offset")
	}
}

// TestFlowPulses: atoms light up and fade as pulses reach them, the accent
// shows, and the same seed draws the same frames.
func TestFlowPulses(t *testing.T) {
	a, b := NewFlowSeeded(120, 30, 7), NewFlowSeeded(120, 30, 7)
	bright, accent, changed := false, false, false
	var prev []FlowCell
	cb := make([]FlowCell, 120*30)
	flowRun(t, a, 15, func(tt float64, cells []FlowCell) {
		b.Frame(tt, cb)
		for k, c := range cells {
			if c != cb[k] {
				t.Fatalf("t=%.2f: same seed, different cell %d", tt, k)
			}
			bright = bright || c.R == '@'
			accent = accent || c.Col >= FlowLevels
		}
		if prev != nil {
			for k := range cells {
				changed = changed || cells[k] != prev[k]
			}
		}
		prev = append(prev[:0], cells...)
	})
	if !bright || !accent || !changed {
		t.Errorf("bright %v, accent %v, changed %v: want a moving lattice with the accent", bright, accent, changed)
	}
}

// TestFlowSeedsDiffer: two sessions trace different paths.
func TestFlowSeedsDiffer(t *testing.T) {
	a, b := NewFlowSeeded(120, 30, 1), NewFlowSeeded(120, 30, 2)
	ca, cb := make([]FlowCell, 120*30), make([]FlowCell, 120*30)
	a.Frame(5, ca)
	b.Frame(5, cb)
	same := true
	for k := range ca {
		same = same && ca[k] == cb[k]
	}
	if same {
		t.Error("two seeds drew the same frame")
	}
}

// TestFlowRewind: a frame earlier than the last restarts from the seed, so
// drawing at t again gives the same cells.
func TestFlowRewind(t *testing.T) {
	f := NewFlow(80, 20)
	first, again := make([]FlowCell, 80*20), make([]FlowCell, 80*20)
	f.Frame(3, first)
	f.Frame(9, again)
	f.Frame(3, again)
	for k := range first {
		if first[k] != again[k] {
			t.Fatalf("cell %d differs after rewinding to t=3", k)
		}
	}
}

// TestFlowFills: the lattice reaches near every edge of the pane.
func TestFlowFills(t *testing.T) {
	const w, h = 120, 30
	f := NewFlow(w, h)
	cells := make([]FlowCell, w*h)
	f.Frame(1, cells)
	lit := func(r0, r1, c0, c1 int) bool {
		for r := r0; r < r1; r++ {
			for c := c0; c < c1; c++ {
				if cells[r*w+c].Col >= 0 {
					return true
				}
			}
		}
		return false
	}
	if !lit(0, 3, 0, w) || !lit(h-latticeDY, h, 0, w) || !lit(0, h, 0, 3) || !lit(0, h, w-latticeDX, w) {
		t.Error("an edge of the pane has no lattice")
	}
}

// TestFlowTiny: panes of a few cells draw without panicking.
func TestFlowTiny(t *testing.T) {
	for _, sz := range [][2]int{{1, 1}, {3, 2}, {12, 1}, {1, 12}, {15, 5}} {
		f := NewFlow(sz[0], sz[1])
		cells := make([]FlowCell, sz[0]*sz[1])
		for n := range 30 {
			f.Frame(float64(n)/4, cells)
		}
	}
}
