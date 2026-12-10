package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/actava-ai/lattice/internal/lattice"
)

// runWith points run at f instead of the live lattice socket.
func runWith(t *testing.T, f *lattice.Lattice) {
	t.Helper()
	t.Setenv("TMUX_PANE", "")
	old := openLattice
	openLattice = func() (*lattice.Lattice, error) {
		if f == nil {
			return nil, errors.New("lattice opened")
		}
		return f, nil
	}
	t.Cleanup(func() { openLattice = old })
}

// Commands that need no lattice state never open it, and an extension command
// is found before the lattice is opened.
func TestRunStatelessDoesNotOpenLattice(t *testing.T) {
	isolate(t)
	runWith(t, nil)
	if out := captureOut(t, func() error { return run([]string{"version"}) }); !strings.Contains(out, "lattice") {
		t.Errorf("version printed %q", out)
	}
	if out := captureOut(t, func() error { return run([]string{"playbook", "--effort", "light"}) }); out == "" {
		t.Error("playbook printed nothing")
	}
	old := extCmds
	extCmds = map[string]func([]string) error{"zz-ext": func(a []string) error {
		if len(a) != 1 || a[0] != "x" {
			t.Errorf("ext got %q", a)
		}
		return errors.New("ext ran")
	}}
	t.Cleanup(func() { extCmds = old })
	if err := run([]string{"zz-ext", "x"}); err == nil || err.Error() != "ext ran" {
		t.Errorf("ext command: %v", err)
	}
	if err := run([]string{"ls"}); err == nil || err.Error() != "lattice opened" {
		t.Errorf("ls must open the lattice: %v", err)
	}
	if err := run(nil); !errors.Is(err, errNoCommand) {
		t.Errorf("no args: %v", err)
	}
}

// The commands run handles inline: their usage errors, their output, and
// the error for a name nobody knows.
func TestRunDispatch(t *testing.T) {
	f := testLattice(t)
	t.Setenv("LATTICE_HOME", f.Home)
	runWith(t, f)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"info"}, "usage: lattice info <name>"},
		{[]string{"info", "a", "b"}, "usage: lattice info <name>"},
		{[]string{"send"}, "usage: lattice send [--force] [--resume] [--now|--queue] <name> \"text\""},
		{[]string{"send", "--force", "--resume", "a"}, "usage: lattice send [--force] [--resume] [--now|--queue] <name> \"text\""},
		{[]string{"close"}, "usage: lattice close <name> [--squad]"},
		{[]string{"kill", "a", "b"}, "usage: lattice close <name> [--squad]"},
		{[]string{"close", "--squad"}, "usage: lattice close <name> [--squad]"},
		{[]string{"park"}, "usage: lattice park <name>"},
		{[]string{"wake", "--force"}, "usage: lattice wake <name> [--force]"},
		{[]string{"wake", "a", "b", "--force"}, "usage: lattice wake <name> [--force]"},
		{[]string{"nope"}, "unknown command \"nope\". Did you mean note?\nRun lattice --help for the commands."},
	} {
		if err := run(c.args); err == nil || err.Error() != c.want {
			t.Errorf("run %q: %v, want %q", c.args, err, c.want)
		}
	}
	for _, args := range [][]string{{"info", "ghost"}, {"send", "ghost", "hi"}, {"park", "ghost"}, {"wake", "ghost"}, {"close", "ghost"}} {
		if err := run(args); err == nil || strings.HasPrefix(err.Error(), "usage:") {
			t.Errorf("run %q: %v, want the lattice's error", args, err)
		}
	}
	if out := captureOut(t, func() error { return run([]string{"help"}) }); !strings.Contains(out, "Usage: lattice <command> [flags]") {
		t.Errorf("help printed %q", out)
	}
	out := captureOut(t, func() error { return run([]string{"profiles"}) })
	if !strings.Contains(out, "fake ") || !strings.Contains(out, "\nprofiles: built-in + ") {
		t.Errorf("profiles printed %q", out)
	}
}
