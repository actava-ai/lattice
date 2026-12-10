package main

import (
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// The chrome lattice sets: the keys back to the grid on the root table,
// the status line that names them only on a session left from a grid, and
// the quit menu in the theme with square single lines.
func TestGridChromeCommands(t *testing.T) {
	cmds := tmuxCommands(nil)
	find := func(args ...string) []string {
		t.Helper()
		for _, c := range cmds {
			if len(c) > len(args) && slices.Equal(c[:len(args)], args) {
				return c
			}
		}
		t.Fatalf("no tmux command %q", args)
		return nil
	}
	for _, key := range []string{"M-g", "©"} {
		c := find("bind-key", "-n", key)
		if !strings.Contains(c[3], "#{"+gridReturnOpt+"}") || !strings.Contains(c[3], "switch-client") ||
			!strings.Contains(c[3], "destroy-unattached on") || !strings.Contains(c[3], "send-keys") {
			t.Errorf("%s runs %q", key, c[3])
		}
	}
	for _, c := range cmds {
		if c[0] == "unbind-key" && slices.Contains(c, "M-g") {
			t.Errorf("configure unbinds the key back: %q", c)
		}
	}
	if sr := find("set-option", "-g", "status-right")[3]; !strings.HasPrefix(sr, "#{?"+gridReturnOpt+",") || !strings.Contains(sr, "Alt-g") {
		t.Errorf("status-right %q", sr)
	}
	if v := find("set-option", "-g", "menu-border-lines")[3]; v != "single" {
		t.Errorf("menu-border-lines %q, want single", v)
	}
	for _, opt := range []string{"menu-style", "menu-selected-style", "menu-border-style"} {
		if v := find("set-option", "-g", opt)[3]; !strings.HasPrefix(v, "fg=#") {
			t.Errorf("%s %q is not from the theme", opt, v)
		}
	}
}

// Every key lattice names on a tmux line is spelled as the key hints are:
// Alt-d, never ⌥d or M-d.
func TestGridChromeKeySpelling(t *testing.T) {
	lines := map[string]string{"grid status": gridStatusRight(), "quit menu": gridQuitMenu}
	for _, c := range tmuxCommands(nil) {
		if c[0] == "set-option" && c[len(c)-2] == "status-right" {
			lines["agent status"] = c[len(c)-1]
		}
	}
	for name, s := range lines {
		for _, bad := range []string{"⌥", "M-", "⏎", "esc ", "enter "} {
			if strings.Contains(s, bad) {
				t.Errorf("%s %q spells a key %q", name, s, bad)
			}
		}
	}
	if s := gridStatusRight(); !strings.Contains(s, "Alt-d") || !strings.Contains(s, "Alt-q") {
		t.Errorf("grid status %q", s)
	}
}

// a in the dashboard and Alt-g back, end to end: a terminal on the grid is
// switched to an agent's session, whose status line names the key back;
// Alt-g puts it back on the grid, which closes with its terminal again.
func TestGridAttachAndBack(t *testing.T) {
	c := gridServer(t)
	g := gridInst{"4"}
	if err := openGrid(c, g, "cat", "cat", t.TempDir(), gridOpen{}); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range gridBackCommands() {
		mustRun(t, c, cmd...)
	}
	agent := mustRun(t, c, "new-session", "-d", "-s", "lattice", "-P", "-F", "#{pane_id}", "cat")
	_, dash := gridPanes(c, g)
	// The terminal: a client of the grid, running in a pane of a second server.
	term := gridServer(t)
	// argv, not a shell line: run by zsh -c, the nested client took the
	// outer server down with it.
	mustRun(t, term, "new-session", "-d", "-x", "100", "-y", "30",
		"env", "-u", "TMUX", "tmux", "-L", c.Socket, "attach-session", "-t", "="+g.session())
	clientOn := func(want string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			got, _ := c.Run("list-clients", "-F", "#{client_session}")
			if got == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("client is on %q, want %q", got, want)
			}
			runtime.Gosched()
		}
	}
	clientOn(g.session())

	// a: what the dashboard runs, from its pane.
	cmd := exec.CommandContext(t.Context(), "tmux", append([]string{"-L", c.Socket}, gridAttachArgs(agent)...)...)
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(e string) bool { return strings.HasPrefix(e, "TMUX") }), "TMUX_PANE="+dash)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("attach: %v: %s", err, out)
	}
	clientOn("lattice")
	if v := mustRun(t, c, "show-options", "-v", "-t", "lattice", gridReturnOpt); v != g.session() {
		t.Errorf("way back %q, want %q", v, g.session())
	}
	if v := mustRun(t, c, "display-message", "-p", "-t", agent, "#{E:status-right}"); !strings.Contains(v, "Alt-g") {
		t.Errorf("agent's status line %q does not name Alt-g", v)
	}

	mustRun(t, term, "send-keys", "M-g")
	clientOn(g.session())
	if v, _ := c.Run("show-options", "-v", "-t", "lattice", gridReturnOpt); v != "" {
		t.Errorf("way back still noted after going back: %q", v)
	}
	if v := mustRun(t, c, "show-options", "-v", "-t", g.session(), "destroy-unattached"); v != "on" {
		t.Errorf("grid destroy-unattached %q after going back, want on", v)
	}
	if v := mustRun(t, c, "display-message", "-p", "-t", agent, "#{E:status-right}"); strings.Contains(v, "Alt-g") {
		t.Errorf("agent's status line %q names Alt-g with no grid to go back to", v)
	}
}

// A grid that closes takes its note with it: the agent's session left from
// it stops naming Alt-g, and a note naming another grid stays.
func TestGridClosedForgetsTheWayBack(t *testing.T) {
	c := gridServer(t)
	for _, s := range []string{"lattice", "other", "lattice-grid", "lattice-grid-2"} {
		mustRun(t, c, "new-session", "-d", "-s", s, "cat")
	}
	for _, cmd := range gridBackCommands() {
		mustRun(t, c, cmd...)
	}
	mustRun(t, c, "set-option", "-t", "lattice", gridReturnOpt, "lattice-grid")
	mustRun(t, c, "set-option", "-t", "other", gridReturnOpt, "lattice-grid-2")
	mustRun(t, c, "kill-session", "-t", "=lattice-grid")
	deadline := time.Now().Add(5 * time.Second)
	for {
		v, _ := c.Run("show-options", "-v", "-t", "lattice", gridReturnOpt)
		if v == "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("note %q stays after its grid closed", v)
		}
		runtime.Gosched()
	}
	if v := mustRun(t, c, "show-options", "-v", "-t", "other", gridReturnOpt); v != "lattice-grid-2" {
		t.Errorf("another grid's note %q, want lattice-grid-2", v)
	}
}
