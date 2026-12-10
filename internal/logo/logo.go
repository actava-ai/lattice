// Package logo is the lattice mark drawn in a terminal: a 1-row line for
// chrome and headers, and a splash for an empty screen, the cube beside the
// word, with a medium splash for a terminal too narrow for the full one. The art is generated from the mark (scripts/build_ascii_logo.py,
// art.go). The cube keeps the brand gradient in every theme; the word is
// coloured through theme roles at render time.
package logo

import (
	"os"
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/actava-ai/lattice/internal/theme"
)

// Size is one of the drawings.
type Size int

const (
	// Line is "⬢ lattice": one row, for the status line and headers.
	Line Size = iota
	// Splash is the cube and the word in quadrant blocks.
	Splash
	// Medium is the splash drawn 7 rows tall, for a terminal narrower than
	// the splash.
	Medium
)

// art is a drawing and, cell for cell, the role that colours its glyph:
// a accent, w word, 1-5 a band of the brand gradient (brandBands), space
// for none.
type art struct{ rows, roles []string }

func (s Size) art() art {
	switch s {
	case Splash:
		return splashArt
	case Medium:
		return mediumArt
	}
	return lineArt
}

// Width is the drawing's width in cells.
func (s Size) Width() int { return lipgloss.Width(s.art().rows[0]) }

// Height is the drawing's height in rows.
func (s Size) Height() int { return len(s.art().rows) }

// Fit is the largest drawing that fits w×h cells; ok is false when not even
// the line fits.
func Fit(w, h int) (s Size, ok bool) {
	for _, s := range []Size{Splash, Medium, Line} {
		if s.Width() <= w && s.Height() <= h {
			return s, true
		}
	}
	return Line, false
}

// HeadRows is how many rows Head adds: the line and a blank line.
var HeadRows = Line.Height() + 1

// Head puts the line and a blank line above lines when all of it fits w×h;
// otherwise lines come back as they are, so the mark never costs a row of
// content (the help list).
func Head(lines []string, w, h int) []string {
	if len(lines)+HeadRows > h || Line.Width() > w {
		return lines
	}
	return append([]string{Render(Line, ASCII(os.Getenv)), ""}, lines...)
}

// ascii maps every glyph the art uses to the closest ASCII.
var ascii = strings.NewReplacer(
	"⬢", "#",
	"█", "#", "▀", "\"", "▄", ",", "▌", "#", "▐", "#",
	"▛", "#", "▜", "#", "▙", "#", "▟", "#",
	"▘", "'", "▝", "'", "▖", ".", "▗", ".", "▚", ":", "▞", ":",
)

// Plain is the drawing as text, every row the same width; asc swaps each
// glyph for ASCII.
func Plain(s Size, asc bool) []string {
	rows := slices.Clone(s.art().rows)
	if asc {
		for i, r := range rows {
			rows[i] = ascii.Replace(r)
		}
	}
	return rows
}

// Render is the drawing coloured: the cube in the brand gradient, the word
// bold in the terminal's own text colour.
func Render(s Size, asc bool) string {
	a := s.art()
	rows := Plain(s, asc)
	for i, r := range rows {
		rows[i] = paint([]rune(r), []rune(a.roles[i]))
	}
	return strings.Join(rows, "\n")
}

// paint styles each run of cells that share a role.
func paint(cells, roles []rune) string {
	var b strings.Builder
	for start := 0; start < len(cells); {
		end := start + 1
		for end < len(cells) && roles[end] == roles[start] {
			end++
		}
		b.WriteString(style(roles[start]).Render(string(cells[start:end])))
		start = end
	}
	return b.String()
}

// style is a role's look. The word is bold in the terminal's own text colour:
// the mark is drawn on the terminal's ground (setup runs before lattice owns
// the screen), which may be light or dark, so a theme's Text could vanish.
// The cube's bands are the brand's own and read on either ground.
func style(role rune) lipgloss.Style {
	st := lipgloss.NewStyle()
	switch {
	case role == 'w':
		return st.Bold(true)
	case role == 'a':
		return st.Foreground(lipgloss.Color(theme.Select))
	case role >= '1' && int(role-'1') < len(brandBands):
		return st.Foreground(lipgloss.Color(brandBands[role-'1']))
	}
	return st
}

// ASCII reports whether the box glyphs can't be trusted to draw: TERM=dumb,
// or a locale that isn't UTF-8 outside tmux (lattice starts tmux with -u, so
// inside it Unicode always draws).
func ASCII(getenv func(string) string) bool {
	if getenv("TERM") == "dumb" {
		return true
	}
	_, val := Locale(getenv)
	return getenv("TMUX") == "" && !UTF8(val)
}

// Locale is the variable that sets the character set and its value: LC_ALL,
// then LC_CTYPE, then LANG, as the C library reads them.
func Locale(getenv func(string) string) (name, val string) {
	for _, v := range []string{"LC_ALL", "LC_CTYPE"} {
		if s := getenv(v); s != "" {
			return v, s
		}
	}
	return "LANG", getenv("LANG")
}

// UTF8 reports whether a locale value names UTF-8.
func UTF8(locale string) bool {
	l := strings.ToLower(locale)
	return strings.Contains(l, "utf-8") || strings.Contains(l, "utf8")
}
