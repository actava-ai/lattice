package main

import (
	"io/fs"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// citeRE is a design citation, which user text never carries.
var citeRE = regexp.MustCompile(`A[D]R-\d|D[E]SIGN §|§\d`) // bracketed so the export check does not read the pattern as a citation

// Every command answers -h and --help the same way: its usage first, on
// stdout, exit 0, never Go's flag text, never a citation; one whose flag
// set reads first lists its flags.
func TestEveryCommandHelp(t *testing.T) {
	f := testLattice(t)
	t.Setenv("LATTICE_HOME", f.Home)
	runWith(t, f)
	names := slices.Concat(slices.Collect(maps.Keys(statelessCmds)), slices.Collect(maps.Keys(latticeCmds)))
	for _, name := range names {
		if name == "--version" {
			continue
		}
		want := "Usage: lattice " + name
		if name == "kill" {
			want = "Usage: lattice close"
		}
		d, ok := docFor(name)
		if !ok {
			t.Errorf("lattice %s has no help", name)
			continue
		}
		for _, h := range []string{"--help", "-h"} {
			var err error
			out := captureOut(t, func() error { err = run([]string{name, h}); return err })
			switch {
			case err != nil:
				t.Errorf("lattice %s %s: %v", name, h, err)
			case !strings.HasPrefix(out, want):
				t.Errorf("lattice %s %s printed %.80q, want it to start %q", name, h, out, want)
			case strings.Contains(out, "help requested") || strings.Contains(out, "Usage of "):
				t.Errorf("lattice %s %s printed the flag package's text:\n%s", name, h, out)
			case citeRE.MatchString(out):
				t.Errorf("lattice %s %s cites the design: %q", name, h, citeRE.FindString(out))
			case d.flags && !strings.Contains(out, "\nFlags\n"):
				t.Errorf("lattice %s %s lists no flags:\n%s", name, h, out)
			}
			for l := range strings.Lines(out) {
				if w := ansi.StringWidth(strings.TrimRight(l, "\n")); w > 80 {
					t.Errorf("lattice %s %s: %d columns wide: %q", name, h, w, l)
				}
			}
		}
	}
}

// Each subcommand of a group answers --help with its own usage and an
// example.
func TestGroupSubcommandHelp(t *testing.T) {
	isolate(t)
	runWith(t, nil)
	for name, g := range groups {
		for _, sub := range g.subs {
			want := "Usage: lattice " + name + " " + sub
			out := captureOut(t, func() error { return run([]string{name, sub, "--help"}) })
			if !strings.HasPrefix(out, want) || !strings.Contains(out, "lattice "+name+" --help") {
				t.Errorf("lattice %s %s --help printed %q, want it to start %q", name, sub, out, want)
			}
		}
	}
}

// Asking a flags:true command for help runs nothing past its flag parse:
// no file in the lattice home or the working dir, no tmux (none on PATH).
func TestHelpProbeHasNoSideEffects(t *testing.T) {
	f := testLattice(t)
	t.Setenv("LATTICE_HOME", f.Home)
	runWith(t, f)
	t.Setenv("PATH", t.TempDir())
	cwd := t.TempDir()
	t.Chdir(cwd)
	before := listTree(t, f.Home)
	for _, d := range cmdDocs {
		if !d.flags {
			continue
		}
		out := captureOut(t, func() error { return showCmdHelp(d.name) })
		if !strings.Contains(out, "\nFlags\n") {
			t.Errorf("lattice %s: the help probe found no flag set; its handler does work before cmdFlags", d.name)
		}
	}
	if after := listTree(t, f.Home); !slices.Equal(before, after) {
		t.Errorf("help probes wrote in the lattice home: %v -> %v", before, after)
	}
	if got := listTree(t, cwd); len(got) > 0 {
		t.Errorf("help probes wrote in the working dir: %v", got)
	}
}

// listTree is every path under dir, sorted.
func listTree(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, _ fs.DirEntry, err error) error {
		if p != dir {
			out = append(out, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// lattice help campaign run is lattice campaign run --help; an extension
// command without help of its own still answers --help.
func TestHelpForms(t *testing.T) {
	isolate(t)
	runWith(t, nil)
	a := captureOut(t, func() error { return run([]string{"help", "campaign", "run"}) })
	b := captureOut(t, func() error { return run([]string{"campaign", "run", "--help"}) })
	if a != b || !strings.HasPrefix(a, "Usage: lattice campaign run") {
		t.Errorf("help campaign run printed %.60q, campaign run --help %.60q", a, b)
	}
	old := extCmds
	extCmds = map[string]func([]string) error{"zz-ext": func([]string) error { return nil }}
	t.Cleanup(func() { extCmds = old })
	if out := captureOut(t, func() error { return run([]string{"zz-ext", "--help"}) }); !strings.HasPrefix(out, "Usage: lattice zz-ext") {
		t.Errorf("zz-ext --help printed %q", out)
	}
}

// lattice --help fits on a screen: at most 60 lines, none wider than 80
// columns in plain mode, every section and the docs link there; help --all
// names every command.
func TestTopHelpFits(t *testing.T) {
	isolate(t)
	for _, args := range [][]string{{"--help"}, {"-h"}, {"help"}} {
		out := captureOut(t, func() error { return run(args) })
		lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
		if len(lines) > 60 {
			t.Errorf("lattice %s: %d lines, want at most 60", args[0], len(lines))
		}
		for _, l := range lines {
			if w := ansi.StringWidth(l); w > 80 || strings.HasSuffix(l, " ") {
				t.Errorf("lattice %s: line %q is %d wide or ends in a space", args[0], l, w)
			}
		}
		for _, w := range []string{"Usage: lattice <command> [flags]", "\nStart\n", "\nAgents\n", "\nCampaigns\n", "\nCode\n", "More: ", "\nExamples\n", docsURL} {
			if !strings.Contains(out, w) {
				t.Errorf("lattice %s lacks %q:\n%s", args[0], w, out)
			}
		}
		if citeRE.MatchString(out) {
			t.Errorf("lattice %s cites the design", args[0])
		}
	}
	all := captureOut(t, func() error { return run([]string{"help", "--all"}) })
	for _, d := range cmdDocs {
		if !strings.Contains(all, "\n  "+d.name+" ") {
			t.Errorf("lattice help --all does not list %s", d.name)
		}
	}
}

// A typo gets the closest command and where the list is, in at most three
// lines, never the list itself.
func TestUnknownCommandIsAHint(t *testing.T) {
	isolate(t)
	runWith(t, nil)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"spwan"}, `unknown command "spwan". Did you mean spawn?`},
		{[]string{"help", "campaig"}, `unknown command "campaig". Did you mean campaign?`},
		{[]string{"zzzzzz"}, `unknown command "zzzzzz"`},
	} {
		err := run(tc.args)
		if err == nil {
			t.Fatalf("run %q: no error", tc.args)
		}
		msg := err.Error()
		if n := strings.Count(msg, "\n") + 1; n > 3 || !strings.HasPrefix(msg, tc.want) || !strings.Contains(msg, "Run lattice --help") {
			t.Errorf("run %q: %d lines %q, want at most 3 starting %q", tc.args, n, msg, tc.want)
		}
	}
}

// A bad flag names the closest good one, the usage line and the help.
func TestBadFlagIsAHint(t *testing.T) {
	isolate(t)
	runWith(t, nil)
	tests := []struct {
		args []string
		want []string
	}{
		{[]string{"doctor", "--jsn"}, []string{"doctor: unknown flag --jsn. Did you mean --json?", "Usage: lattice doctor [--json]", "Run lattice doctor --help for its flags."}},
		{[]string{"graph", "-C"}, []string{"graph: -C needs a value", "Run lattice graph --help"}},
		{[]string{"stats", "--since", "1d", "--bye", "kind"}, []string{"stats: unknown flag --bye. Did you mean --by?"}},
	}
	for _, tt := range tests {
		err := run(tt.args)
		for _, w := range tt.want {
			if err == nil || !strings.Contains(err.Error(), w) {
				t.Errorf("run %q: %v\nwant it to contain %q", tt.args, err, w)
			}
		}
		if err != nil && strings.Count(err.Error(), "\n") > 2 {
			t.Errorf("run %q: more than three lines: %q", tt.args, err)
		}
	}
}

// -h and --help are help only where the flag parser reads flags: before
// the first word and before "--". After that they are the command's text.
func TestHelpOnlyWhereFlagsAre(t *testing.T) {
	for _, tc := range []struct {
		args []string
		help bool
	}{
		{[]string{"--help"}, true},
		{[]string{"-h"}, true},
		{[]string{"--force", "--help"}, true},
		{[]string{"docs", "--help"}, false},
		{[]string{"--", "--help"}, false},
		{[]string{"docs", "tidy", "-h"}, false},
		{nil, false},
	} {
		if got := helpFirst(tc.args); got != tc.help {
			t.Errorf("helpFirst(%q) = %v, want %v", tc.args, got, tc.help)
		}
	}
	// lattice send docs --help is text for agent docs: it reaches send,
	// which has no agent docs, and prints no help.
	f := testLattice(t)
	t.Setenv("LATTICE_HOME", f.Home)
	runWith(t, f)
	if err := run([]string{"send", "docs", "--help"}); err == nil || !strings.Contains(err.Error(), `"docs"`) {
		t.Errorf("send docs --help: %v; want send's own error about agent docs", err)
	}
	var err error
	// A help flag after a flag's value is still help, from the command's
	// own flag set.
	out := captureOut(t, func() error { err = run([]string{"stats", "--since", "1d", "--help"}); return err })
	if err != nil || !strings.HasPrefix(out, "Usage: lattice stats") || !strings.Contains(out, "--since string") {
		t.Errorf("stats --since 1d --help: err %v, printed %q", err, out)
	}
}

// The renderer lines descriptions up after the longest name, wraps under
// itself and leaves no trailing space.
func TestHelpRows(t *testing.T) {
	var b strings.Builder
	p := helpPrinter{w: &b, width: 40}
	p.rows([][2]string{{"ls", "list"}, {"takeover", "move an agent between hosts and screens of tools"}}, 12)
	want := "  ls        list\n  takeover  move an agent between hosts\n            and screens of tools\n"
	if b.String() != want {
		t.Errorf("rows:\n%s\nwant:\n%s", b.String(), want)
	}
}
