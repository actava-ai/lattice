package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/supervisor"
)

// Grid 1 keeps the single grid's names; the others are suffixed.
func TestGridInstNames(t *testing.T) {
	for _, tc := range []struct {
		name, session, dir, admiral string
	}{
		{"1", "lattice-grid", "grid", "grid"},
		{"2", "lattice-grid-2", "grid-2", "grid-2"},
		{"research", "lattice-grid-research", "grid-research", "grid-research"},
	} {
		g := gridInst{tc.name}
		if g.session() != tc.session || g.dir("/h") != filepath.Join("/h", tc.dir) || g.admiral() != tc.admiral {
			t.Errorf("%s: %s %s %s", tc.name, g.session(), g.dir("/h"), g.admiral())
		}
		if back, ok := gridOf(g.session()); !ok || back != g {
			t.Errorf("gridOf(%s) = %v %v, want %s", g.session(), back, ok, tc.name)
		}
		if err := supervisor.ValidName(g.admiral()); err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
		// The watcher finds a grid's admiral from its session.
		if a, ok := supervisor.GridAdmiralOf(g.session()); !ok || a != g.admiral() {
			t.Errorf("GridAdmiralOf(%s) = %q %v, want %s", g.session(), a, ok, g.admiral())
		}
	}
	for _, s := range []string{"lattice", "lattice-gridx", "lattice-grid-", "lattice-grid-a.b", "other"} {
		if _, ok := gridOf(s); ok {
			t.Errorf("gridOf(%q) is a grid", s)
		}
		if a, ok := supervisor.GridAdmiralOf(s); ok {
			t.Errorf("GridAdmiralOf(%q) = %q, not a grid", s, a)
		}
	}
	if err := supervisor.ValidName(gridInst{strings.Repeat("x", 24)}.admiral()); err != nil {
		t.Errorf("longest grid name: %v", err)
	}
}

// lattice grid opens a new grid; --name picks one; --resume goes back to the
// one used last.
func TestPickGrid(t *testing.T) {
	now := time.Now()
	up := []gridUp{{gridInst{"3"}, now}, {gridInst{"1"}, now.Add(-time.Minute)}, {gridInst{"x"}, now.Add(-time.Hour)}}
	for _, tc := range []struct {
		desc   string
		up     []gridUp
		name   string
		resume bool
		want   string
		bad    bool
	}{
		{"none up: grid 1", nil, "", false, "1", false},
		{"lowest free number", up, "", false, "2", false},
		{"named", up, "x", false, "x", false},
		{"named, new", up, "lab", true, "lab", false},
		{"resume: used last", up, "", true, "3", false},
		{"resume, none up: grid 1", nil, "", true, "1", false},
		{"bad name", nil, "a:b", false, "", true},
	} {
		g, err := pickGrid(tc.up, tc.name, tc.resume)
		if (err != nil) != tc.bad || (!tc.bad && g.name != tc.want) {
			t.Errorf("%s: %q %v, want %q", tc.desc, g.name, err, tc.want)
		}
	}
}

func TestCutValue(t *testing.T) {
	for _, tc := range []struct {
		args []string
		rest string
		val  string
		bad  bool
	}{
		{[]string{"camp", "--name", "a", "-r"}, "camp -r", "a", false},
		{[]string{"-n", "b"}, "", "b", false},
		{[]string{"--name=c", "x"}, "x", "c", false},
		{[]string{"x"}, "x", "", false},
		{[]string{"--name"}, "", "", true},
		{[]string{"--name="}, "", "", true},
	} {
		rest, val, err := cutValue(tc.args, "--name", "-n")
		if (err != nil) != tc.bad || (!tc.bad && (strings.Join(rest, " ") != tc.rest || val != tc.val)) {
			t.Errorf("%v: %v %q %v", tc.args, rest, val, err)
		}
	}
}

