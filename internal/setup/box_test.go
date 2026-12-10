package setup

import (
	"bytes"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/theme"
)

func TestBox(t *testing.T) {
	var buf bytes.Buffer
	asc, uni := NewStyle(&buf, true), NewStyle(&buf, false)
	for _, tc := range []struct {
		name  string
		st    Style
		title string
		lines []string
		width int
		want  []string
	}{
		{"as wide as its widest line", asc, "Modal", []string{"ok credentials"}, 80, []string{
			"o  Modal ----------+",
			"|                  |",
			"|  ok credentials  |",
			"|                  |",
			"+------------------+",
		}},
		{"a long title widens it", asc, "Campaign pool", []string{"a"}, 80, []string{
			"o  Campaign pool --+",
			"|                  |",
			"|  a               |",
			"|                  |",
			"+------------------+",
		}},
		{"Unicode corners, square", uni, "N", []string{"x"}, 80, []string{
			"◇  N ──────┐",
			"│          │",
			"│  x       │",
			"│          │",
			"├──────────┘",
		}},
		{"a narrow terminal wraps a word too long for a line", asc, "T", []string{strings.Repeat("y", 40)}, 21, []string{
			"o  T --------------+",
			"|                  |",
			"|  yyyyyyyyyyyyyy  |",
			"|  yyyyyyyyyyyyyy  |",
			"|  yyyyyyyyyyyy    |",
			"|                  |",
			"+------------------+",
		}},
		{"a long fix wraps under its command, no word cut", asc, "Modal", []string{
			"! sandbox binary  not built",
			"  -> cd ~/src/lattice && LATTICE_HOME=~/scratch/home/.lattice make pool-binary",
		}, 41, []string{
			"o  Modal ------------------------------+",
			"|                                      |",
			"|  ! sandbox binary  not built         |",
			"|    -> cd ~/src/lattice &&            |",
			"|       LATTICE_HOME=~/scratch/home/.  |",
			"|       lattice make pool-binary       |",
			"|                                      |",
			"+--------------------------------------+",
		}},
		{"a detail wraps under itself", asc, "This machine", []string{
			"! PATH  ~/.local/bin is not on PATH; lattice and the agent CLIs installed there will not run",
		}, 41, []string{
			"o  This machine -----------------------+",
			"|                                      |",
			"|  ! PATH  ~/.local/bin is not on      |",
			"|          PATH; lattice and the       |",
			"|          agent CLIs installed there  |",
			"|          will not run                |",
			"|                                      |",
			"+--------------------------------------+",
		}},
		{"a title too long ends in an ellipsis", asc, "/private/tmp/a/very/long/path/to/config.toml", []string{"x"}, 31, []string{
			"o  /private/tmp/a/very/lo… --+",
			"|                            |",
			"|  x                         |",
			"|                            |",
			"+----------------------------+",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.st.box(tc.title, theme.Working, tc.lines, tc.width)
			for i := range got {
				got[i] = ansi.Strip(got[i])
			}
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
	// Never wider than maxBox, however long a line is.
	for _, l := range asc.box("T", theme.Working, []string{strings.Repeat("z", 200)}, 300) {
		if w := lipgloss.Width(l); w != maxBox {
			t.Errorf("line of %d cells, want %d: %q", w, maxBox, l)
		}
	}
}

func TestSection(t *testing.T) {
	var buf bytes.Buffer
	st := NewStyle(&buf, true)
	got := ansi.Strip(st.section("Checks", 1, 5, 80))
	if !strings.HasPrefix(got, "+- Checks --") || !strings.HasSuffix(got, "-- 1/5") || len(got) != 60 {
		t.Errorf("section = %q (%d cells)", got, len(got))
	}
	if got := ansi.Strip(st.section("Checks", 1, 5, 30)); len(got) != 29 {
		t.Errorf("narrow section = %q (%d cells)", got, len(got))
	}
}

// A run's total is fixed at its first divider and never changes: Accounts,
// dropped once campaigns are left for later, shows as skipped in its place.
func TestSectionCounts(t *testing.T) {
	for _, tc := range []struct {
		name string
		keys []rune
		cur  Current
		has  []string
	}{
		{"campaigns left for later", []rune{KeyDown, Enter, Enter, Enter, Enter, Enter, Enter, 'q'}, Current{}, // full, agents, profile, edits, not now, save
			[]string{"o  Accounts 5/6 | skipped: campaigns are off\n|\n+- Review ", " 6/6\n"}},
		{"nothing to write", []rune{KeyDown, Enter, Enter, Enter, Enter, Enter, 'q'}, Current{Profile: "claude", ClaudeMode: "accept-edits", ClaudeModeSet: true}, // the current answers kept
			[]string{"o  Accounts 5/6 | skipped: campaigns are off\n|\no  Review 6/6 | skipped: nothing to change"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t, tc.keys...)
			f.cur = tc.cur
			f.env.ModalCreds = func() bool { return false }
			f.run(t, "")
			f.has(t, append([]string{"Checks ", " 1/6\n", "Agents ", " 2/6\n", "Permissions ", " 3/6\n", "Campaigns ", " 4/6\n"}, tc.has...)...)
			f.lacks(t, "+- Accounts", "/5\n")
			last := 0
			for l := range strings.SplitSeq(f.out.String(), "\n") {
				if _, n, ok := strings.Cut(l, "/"); ok && strings.HasPrefix(l, "+- ") {
					got, err := strconv.Atoi(n)
					if err != nil || got != last && last != 0 {
						t.Errorf("the total changed at %q", l)
					}
					last = got
				}
			}
		})
	}
}

// Exactly one │ line between blocks: never two bare rail lines in a row,
// in any of these runs.
func TestSingleSpacing(t *testing.T) {
	for _, tc := range []struct {
		name  string
		keys  []rune
		setup func(f *fake)
	}{
		{"quick", []rune{Enter, Enter, Enter, Enter, Enter}, nil},
		{"full, a pool and an account", []rune{KeyDown, Enter, Enter, Enter, Enter, Enter, Enter, Enter, Enter, Enter, Enter, Enter, Enter, Enter}, nil},
		{"without asking, an existing pool, accounts", []rune{KeyUp, Enter, Enter, Enter, KeyDown, Enter, 'n', KeyDown, Enter, 'y', Enter, Enter, Enter, 'q'}, func(f *fake) {
			f.cur.Pools = []Pool{{Name: "science", Max: 100, Local: "auto"}}
			f.accounts = []Account{{Name: "me", Kind: "oauth", Anthropic: true}}
			f.env.Codex = func() bool { return true }
		}},
		{"stopped mid-run", []rune{KeyDown, Enter, Enter}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t, tc.keys...)
			f.secrets = []string{"tok"}
			if tc.setup != nil {
				tc.setup(f)
			}
			if _, err := Run(t.Context(), f.env, ""); err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(f.out.String(), "\n")
			for i := 1; i < len(lines); i++ {
				if lines[i] == "|" && lines[i-1] == "|" {
					t.Fatalf("two bare rail lines at line %d:\n%s", i, f.out.String())
				}
			}
		})
	}
}

// An answered question is two lines: ◇ and the question, then the answer
// on the rail, in Working and Text.
func TestAnswered(t *testing.T) {
	var buf bytes.Buffer
	st := NewStyle(&buf, false)
	got := st.answered("How?", "Full setup")
	if len(got) != 2 || ansi.Strip(got[0]) != "◇  How?" || ansi.Strip(got[1]) != "│  Full setup" {
		t.Errorf("answered = %q", got)
	}
	r, out := promptRunner(t, []rune{'y'}, true)
	p := &confirmPrompt{said: "Yes, without asking"}
	if err := r.ask(t.Context(), "Allow it?", p, frame{}); err != nil || !p.yes {
		t.Fatal(err)
	}
	if !strings.HasSuffix(out.String(), "o  Allow it?\r\n|  Yes, without asking\r\n") {
		t.Errorf("collapsed = %q", out)
	}
}
