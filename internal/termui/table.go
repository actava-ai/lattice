package termui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Column is one column of a Table.
type Column struct {
	Head string
	// Right aligns a number to the right.
	Right bool
	// Status draws the cell as a status: glyph and word in its colour.
	Status bool
	// Flex is the free-text column that shrinks, cut with …, to fit.
	Flex bool
	// Drop is the order a column leaves a narrow terminal in (1 first)
	// before the flex column shrinks under flexMin; 0 never leaves.
	Drop int
}

// Table is rows under a header, for a rich writer: a dim upper-case
// header, two-space gaps, and rows that fit the width.
type Table struct {
	Cols []Column
	Rows [][]string
}

// flexMin is how narrow the flex column gets before a column is dropped.
const flexMin = 20

// gap is the space between two columns.
const gap = 2

// Render draws t to fit o.Width, every line without trailing spaces.
func (o *Out) Render(t Table) string {
	keep := o.fit(t)
	widths := t.widthsIn(keep, o.Width)
	var b strings.Builder
	head := make([]string, len(t.Cols))
	for i, c := range t.Cols {
		head[i] = strings.ToUpper(c.Head)
	}
	b.WriteString(o.line(t, keep, widths, head, true))
	for _, r := range t.Rows {
		b.WriteString(o.line(t, keep, widths, r, false))
	}
	return b.String()
}

// fit picks the columns to show and the flex column's width: it drops
// columns in their Drop order while the flex column would be under
// flexMin, then lets the flex column take what is left.
func (o *Out) fit(t Table) []bool {
	keep := make([]bool, len(t.Cols))
	for i := range keep {
		keep[i] = true
	}
	for drop := 1; ; drop++ {
		if t.fixedWidth(keep)+flexMin <= o.Width || !t.hasDrop(drop) {
			return keep
		}
		for i, c := range t.Cols {
			if c.Drop == drop {
				keep[i] = false
			}
		}
	}
}

func (t Table) hasDrop(n int) bool {
	for _, c := range t.Cols {
		if c.Drop >= n {
			return true
		}
	}
	return false
}

// natural is each column's widest cell, header included.
func (t Table) natural() []int {
	w := make([]int, len(t.Cols))
	for i, c := range t.Cols {
		w[i] = ansi.StringWidth(c.Head)
	}
	for _, r := range t.Rows {
		for i := range t.Cols {
			if i < len(r) {
				cw := ansi.StringWidth(r[i])
				if t.Cols[i].Status {
					cw = StatusWidth(r[i])
				}
				w[i] = max(w[i], cw)
			}
		}
	}
	return w
}

// fixedWidth is the width of the kept columns but the flex one, with gaps.
func (t Table) fixedWidth(keep []bool) int {
	nat := t.natural()
	n, cols := 0, 0
	for i, c := range t.Cols {
		if !keep[i] {
			continue
		}
		cols++
		if !c.Flex {
			n += nat[i]
		}
	}
	return n + gap*max(cols-1, 0)
}

// widthsIn is every column's width in a line of width cells: the flex
// column gets what the kept others leave, never more than it needs.
func (t Table) widthsIn(keep []bool, width int) []int {
	w := t.natural()
	fixed := t.fixedWidth(keep)
	for i, c := range t.Cols {
		if c.Flex && keep[i] {
			w[i] = max(min(w[i], width-fixed), 1)
		}
	}
	return w
}

// line is one row: cells padded to their column, the flex one cut with
// …, the status one drawn as a status, the header dim.
func (o *Out) line(t Table, keep []bool, widths []int, cells []string, header bool) string {
	var parts []string
	last := -1
	for i := range t.Cols {
		if keep[i] {
			last = i
		}
	}
	for i, c := range t.Cols {
		if !keep[i] {
			continue
		}
		cell := ""
		if i < len(cells) {
			cell = cells[i]
		}
		cw := ansi.StringWidth(cell)
		switch {
		case header:
			cell = o.Dim(cell)
		case c.Status:
			cw = StatusWidth(cell)
			cell = o.Status(cell)
		case cw > widths[i]:
			cell = ansi.Truncate(cell, widths[i], "…")
			cw = ansi.StringWidth(cell)
		}
		pad := strings.Repeat(" ", max(widths[i]-cw, 0))
		switch {
		case c.Right:
			cell = pad + cell
		case i != last:
			cell += pad
		}
		parts = append(parts, cell)
	}
	return strings.TrimRight(strings.Join(parts, strings.Repeat(" ", gap)), " ") + "\n"
}
