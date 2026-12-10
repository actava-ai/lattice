package setup

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/logo"
)

// TestHeaderMark: setup opens on the largest mark the width fits, the
// splash, then the medium splash, then the 1-row mark, which an ASCII
// terminal always gets; no row is wider than the terminal.
func TestHeaderMark(t *testing.T) {
	for _, tc := range []struct {
		name  string
		width int
		ascii bool
		want  logo.Size
	}{
		{"wide", 120, false, logo.Splash},
		{"just wide enough", logo.Splash.Width() + 1, false, logo.Splash},
		{"just too narrow for the splash", logo.Splash.Width(), false, logo.Medium},
		{"just wide enough for the medium", logo.Medium.Width() + 1, false, logo.Medium},
		{"too narrow for the medium", logo.Medium.Width(), false, logo.Line},
		{"ascii", 120, true, logo.Line},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			r := &runner{env: Env{Out: &out, Width: func() int { return tc.width }}, st: NewStyle(&out, tc.ascii)}
			rows := r.header()
			text := ansi.Strip(strings.Join(rows, "\n"))
			if got := markOf(rows); got != tc.want {
				t.Fatalf("mark = %v, want %v:\n%s", got, tc.want, text)
			}
			if !strings.Contains(text, "setup") || !strings.Contains(text, "About a minute") {
				t.Errorf("header lost its lines:\n%s", text)
			}
			for i, row := range rows {
				if w := ansi.StringWidth(row); w >= tc.width {
					t.Errorf("row %d is %d wide on a %d-column terminal", i, w, tc.width)
				}
			}
		})
	}
}

// markOf is the mark a header opens on, told by its rows: a splash's rows
// then a blank line, or the 1-row mark with no blank line (the dim lines
// under it may wrap).
func markOf(rows []string) logo.Size {
	blank := slices.Index(rows, "")
	for _, s := range []logo.Size{logo.Splash, logo.Medium} {
		if blank == s.Height() {
			return s
		}
	}
	return logo.Line
}
