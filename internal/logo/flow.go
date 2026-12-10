package logo

import (
	"math"
	"math/rand/v2"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/actava-ai/lattice/internal/theme"
)

// The backdrop is the mark's lattice spread over a pane: atoms on a
// triangular lattice joined by faint bonds, and a few pulses that run from
// atom to atom along the bonds and light each atom they reach. One pulse is
// the accent. The lattice never moves, so its cells keep their glyphs between
// frames and only the pulses change what is lit.
const (
	latticeDX = 10 // columns between two atoms on a row
	// latticeDY is rows between two rows of atoms: a cell is about twice as
	// tall as wide, so an atom's six bonds come out near equal in length.
	latticeDY  = 4
	atomBase   = 0.4  // an atom at rest: '+'
	bondBase   = 0.1  // a bond at rest: ':'
	pulseSpeed = 0.55 // bonds a pulse crosses per second, before its own jitter
	glowDecay  = 0.9  // how fast an atom fades after a pulse leaves it, per second
	trail      = 0.35 // the share of a bond behind a pulse's head that is lit
	// pulseEvery is how many atoms share one pulse: a few move on any pane.
	pulseEvery = 18
)

// FlowLevels is how many brightness steps each colour role has: enough that
// a fading atom reads as a fade, not a jump.
const FlowLevels = 16

// FlowCell is one cell of a flow frame: the glyph and its colour index into
// FlowColours, -1 for a blank cell.
type FlowCell struct {
	R   rune
	Col int8
}

type atom struct {
	k    int   // cell index
	next []int // neighbouring atoms
}

// bond is the cells between atoms a < b, each with its place along the bond
// from a (0) to b (1).
type bond struct {
	a, b  int
	cells []int
	at    []float64
}

type pulse struct {
	from, to int
	p, speed float64
	accent   bool
}

// Flow is the lattice drawn as a live field over a w×h cell grid.
type Flow struct {
	w, h   int
	seed   uint64
	t      float64
	rng    *rand.Rand
	atoms  []atom
	bonds  []bond
	bondOf map[[2]int]int // (a, b) with a < b → index into bonds
	glow   []float64      // per atom, 0..1
	litAcc []bool         // per atom: the accent pulse lit it last
	pulses []pulse
	base   []float64 // the lattice at rest, per cell
	val    []float64 // scratch: brightness per cell
	role   []int8    // scratch: 0 ink, 1 accent
}

// NewFlow fits the lattice to w×h cells with a deterministic default seed.
func NewFlow(w, h int) *Flow { return NewFlowSeeded(w, h, 1) }

// NewFlowSeeded fits the lattice to w×h cells with seed driving the pulses'
// paths, so each live session traces its own.
func NewFlowSeeded(w, h int, seed uint64) *Flow {
	w, h = max(w, 1), max(h, 1)
	f := &Flow{w: w, h: h, seed: seed, bondOf: map[[2]int]int{},
		base: make([]float64, w*h), val: make([]float64, w*h), role: make([]int8, w*h)}
	f.build()
	f.reset()
	return f
}

// build places the atoms, row by row with every other row offset by half a
// step, and the bonds to each atom's neighbours on its row and the row below.
func (f *Flow) build() {
	index := map[[2]int]int{} // (row of atoms, column) → atom
	var keys [][2]int         // the same, in the atoms' order, so the bonds are built the same way every time
	for i, r := 0, min(1, f.h-1); r < f.h; i, r = i+1, r+latticeDY {
		off := (i % 2) * latticeDX / 2
		for c := min(1+off, f.w-1); c < f.w; c += latticeDX {
			index[[2]int{i, c}] = len(f.atoms)
			keys = append(keys, [2]int{i, c})
			f.atoms = append(f.atoms, atom{k: r*f.w + c})
		}
	}
	for a, key := range keys {
		i, c := key[0], key[1]
		for _, n := range [][2]int{{i, c + latticeDX}, {i + 1, c - latticeDX/2}, {i + 1, c + latticeDX/2}} {
			if b, ok := index[n]; ok {
				f.link(a, b)
			}
		}
	}
	for _, b := range f.bonds {
		for _, k := range b.cells {
			f.base[k] = max(f.base[k], bondBase)
		}
	}
	for _, a := range f.atoms {
		f.base[a.k] = atomBase
	}
	f.glow, f.litAcc = make([]float64, len(f.atoms)), make([]bool, len(f.atoms))
}

