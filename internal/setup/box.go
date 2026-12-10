package setup

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// maxBox is the widest a note or a section rule is drawn, in cells.
const maxBox = 76

// box is a note, clack's note() with square corners: the
// title in the top edge after a ◇ in tone, the lines inside a blank line
// each way, the rail going on from its bottom-left corner. As wide as its
// widest line, never wider than width-1 or maxBox; a longer line wraps
// inside it under its own text, and a title too long ends in ….
//
//	◇  title ─────┐
//	│             │
//	│  line       │
//	│             │
//	├─────────────┘
func (s Style) box(title, tone string, lines []string, width int) []string {
	limit := min(maxBox, width-1)
	w := lipgloss.Width(title) + 7 // "◇  " title " " "─" "┐"
	for _, l := range lines {
		w = max(w, lipgloss.Width(l)+6) // "│  " line "  │"
	}
	w = max(min(w, limit), 12)
	inner := w - 6
	h := s.g("h")
	title = ansi.Truncate(title, w-7, "…")
	head := s.fg(tone, false, s.g("done")) + "  " + s.bold(title) + " "
	out := []string{head + s.edge(strings.Repeat(h, max(1, w-lipgloss.Width(head)-1))+s.g("tr"))}
	row := func(l string) string {
		return s.edge(s.g("bar")) + "  " + l + strings.Repeat(" ", max(0, inner-lipgloss.Width(l))) + "  " + s.edge(s.g("bar"))
	}
	out = append(out, row(""))
	for _, l := range lines {
		for _, p := range wrapHang(l, inner, hangOf(ansi.Strip(l))) {
			out = append(out, row(p))
		}
	}
	out = append(out, row(""))
	return append(out, s.edge(s.g("tee")+strings.Repeat(h, w-2)+s.g("br")))
}

// section is a rail divider naming a group of questions and where it is
// in the run, Hermes' ◆ headers drawn into the rail:
//
//	├─ Checks ──────────────── 1/5
func (s Style) section(title string, i, n, width int) string {
	w := min(60, width-1)
	h := s.g("h")
	count := fmt.Sprintf("%d/%d", i, n)
	head := s.g("tee") + h + " "
	fill := max(1, w-lipgloss.Width(head)-lipgloss.Width(title)-2-lipgloss.Width(count))
	return s.edge(head) + s.bold(title) + " " + s.edge(strings.Repeat(h, fill)) + " " + s.idle(count)
}

// skippedSection is a counted section the run passed by, collapsed to
// one dim line in its place: `◇  Accounts 5/6 · skipped: why`.
func (s Style) skippedSection(title, count, why string) string {
	return s.idle(s.g("done")) + "  " + s.idle(title+" "+count+s.sep()+"skipped: "+why)
}

// noteItem is a checklist item as a line in a note: the glyph in its
// status colour, the name in Text, what was found dim, and its fix under
// it. A detail that starts with the name ("tmux 3.6a (lattice needs 3.3 or
// newer)") is the name, its parenthesis the dim part.
func (s Style) noteItem(it Item) []string {
	name, detail := it.Name, it.Detail
	if rest, ok := strings.CutPrefix(detail, it.Name+" "); ok {
		v, paren, _ := strings.Cut(rest, " (")
		name, detail = it.Name+" "+v, strings.TrimSuffix(paren, ")")
	}
	line := s.glyph(it.Level) + " " + s.text(name)
	if detail != "" {
		line += "  " + s.idle(detail)
	}
	out := []string{line}
	if it.Fix != "" {
		out = append(out, "  "+s.fixLine(it.Fix))
	}
	return out
}

// fixLine is a fix as the checks print it, the command after an arrow:
// `→ pip install modal && modal setup`.
func (s Style) fixLine(cmd string) string {
	return s.idle(s.g("fix")) + " " + s.text(cmd)
}
