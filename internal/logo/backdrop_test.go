package logo

import (
	"slices"
	"testing"

	"github.com/charmbracelet/colorprofile"
)

// Only an empty row takes the backdrop, across its whole width; a row with
// any visible cell keeps none, so the pattern never shows between words.
func TestParseBackdropLine(t *testing.T) {
	full := []BackdropSpan{{C0: 0, C1: 16, Glass: true}}
	for _, c := range []struct {
		name, line string
		want       []BackdropSpan
	}{
		{"empty", "", full},
		{"spaces", "                ", full},
		{"spaces after a reset", "\x1b[0m      ", full},
		{"text with a wide gap", "  fake: !work add search endpoint", nil},
		{"tile row", "│ a b     │  ", nil},
		{"one dot", "       ·", nil},
		{"background badge", "\x1b[44m   \x1b[0m   ", nil},
		{"reverse spaces", "\x1b[7m  \x1b[27m", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := ParseBackdropLine(c.line, 16, true)
			if !slices.Equal(l.Spans, c.want) {
				t.Errorf("spans %+v, want %+v", l.Spans, c.want)
			}
			if c.want != nil && len(l.Segs) != len(l.Spans)+1 {
				t.Errorf("segs %q for %d spans", l.Segs, len(l.Spans))
			}
		})
	}
}

func TestGlassEscapesFor(t *testing.T) {
	if got := GlassEscapesFor(colorprofile.Ascii); got != nil {
		t.Errorf("Ascii profile returned escapes %v, want nil", got)
	}
	esc := GlassEscapesFor(colorprofile.TrueColor)
	if len(esc) != BackdropCols {
		t.Fatalf("len(esc) = %d, want %d", len(esc), BackdropCols)
	}
	for i := CrispCols; i < BackdropCols; i++ {
		if esc[i] == "" {
			t.Errorf("glass escape %d is empty", i)
		}
	}
}