// Two grids are two sessions on the same server, each with its own panes,
// and opening the second leaves the first's Claude alone.
func TestTwoGridsAreSeparate(t *testing.T) {
	c := gridServer(t)
	dir := t.TempDir()
	g1, g2 := gridInst{"1"}, gridInst{"2"}
	if err := openGrid(c, g1, "cat", "cat", dir, gridOpen{dash: true, console: true}); err != nil {
		t.Fatal(err)
	}
	c1, _ := gridPanes(c, g1)
	pid := func(p string) string { out, _ := c.Run("display-message", "-p", "-t", p, "#{pane_pid}"); return out }
	before := pid(c1)
	if err := openGrid(c, g2, "cat", "cat", dir, gridOpen{dash: true, console: true}); err != nil {
		t.Fatal(err)
	}
	c2, d2 := gridPanes(c, g2)
	if c2 == "" || d2 == "" || c2 == c1 {
		t.Fatalf("grid 2 panes %q %q (grid 1 claude %q)", c2, d2, c1)
	}
	if pid(c1) != before {
		t.Error("opening grid 2 restarted grid 1's Claude")
	}
	up := gridsUp(c)
	if len(up) != 2 || !anyGridUp(c) {
		t.Fatalf("grids up: %v", up)
	}
	if g, _ := pickGrid(up, "", false); g.name != "3" {
		t.Errorf("next new grid %q, want 3", g.name)
	}
	if sl, _ := c.Run("show-options", "-v", "-t", g2.session(), "status-left"); !strings.Contains(sl, "grid 2") {
		t.Errorf("grid 2 status-left %q", sl)
	}
}

// Each grid's workspace names its own console admiral, so a campaign its
// Claude starts reports to that grid.
func TestGridWorkspacePerGrid(t *testing.T) {
	f := testLattice(t)
	g := gridInst{"2"}
	dir, err := gridWorkspace(f, g)
	if err != nil {
		t.Fatal(err)
	}
	if dir != filepath.Join(f.Home, "grid-2") {
		t.Errorf("dir %s", dir)
	}
	b, _ := os.ReadFile(filepath.Join(dir, ".mcp.json"))
	if !strings.Contains(string(b), `"grid-2"`) {
		t.Errorf(".mcp.json: %s", b)
	}
	if !supervisor.IsExternal(f.Home, "grid-2") {
		t.Error("grid-2 is not an external admiral")
	}
}

// A campaign started from a grid's shell reports to that grid's admiral;
// anywhere else the owner stays main.
func TestGridAdmiralOf(t *testing.T) {
	sock := func() string { return "/tmp/tmux-1/lattice" }
	sessions := map[string]string{"%1": "lattice-grid", "%2": "lattice-grid-2", "%3": "lattice"}
	session := func(p string) string { return sessions[p] + "\n" }
	for _, tc := range []struct {
		pane, env, want string
	}{
		{"%1", "/tmp/tmux-1/lattice,123,0", "grid"},
		{"%2", "/tmp/tmux-1/lattice,123,0", "grid-2"},
		{"%3", "/tmp/tmux-1/lattice,123,0", ""},
		{"%1", "/tmp/tmux-1/default,123,0", ""},
		{"", "/tmp/tmux-1/lattice,123,0", ""},
		{"%1", "", ""},
	} {
		if got := gridAdmiralOf(tc.pane, tc.env, sock, session); got != tc.want {
			t.Errorf("gridAdmiralOf(%q, %q) = %q, want %q", tc.pane, tc.env, got, tc.want)
		}
	}
}

// The console's server learns from its own pane whether its Claude is the
// one lattice grid started: only then is it told to wait to be woken.
func TestGridClaudeOf(t *testing.T) {
	socket := func() string { return "/tmp/tmux-501/lattice" }
	for _, tc := range []struct {
		name, pane, tmuxEnv, record, want string
	}{
		{"the Claude lattice grid started", "%3", "/tmp/tmux-501/lattice,123,0", supervisor.GridClaudeUp, supervisor.GridClaudeUp},
		{"started again by hand in the shell", "%3", "/tmp/tmux-501/lattice,123,0", supervisor.GridClaudeGone, supervisor.GridClaudeGone},
		{"a grid from before the record", "%3", "/tmp/tmux-501/lattice,123,0", "", ""},
		{"outside tmux", "", "", supervisor.GridClaudeUp, ""},
		{"another tmux server", "%3", "/tmp/tmux-501/default,123,0", supervisor.GridClaudeUp, ""},
	} {
		got := gridClaudeOf(tc.pane, tc.tmuxEnv, socket, func(pane, key string) string {
			if pane != tc.pane || key != supervisor.GridClaudeOption {
				t.Errorf("%s: read %s of %s", tc.name, key, pane)
			}
			return tc.record
		})
		if got != tc.want {
			t.Errorf("%s: gridClaudeOf = %q, want %q", tc.name, got, tc.want)
		}
	}
}
