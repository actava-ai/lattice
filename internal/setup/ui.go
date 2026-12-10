package setup

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/theme"
)

// Level is what one checklist line says.
type Level int

// Levels of a checklist line.
const (
	OK   Level = iota // there and working
	Fail              // required and missing: the grid cannot run
	Warn              // optional and missing
	Skip              // left for later
)

// Item is one checklist line: a name, what was found, and the fix.
type Item struct {
	Name, Detail, Fix string
	Level             Level
}

// Style draws the wizard's lines: theme colours through one
// lipgloss renderer, and ASCII glyphs where the terminal cannot show more.
type Style struct {
	r     *lipgloss.Renderer
	ascii bool
}

// NewStyle draws to w (colour as termenv detects it there, NO_COLOR
// honoured); ascii swaps every glyph for an ASCII one.
func NewStyle(w io.Writer, ascii bool) Style {
	return Style{r: lipgloss.NewRenderer(w), ascii: ascii}
}

// own is text in the terminal's own colour: setup prints on the terminal's
// ground, light or dark, so a theme's Text could be white on white.
func (s Style) own(bold bool, text string) string {
	if s.r == nil || text == "" || !bold {
		return text
	}
	return s.r.NewStyle().Bold(true).Render(text)
}

func (s Style) fg(hex string, bold bool, text string) string {
	if s.r == nil || text == "" {
		return text
	}
	return s.r.NewStyle().Foreground(lipgloss.Color(hex)).Bold(bold).Render(text)
}

func (s Style) idle(t string) string   { return s.fg(theme.Idle, false, t) }
func (s Style) text(t string) string   { return s.own(false, t) }
func (s Style) bold(t string) string   { return s.own(true, t) }
func (s Style) accent(t string) string { return s.fg(theme.Select, false, t) }
func (s Style) edge(t string) string   { return s.fg(theme.Gone, false, t) }

// glyphs are the rail's, the prompts' and the notes' glyphs, Unicode then
// ASCII.
var glyphs = map[string][2]string{
	"top": {"┌", "+"}, "bar": {"│", "|"}, "end": {"└", "`"}, "tee": {"├", "+"},
	"h": {"─", "-"}, "tr": {"┐", "+"}, "br": {"┘", "+"},
	"active": {"◆", "*"}, "done": {"◇", "o"}, "stop": {"■", "x"},
	"on": {"●", "(*)"}, "off": {"○", "( )"}, "tick": {"◼", "[x]"}, "untick": {"◻", "[ ]"},
	"fail": {"▲", "x"}, "fix": {"→", "->"}, "caret": {"▌", "_"}, "updown": {"↑↓", "up/down"}, "leftright": {"←→", "left/right"},
}

func (s Style) g(name string) string {
	if s.ascii {
		return glyphs[name][1]
	}
	return glyphs[name][0]
}

// sep joins the parts of a hint or a line of facts.
func (s Style) sep() string {
	if s.ascii {
		return " | "
	}
	return " · "
}

// rail is a line on the rail: "│  text".
func (s Style) rail(text string) string {
	if text == "" {
		return s.edge(s.g("bar"))
	}
	return s.edge(s.g("bar")) + "  " + text
}

// live is a line of the prompt being answered: its rail in the accent.
func (s Style) live(text string) string {
	if text == "" {
		return s.accent(s.g("bar"))
	}
	return s.accent(s.g("bar")) + "  " + text
}

// dim is a dim line on the rail.
func (s Style) dim(text string) string { return s.rail(s.idle(text)) }

// asking is the head of the question being answered.
func (s Style) asking(q string) string {
	return s.accent(s.g("active")) + "  " + s.bold(q)
}

// answered is a question collapsed to two lines, clack's way: `◇  q`
// then `│  answer`.
func (s Style) answered(q, a string) []string {
	return []string{s.fg(theme.Working, false, s.g("done")) + "  " + s.idle(q), s.rail(s.text(a))}
}

// closing is the last line of a run: `└  text`.
func (s Style) closing(text string) string {
	line := s.edge(s.g("end"))
	if text != "" {
		line += "  " + text
	}
	return line
}

// cancelled is a question left with Ctrl-C, collapsed as clack does:
// `■  q` over the answer it was on, both dim.
func (s Style) cancelled(q, a string) []string {
	out := []string{s.fg(theme.Error, false, s.g("stop")) + "  " + s.idle(q)}
	if a != "" {
		out = append(out, s.rail(s.idle(a)))
	}
	return out
}

// failed is a failure head: `▲  text`.
func (s Style) failed(text string) string {
	return s.fg(theme.Error, false, s.g("fail")) + "  " + s.text(text)
}

func (s Style) glyph(l Level) string {
	g := map[Level][2]string{OK: {"✓", "ok"}, Fail: {"✗", "x"}, Warn: {"!", "!"}, Skip: {"·", "-"}}[l]
	hex := map[Level]string{OK: theme.Working, Fail: theme.Error, Warn: theme.Waiting, Skip: theme.Idle}[l]
	if s.ascii {
		return s.fg(hex, false, g[1])
	}
	return s.fg(hex, false, g[0])
}

func (s Style) spinner(i int) string {
	frames := []string{"◒", "◐", "◓", "◑"}
	if s.ascii {
		frames = []string{"|", "/", "-", `\`}
	}
	return s.fg(theme.Working, false, frames[i%len(frames)])
}

// item is one checklist line on the rail, with its fix under it, as a
// note shows it.
func (s Style) item(it Item) []string {
	var out []string
	for _, l := range s.noteItem(it) {
		out = append(out, s.rail(l))
	}
	return out
}

// hint is a key line such as "Enter checks again · s skips".
func (s Style) hint(parts ...string) string {
	return s.dim(strings.Join(parts, s.sep()))
}

// PrintItems writes a checklist, for lattice setup --check: a line
// wider than width wraps under the item's name, a fix under its command.
func PrintItems(w io.Writer, s Style, items []Item, width int) {
	for _, it := range items {
		line := "  " + s.glyph(it.Level) + " " + s.text(it.Name)
		if it.Detail != "" {
			line += ": " + it.Detail
		}
		out := wrapHang(line, width-1, 2+lipgloss.Width(s.glyph(it.Level))+1)
		if it.Fix != "" {
			fix := "      " + s.fixLine(it.Fix)
			out = append(out, wrapHang(fix, width-1, hangOf(ansi.Strip(fix)))...)
		}
		fmt.Fprintln(w, strings.Join(out, "\n"))
	}
}

// Required reports whether any item is a required miss.
func Required(items []Item) bool {
	for _, it := range items {
		if it.Level == Fail {
			return true
		}
	}
	return false
}

// ErrStop is returned by a key or secret read when the user stops:
// Ctrl-C, Ctrl-D or the end of input.
var ErrStop = errors.New("stopped")

// ErrSkipped is returned by a live check the user skipped with Ctrl-C.
var ErrSkipped = errors.New("skipped")

// top opens the rail: `┌  title`, or `┌` alone.
func (s Style) top(title string) string {
	if title == "" {
		return s.edge(s.g("top"))
	}
	return s.edge(s.g("top")) + "  " + s.bold(title)
}
