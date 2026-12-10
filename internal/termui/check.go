package termui

import (
	"fmt"
	"io"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/theme"
)

// Level is what one check says.
type Level int

// Levels of a check. Info is never a problem: it says what is off and how
// to have it.
const (
	OK Level = iota
	Warn
	Fail
	Info
)

// levelLooks are the check glyphs lattice setup --check prints, Unicode
// then ASCII, and their colours.
var levelLooks = map[Level]struct {
	glyph, ascii string
	color        func() string
}{
	OK:   {"✓", "ok", func() string { return theme.Working }},
	Warn: {"!", "!", func() string { return theme.Waiting }},
	Fail: {"✗", "x", func() string { return theme.Error }},
	Info: {"·", "-", func() string { return theme.Idle }},
}

// LevelGlyph is a check's glyph in its colour.
func (o *Out) LevelGlyph(l Level) string {
	lk := levelLooks[l]
	g := lk.glyph
	if o.ASCII {
		g = lk.ascii
	}
	return o.paint(lk.color(), false, g)
}

// Check is one check row: a name, what was found, and the command that
// fixes it (a command only: prose belongs in the detail).
type Check struct {
	Name, Detail, Fix string
	Level             Level
}

// Section is checks under a short header.
type Section struct {
	Title  string
	Checks []Check
}

// nameMax is the widest the name column grows; a longer name puts its
// detail on the next line.
const nameMax = 16

// WriteChecks writes the sections and the closing summary: each row
// `  ✓ name  detail` with the detail dim and wrapped under itself, a fix
// on its own line `→ command`, then the count and the numbered fixes.
func (o *Out) WriteChecks(w io.Writer, secs []Section) {
	col := 0
	for _, s := range secs {
		for _, c := range s.Checks {
			col = max(col, min(ansi.StringWidth(c.Name), nameMax))
		}
	}
	first := true
	for _, s := range secs {
		if len(s.Checks) == 0 {
			continue
		}
		if !first {
			fmt.Fprintln(w)
		}
		first = false
		fmt.Fprintln(w, o.Bold(s.Title))
		for _, c := range s.Checks {
			o.writeCheck(w, c, col)
		}
	}
	fmt.Fprintln(w)
	o.writeSummary(w, secs)
}

func (o *Out) writeCheck(w io.Writer, c Check, col int) {
	head := "  " + o.LevelGlyph(c.Level) + " "
	indent := strings.Repeat(" ", 4+col+2)
	width := max(o.Width-len(indent), 20)
	nw := ansi.StringWidth(c.Name)
	lines := Wrap(c.Detail, width)
	switch {
	case nw > col:
		fmt.Fprintln(w, head+c.Name)
	case len(lines) == 0:
		fmt.Fprintln(w, head+c.Name)
	default:
		fmt.Fprintln(w, head+c.Name+strings.Repeat(" ", col-nw+2)+o.Dim(lines[0]))
		lines = lines[1:]
	}
	for _, l := range lines {
		fmt.Fprintln(w, indent+o.Dim(l))
	}
	if c.Fix != "" {
		fix := Wrap(c.Fix, width-2)
		for i, l := range fix {
			if i == 0 {
				fmt.Fprintln(w, indent+o.Accent(o.Arrow())+" "+l)
			} else {
				fmt.Fprintln(w, indent+"  "+l)
			}
		}
	}
}

// writeSummary is the closing line: all passed, or the problems and
// warnings counted with their fixes numbered, failures first.
func (o *Out) writeSummary(w io.Writer, secs []Section) {
	var total, fails, warns int
	var fixes []string
	for _, l := range []Level{Fail, Warn} {
		for _, s := range secs {
			for _, c := range s.Checks {
				if c.Level != l {
					continue
				}
				if l == Fail {
					fails++
				} else {
					warns++
				}
				if c.Fix != "" {
					fixes = append(fixes, c.Fix)
				}
			}
		}
	}
	for _, s := range secs {
		total += len(s.Checks)
	}
	switch {
	case fails == 0 && warns == 0:
		fmt.Fprintln(w, o.LevelGlyph(OK)+" "+fmt.Sprintf("All %d checks passed", total))
		return
	case fails == 0:
		fmt.Fprintln(w, o.LevelGlyph(Warn)+" "+count(warns, "warning"))
	case warns == 0:
		fmt.Fprintln(w, o.LevelGlyph(Fail)+" "+count(fails, "problem"))
	default:
		fmt.Fprintln(w, o.LevelGlyph(Fail)+" "+count(fails, "problem")+", "+count(warns, "warning"))
	}
	for i, f := range fixes {
		num := fmt.Sprintf("  %d. ", i+1)
		for j, l := range Wrap(f, max(o.Width-len(num), 20)) {
			if j > 0 {
				num = strings.Repeat(" ", len(num))
			}
			fmt.Fprintln(w, o.Dim(num)+l)
		}
	}
}

// count is "1 problem" or "2 problems".
func count(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// Wrap breaks text into lines of at most width cells, between words; a
// word longer than a line (a long path) is broken across lines, so the
// terminal never wraps it back to the left edge. None for "".
func Wrap(text string, width int) []string {
	width = max(width, 1)
	var out []string
	for para := range strings.SplitSeq(text, "\n") {
		line := ""
		for word := range strings.FieldsSeq(para) {
			for ansi.StringWidth(word) > width {
				if line != "" {
					out, line = append(out, line), ""
				}
				out = append(out, ansi.Cut(word, 0, width))
				word = ansi.Cut(word, width, ansi.StringWidth(word))
			}
			switch {
			case line == "":
				line = word
			case ansi.StringWidth(line)+1+ansi.StringWidth(word) <= width:
				line += " " + word
			default:
				out, line = append(out, line), word
			}
		}
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}
