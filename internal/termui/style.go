package termui

import (
	"image/color"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/theme"
)

// Out draws text for one writer. Text stays in the terminal's own colour
// (it may be a light terminal); only status, dim and the one accent are
// coloured, as lattice setup draws.
type Out struct {
	Mode
	light     func() bool
	lightOnce sync.Once
	isLight   bool
}

// New is an Out for w as Detect reads it.
func New(w io.Writer) *Out {
	o := &Out{Mode: Detect(w)}
	if f, ok := w.(*os.File); ok && o.Rich {
		o.light = func() bool { return lightGround(f) }
	}
	return o
}

// With is an Out in a mode a test or a caller sets.
func With(m Mode) *Out { return &Out{Mode: m} }

// lightGround says whether the terminal's ground is light: COLORFGBG when
// the terminal sets it, else the terminal's answer to lipgloss's query.
func lightGround(f *os.File) bool {
	if v := os.Getenv("COLORFGBG"); v != "" {
		parts := strings.Split(v, ";")
		if n, err := strconv.Atoi(parts[len(parts)-1]); err == nil {
			return n == 7 || n == 15
		}
	}
	return !lipgloss.NewRenderer(f).HasDarkBackground()
}

// Light reports a light ground, asked once and only when it matters.
func (o *Out) Light() bool {
	o.lightOnce.Do(func() {
		if o.light != nil {
			o.isLight = o.light()
		}
	})
	return o.isLight
}

// SetLight pins the ground, for tests.
func (o *Out) SetLight(light bool) { o.light = func() bool { return light } }

func (o *Out) paint(hex string, bold bool, text string) string {
	if text == "" || !o.Rich || o.Profile <= colorprofile.NoTTY {
		return text
	}
	var st ansi.Style
	if bold {
		st = st.Bold()
	}
	if o.Profile > colorprofile.Ascii && hex != "" {
		if c, ok := parseHex(hex); ok {
			st = st.ForegroundColor(o.Profile.Convert(c))
		}
	}
	if len(st) == 0 {
		return text
	}
	return st.String() + text + "\x1b[m"
}

// Bold is a heading: bold, in the terminal's colour.
func (o *Out) Bold(t string) string { return o.paint("", true, t) }

// Dim is secondary text: details, headers, hints.
func (o *Out) Dim(t string) string { return o.paint(theme.Idle, false, t) }

// Accent is the one thing on the screen that matters most.
func (o *Out) Accent(t string) string { return o.paint(theme.Select, false, t) }

// OK, Warn and Fail colour text by what it says.
func (o *Out) OK(t string) string   { return o.paint(theme.Working, false, t) }
func (o *Out) Warn(t string) string { return o.paint(theme.Waiting, false, t) }
func (o *Out) Fail(t string) string { return o.paint(theme.Error, false, t) }

// Hue is text in a colour the data names, such as a team's.
func (o *Out) Hue(hex, t string) string { return o.paint(hex, false, t) }

// Arrow is the mark before a fix: → or ->.
func (o *Out) Arrow() string {
	if o.ASCII {
		return "->"
	}
	return "→"
}

// Sep joins the parts of a line of facts.
func (o *Out) Sep() string {
	if o.ASCII {
		return " | "
	}
	return " · "
}

func parseHex(s string) (color.RGBA, bool) {
	s = strings.TrimPrefix(s, "#")
	if len(s) != 6 {
		return color.RGBA{}, false
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return color.RGBA{}, false
	}
	return color.RGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 0xff}, true
}