// link joins atoms a and b and rasterises the bond between them, leaving out
// the two atoms' own cells.
func (f *Flow) link(a, b int) {
	if a > b {
		a, b = b, a
	}
	f.atoms[a].next = append(f.atoms[a].next, b)
	f.atoms[b].next = append(f.atoms[b].next, a)
	ra, ca := f.atoms[a].k/f.w, f.atoms[a].k%f.w
	rb, cb := f.atoms[b].k/f.w, f.atoms[b].k%f.w
	n := 4*max(abs(cb-ca), abs(rb-ra)) + 1
	bd := bond{a: a, b: b}
	last := -1
	for j := 0; j <= n; j++ {
		s := float64(j) / float64(n)
		r := int(math.Round(float64(ra) + s*float64(rb-ra)))
		c := int(math.Round(float64(ca) + s*float64(cb-ca)))
		k := r*f.w + c
		if k == last || k == f.atoms[a].k || k == f.atoms[b].k {
			continue
		}
		bd.cells, bd.at, last = append(bd.cells, k), append(bd.at, s), k
	}
	f.bondOf[[2]int{a, b}] = len(f.bonds)
	f.bonds = append(f.bonds, bd)
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// reset puts the pulses back where they start and reseeds the rng, so a
// frame depends only on the seed and the time.
func (f *Flow) reset() {
	f.t = 0
	f.rng = rand.New(rand.NewPCG(f.seed, f.seed^0x9e3779b97f4a7c15))
	clear(f.glow)
	clear(f.litAcc)
	f.pulses = f.pulses[:0]
	var starts []int
	for i, a := range f.atoms {
		if len(a.next) > 0 {
			starts = append(starts, i)
		}
	}
	if len(starts) == 0 {
		return
	}
	for n := range max(1, len(f.atoms)/pulseEvery) {
		from := starts[f.rng.IntN(len(starts))]
		to := f.atoms[from].next[f.rng.IntN(len(f.atoms[from].next))]
		f.pulses = append(f.pulses, pulse{from: from, to: to, p: f.rng.Float64(),
			speed: pulseSpeed * (0.7 + 0.6*f.rng.Float64()), accent: n == 0})
	}
}

// advance moves the pulses and fades the atoms from f.t to t.
func (f *Flow) advance(t float64) {
	if t < f.t {
		f.reset()
	}
	dt := min(t-f.t, 20.0) // cap big jumps (start-up, wake from sleep)
	const maxStep = 0.05
	for dt > 0 {
		h := min(dt, maxStep)
		fade := math.Exp(-glowDecay * h)
		for i := range f.glow {
			f.glow[i] *= fade
		}
		for i := range f.pulses {
			f.step(&f.pulses[i], h)
		}
		dt -= h
	}
	f.t = t
}

// step moves a pulse along its bond; on arrival it lights the atom and turns
// onto another of its bonds, not straight back unless there is no other.
func (f *Flow) step(p *pulse, h float64) {
	p.p += p.speed * h
	for p.p >= 1 {
		p.p--
		f.glow[p.to], f.litAcc[p.to] = 1, p.accent
		next := f.atoms[p.to].next
		choice := next[f.rng.IntN(len(next))]
		if choice == p.from && len(next) > 1 {
			choice = next[f.rng.IntN(len(next))]
		}
		p.from, p.to = p.to, choice
	}
}

// Frame draws the lattice at time t (seconds) into out (w*h cells).
func (f *Flow) Frame(t float64, out []FlowCell) {
	f.advance(t)
	copy(f.val, f.base)
	clear(f.role)
	for i, a := range f.atoms {
		f.val[a.k] = atomBase + (1-atomBase)*f.glow[i]
		if f.litAcc[i] && f.glow[i] > 0.05 {
			f.role[a.k] = 1
		}
	}
	for _, p := range f.pulses {
		f.light(p)
	}
	for k, v := range f.val {
		g := flowGlyph(v)
		if g == ' ' {
			out[k] = FlowCell{' ', -1}
			continue
		}
		out[k] = FlowCell{g, f.role[k]*FlowLevels + int8(min(v, 0.999)*FlowLevels)}
	}
}

// light brightens the stretch of a pulse's bond just behind its head.
func (f *Flow) light(p pulse) {
	a, b := p.from, p.to
	rev := a > b
	if rev {
		a, b = b, a
	}
	bd := f.bonds[f.bondOf[[2]int{a, b}]]
	for j, k := range bd.cells {
		s := bd.at[j]
		if rev {
			s = 1 - s
		}
		d := p.p - s
		if d < 0 || d > trail {
			continue
		}
		if v := 1 - 0.7*d/trail; v > f.val[k] {
			f.val[k] = v
			if p.accent {
				f.role[k] = 1
			}
		}
	}
}

// flowGlyph is a cell's glyph from its brightness: three steps, so a fading
// atom changes its glyph only twice; the smooth part is carried by the
// colour. The same characters are ASCII, so no fallback is needed.
func flowGlyph(v float64) rune {
	switch {
	case v >= 0.64:
		return '@'
	case v >= 0.32:
		return '+'
	case v >= 0.06:
		return ':'
	}
	return ' '
}

// FlowColours is the colour table for the active theme, FlowLevels steps
// per role (ink, accent), each from the ground (theme.Base) toward its ink
// and scaled by dim, so tiles drawn over the flow stay the brightest thing.
func FlowColours(dim float64) []string {
	out := make([]string, 0, 2*FlowLevels)
	// The ink stops short of full Text, so the accent stands out in every
	// theme.
	for _, top := range []string{theme.Mix(theme.Base, theme.Text, 0.75), theme.Select} {
		for l := range FlowLevels {
			out = append(out, theme.Mix(theme.Base, top, dim*float64(l+1)/FlowLevels))
		}
	}
	return out
}

// FlowEscapes is the escape that starts each FlowColours colour in the
// terminal's own colour profile, nil when it has no colour (NO_COLOR, a
// test, a dumb terminal): then there is nothing to draw.
func FlowEscapes(dim float64) []string {
	cols := FlowColours(dim)
	out := make([]string, len(cols))
	for i, c := range cols {
		s := lipgloss.NewStyle().Foreground(lipgloss.Color(c)).Render("x")
		pre, _, _ := strings.Cut(s, "x")
		if pre == "" {
			return nil
		}
		out[i] = pre
	}
	return out
}
