package gridview

// One findings line a unit: a unit is listed once, by its
// open ★ finding if it has one, else its newest open one, else its newest
// withdrawn one (dimmed), with +N for the rest. ⏎ on a unit with more
// opens its findings in place under it, a member line each; ⏎ on one of
// them opens the unit, and esc folds them away again. f and / match single
// findings, so they list them one a line.

import (
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// grouped is whether the findings list shows a line a unit: not while f or
// / narrow it to single findings.
func (m *Model) grouped() bool { return !m.flagged && m.query == "" }

// repRank orders a unit's findings for the one that stands for it: an open
// ★ one, then an open one, then a withdrawn one.
func repRank(it Item) int {
	switch {
	case it.Status == "" && it.State == Found:
		return 0
	case it.Status == "":
		return 1
	}
	return 2
}

// isRep is whether a should stand for its unit rather than b.
func isRep(a, b Item) bool {
	if ra, rb := repRank(a), repRank(b); ra != rb {
		return ra < rb
	}
	return a.At.After(b.At)
}

// perUnit is the Recent list a line a unit, in the order of each unit's
// representative there; the unit opened with ⏎ is followed by the rest of
// its findings.
func (m *Model) perUnit() []Item {
	by := map[string][]int{} // each unit's findings, by index in Recent
	for i, it := range m.snap.Recent {
		by[it.Unit] = append(by[it.Unit], i)
	}
	rep := map[string]int{}
	for u, is := range by {
		best := is[0]
		for _, i := range is[1:] {
			if isRep(m.snap.Recent[i], m.snap.Recent[best]) {
				best = i
			}
		}
		rep[u] = best
	}
	order := make([]int, 0, len(rep))
	for _, i := range rep {
		order = append(order, i)
	}
	slices.Sort(order)
	if m.banded() { // the Results table: flagged first, then newest
		slices.SortStableFunc(order, func(a, b int) int {
			x, y := m.snap.Recent[a], m.snap.Recent[b]
			if d := repRank(x) - repRank(y); d != 0 {
				return d
			}
			return y.At.Compare(x.At)
		})
	}
	out := make([]Item, 0, len(order))
	for _, i := range order {
		it := m.snap.Recent[i]
		it.more = len(by[it.Unit]) - 1
		out = append(out, it)
		if it.more == 0 || m.expanded != it.Unit {
			continue
		}
		for _, j := range by[it.Unit] {
			if j != i {
				mem := m.snap.Recent[j]
				mem.member = true
				out = append(out, mem)
			}
		}
	}
	return out
}

// listLines is how many lines the findings list has, at most atMost,
// counted without building it: the layout asks on every frame.
func (m *Model) listLines(atMost int) int {
	if !m.grouped() || m.expanded != "" {
		return min(len(m.findings()), atMost)
	}
	var seen []string
	for _, it := range m.snap.Recent {
		if !slices.Contains(seen, it.Unit) {
			if seen = append(seen, it.Unit); len(seen) == atMost {
				break
			}
		}
	}
	return len(seen)
}

// expandOrOpen is ⏎ on a findings line: a unit with more findings than its
// line shows opens them under it; else the line's unit opens.
func (m *Model) expandOrOpen(it Item) bool {
	if it.more > 0 && m.expanded != it.Unit {
		m.expanded = it.Unit
		if i := slices.IndexFunc(m.findings(), func(o Item) bool { return o.Unit == it.Unit }); i >= 0 {
			m.listSel = i
		}
		return true
	}
	return false
}

// keepExpanded folds a unit's findings away once a refresh has none left
// of it to list under its line.
func (m *Model) keepExpanded() {
	n := 0
	for _, it := range m.snap.Recent {
		if it.Unit == m.expanded {
			n++
		}
	}
	if n < 2 {
		m.expanded = ""
	}
}

// enterHelp says what ⏎ does on the selected findings line.
func (m *Model) enterHelp() hk {
	if it, ok := m.selected(); ok && it.more > 0 && m.expanded != it.Unit {
		return hk{key: "enter", text: "Enter expand"}
	}
	return hk{key: "enter", text: "Enter open its unit"}
}

// fold closes the unit's findings ⏎ opened, keeping the selection on its
// line; false when none is open.
func (m *Model) fold() bool {
	if m.expanded == "" || !m.grouped() {
		return false
	}
	unit := m.expanded
	m.expanded = ""
	if i := slices.IndexFunc(m.findings(), func(o Item) bool { return o.Unit == unit }); i >= 0 {
		m.listSel = i
	}
	return true
}

// listLabel is an item's unit as its line shows it: a group's first unit
// and +N, a unit's +N other findings, and nothing for a member line, which
// sits under its unit's.
func (it Item) listLabel() string {
	switch {
	case it.member:
		return ""
	case len(it.Units) > 1:
		return it.Unit + " +" + strconv.Itoa(len(it.Units)-1)
	case it.more > 0:
		return it.Unit + " +" + strconv.Itoa(it.more)
	}
	return it.Unit
}

// clipLabel is the label of it in w columns: a long unit name gives way before
// its +N does.
func clipLabel(it Item, w int) string {
	label := it.listLabel()
	if ansi.StringWidth(label) <= w {
		return label
	}
	more := strings.TrimPrefix(label, it.Unit)
	return clip(it.Unit, max(2, w-ansi.StringWidth(more))) + more
}
