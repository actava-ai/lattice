// Package termui is how a one-shot command writes to a terminal:
// whether to draw rich or plain, the meaning-based styles, the status
// glyphs, check rows, fitted tables and a progress line. The grid and the
// dashboard draw themselves; this is for commands that print and exit.
package termui

import (
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/charmbracelet/colorprofile"
	"golang.org/x/term"

	"github.com/actava-ai/lattice/internal/logo"
)

// Mode is what a writer can show.
type Mode struct {
	// Rich is a person's terminal: colour, glyph status cells and tables
	// fitted to the width. Plain output keeps the columns scripts parse.
	Rich bool
	// Live may redraw a line in place: a spinner. Only a real terminal.
	Live bool
	// ASCII swaps every glyph for an ASCII one (TERM=dumb, a non-UTF-8
	// locale), the rule lattice setup uses.
	ASCII bool
	// Width is the terminal's width in cells (80 when it can't be read).
	Width int
	// Profile is the colours the terminal shows; NoTTY or Ascii draws none.
	Profile colorprofile.Profile
}

// Detect reads w and the environment: rich on a terminal unless NO_COLOR
// or TERM=dumb, and always when FORCE_COLOR is set.
func Detect(w io.Writer) Mode {
	tty, width := ttyOf(w)
	m := detect(tty, width, os.Getenv)
	if m.Rich {
		m.Profile = profileOf(os.Environ())
	}
	return m
}

// detect is Detect from facts a test can set; Profile is left NoTTY.
func detect(tty bool, width int, getenv func(string) string) Mode {
	dumb := getenv("TERM") == "dumb"
	_, loc := logo.Locale(getenv)
	m := Mode{
		Rich:  tty && getenv("NO_COLOR") == "" && !dumb || forced(getenv("FORCE_COLOR")),
		Live:  tty && !dumb,
		ASCII: dumb || !logo.UTF8(loc),
		Width: width,
	}
	if m.Width <= 0 {
		if n, err := strconv.Atoi(getenv("COLUMNS")); err == nil && n > 0 {
			m.Width = n
		} else {
			m.Width = 80
		}
	}
	return m
}

// forced reads FORCE_COLOR as the convention does: set and not 0 or false.
func forced(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return v != "" && v != "0" && v != "false"
}

// ttyOf says whether w is a terminal, and its width when it is.
func ttyOf(w io.Writer) (bool, int) {
	f, ok := w.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return false, 0
	}
	width, _, err := term.GetSize(int(f.Fd()))
	if err != nil {
		return true, 0
	}
	return true, width
}

// profileOf is the colour profile a rich writer draws with: the
// environment's, at least 16 colours (FORCE_COLOR into a pipe), and true
// colour inside tmux, which maps it down for the outer terminal itself.
func profileOf(env []string) colorprofile.Profile {
	kept := env[:0:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, "NO_COLOR=") {
			kept = append(kept, kv)
		}
	}
	p := colorprofile.Env(kept)
	if p == colorprofile.ANSI256 {
		for _, kv := range kept {
			if strings.HasPrefix(kv, "TMUX=") && len(kv) > len("TMUX=") {
				return colorprofile.TrueColor
			}
		}
	}
	if p < colorprofile.ANSI {
		p = colorprofile.ANSI
	}
	return p
}
