package setup

import (
	"bytes"
	"context"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/logo"
)

// TestResized: a resize clears the screen and prints the run again, the
// header re-fitted to the new width and the live frame under it; without
// a live terminal nothing is drawn.
func TestResized(t *testing.T) {
	for _, tc := range []struct {
		name  string
		live  bool
		to    int
		want  logo.Size
		empty bool
	}{
		{"wide to medium", true, logo.Medium.Width() + 8, logo.Medium, false},
		{"wide to line", true, logo.Medium.Width() - 8, logo.Line, false},
		{"narrow to wide", true, 120, logo.Splash, false},
		{"not live", false, logo.Medium.Width() + 8, logo.Splash, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			w := 120
			if tc.to == 120 {
				w = 40
			}
			r := &runner{env: Env{Out: &out, Live: tc.live, Width: func() int { return w }}, st: NewStyle(&out, false)}
			r.say("")
			r.sayHeader()
			r.say("after the header")
			out.Reset()
			w = tc.to
			r.resized([]string{"the frame"})
			got := out.String()
			if tc.empty {
				if got != "" {
					t.Fatalf("drew %q without a live terminal", got)
				}
				return
			}
			if !strings.HasPrefix(got, "\x1b[H\x1b[2J") {
				t.Errorf("screen not cleared first: %q", got[:min(len(got), 20)])
			}
			if h := r.tape.lines[r.tape.head : r.tape.head+r.tape.headN]; markOf(h) != tc.want {
				t.Errorf("header mark = %v, want %v", markOf(h), tc.want)
			}
			text := ansi.Strip(got)
			if i, j := strings.Index(text, "after the header"), strings.Index(text, "the frame"); i < 0 || j < i {
				t.Errorf("want the run, then the frame:\n%s", text)
			}
			for row := range strings.SplitSeq(text, "\r\n") {
				if n := ansi.StringWidth(row); n >= tc.to {
					t.Errorf("row %q is %d wide on a %d-column terminal", row, n, tc.to)
				}
			}
			if r.drawn != 1 {
				t.Errorf("drawn = %d, want the frame's 1 line", r.drawn)
			}
		})
	}
}

// TestResizeIsNoAnswer: a resize while a question is asked redraws it and
// is never taken as a key; the next Enter answers.
func TestResizeIsNoAnswer(t *testing.T) {
	var out bytes.Buffer
	keys := []rune{KeyResize, KeyDown, KeyResize, Enter}
	r := &runner{env: Env{Out: &out, Live: true, Width: func() int { return 80 },
		Key: func(context.Context) (rune, error) {
			k := keys[0]
			keys = keys[1:]
			return k, nil
		}}, st: NewStyle(&out, true)}
	v, err := r.choose(t.Context(), "Pick", []option{{value: "a", label: "A"}, {value: "b", label: "B"}}, "a", frame{})
	if err != nil || v != "b" {
		t.Fatalf("choose = %q, %v; want b", v, err)
	}
	if n := strings.Count(out.String(), "\x1b[2J"); n != 2 {
		t.Errorf("screen cleared %d times, want once per resize (2)", n)
	}
}

// TestTermResizeKeepsRead: a resize ends a Key early as KeyResize, and the
// read it started stays in flight, so the key typed next is not lost to a
// second reader.
func TestTermResizeKeepsRead(t *testing.T) {
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pr.Close(); pw.Close() })
	term := NewTerm(pr, os.Stderr)
	term.held = true // a pipe cannot be made raw; a held prompt skips that
	term.resize <- syscall.SIGWINCH
	if k, err := term.Key(t.Context()); err != nil || k != KeyResize {
		t.Fatalf("Key = %q, %v; want KeyResize", k, err)
	}
	if _, err := pw.WriteString("x"); err != nil {
		t.Fatal(err)
	}
	if k, err := term.Key(t.Context()); err != nil || k != 'x' {
		t.Fatalf("Key = %q, %v; want 'x'", k, err)
	}
}
