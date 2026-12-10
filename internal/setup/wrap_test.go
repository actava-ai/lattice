package setup

import (
	"bytes"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// A rail line wider than the terminal wraps with its │ and indent on every
// piece, and no piece runs past the width.
func TestRailWrap(t *testing.T) {
	for _, tc := range []struct {
		name string
		say  []string
		want []string
	}{
		{"a fix wraps under its command", []string{"|    -> cd ~/src/lattice && LATTICE_HOME=~/lab/.lattice make pool-binary"}, []string{
			"|    -> cd ~/src/lattice &&",
			"|       LATTICE_HOME=~/lab/.lattice",
			"|       make pool-binary",
		}},
		{"a detail wraps under itself", []string{"|  ! PATH  ~/.local/bin is not on PATH; the agent CLIs there will not run"}, []string{
			"|  ! PATH  ~/.local/bin is not on PATH;",
			"|          the agent CLIs there will",
			"|          not run",
		}},
		{"a hyphen is no break", []string{"|  see https://x.io/actava-ai/lattice-doc now"}, []string{
			"|  see",
			"|  https://x.io/actava-ai/lattice-doc",
			"|  now",
		}},
		{"a question wraps under its text", []string{"o  Which agent should Claude start when you don't name one?"}, []string{
			"o  Which agent should Claude start when",
			"|  you don't name one?",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, out := promptRunner(t, nil, false)
			for _, l := range tc.say {
				r.say(l)
			}
			got := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
			for _, l := range got {
				if ansi.StringWidth(l) > 39 {
					t.Errorf("line of %d cells on a 40-cell terminal: %q", ansi.StringWidth(l), l)
				}
			}
		})
	}
}

// Colour carried by a wrapped piece ends with it, so it never runs into
// the rail or border after it.
func TestWrapClosesColour(t *testing.T) {
	s := "\x1b[2m" + strings.Repeat("word ", 12) + "\x1b[0m"
	for _, p := range wrapHang(s, 20, 2) {
		if !strings.HasSuffix(p, "\x1b[0m") {
			t.Errorf("piece %q leaves its colour on", p)
		}
	}
}

// lattice setup --check wraps a long item under its name and a long fix
// under its command.
func TestPrintItemsWrap(t *testing.T) {
	var out bytes.Buffer
	PrintItems(&out, NewStyle(&out, true), []Item{{Name: "PATH", Detail: "~/.local/bin is not on PATH, so the agent CLIs there will not run",
		Fix: `export PATH="$HOME/.local/bin:$PATH" && hash -r`, Level: Warn}}, 40)
	want := "  ! PATH: ~/.local/bin is not on PATH,\n" +
		"    so the agent CLIs there will not\n" +
		"    run\n" +
		`      -> export` + "\n" +
		`         PATH="$HOME/.local/bin:$PATH"` + "\n" +
		"         && hash -r\n"
	if out.String() != want {
		t.Errorf("got\n%s\nwant\n%s", out.String(), want)
	}
}
