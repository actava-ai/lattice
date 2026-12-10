package lattice

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/board"
	"github.com/actava-ai/lattice/internal/tmux"
	"github.com/actava-ai/lattice/internal/tools"
)

// newOffline is a Lattice on a tmux socket nothing listens on, with the
// user's config.toml kept out.
func newOffline(t *testing.T) *Lattice {
	t.Helper()
	t.Setenv("LATTICE_CONFIG", filepath.Join(t.TempDir(), "none.toml"))
	f, err := New(&tmux.Client{Socket: "lattice-test-unused"}, t.TempDir(), "/bin/lattice")
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// Hermes takes auto (command approvals off) only from its env, so the acp
// host's window gets HERMES_YOLO_MODE=1 in auto and not otherwise, and the
// loaded profile is left as it was.
func TestACPModeEnvSetup(t *testing.T) {
	f := newOffline(t)
	cases := []struct {
		mode, want, session string
	}{
		{"auto", "1", "dont_ask"},
		{"", "", "default"},
		{"accept-edits", "", "accept_edits"},
	}
	for _, c := range cases {
		p, o, err := f.acpSetup("h1", "hermes", f.Profiles["hermes"], c.mode, f.launchVars("h1", "", f.Profiles["hermes"], f.Prefs.For("hermes"), "", true))
		if err != nil {
			t.Fatal(err)
		}
		if got := p.Env["HERMES_YOLO_MODE"]; got != c.want || o.Mode != c.session || o.MCP == "" {
			t.Errorf("mode %q: HERMES_YOLO_MODE=%q session mode %q mcp %q; want %q %q", c.mode, got, o.Mode, o.MCP, c.want, c.session)
		}
	}
	if _, ok := f.Profiles["hermes"].Env["HERMES_YOLO_MODE"]; ok {
		t.Error("acpSetup wrote the mode env into the loaded profile")
	}
}

// writeRollout writes a Codex rollout for id in cwd, named for created.
func writeRollout(t *testing.T, codexHome string, created time.Time, id, cwd string) {
	t.Helper()
	d := filepath.Join(codexHome, "sessions", created.Format("2006"), created.Format("01"), created.Format("02"))
	if err := os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	line := fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"cwd":%q}}`+"\n", id, cwd)
	name := "rollout-" + created.Format("2006-01-02T15-04-05") + "-" + id + ".jsonl"
	if err := os.WriteFile(filepath.Join(d, name), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A codex agent's session id comes from the first rollout Codex wrote for
// its dir after it started, read from CODEX_HOME before the board lock and
// recorded under it. Two agents in one dir get one rollout each; an id
// another agent holds, other families, dead panes and agents that have an id
// are left alone.
func TestCodexSessionDiscovery(t *testing.T) {
	f := newOffline(t)
	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	dir, other := t.TempDir(), t.TempDir()
	now := time.Now().Truncate(time.Second)
	writeRollout(t, codexHome, now.Add(-2*time.Hour), "users-own", dir) // older, still running
	writeRollout(t, codexHome, now.Add(-50*time.Second), "r1", dir)
	writeRollout(t, codexHome, now.Add(-40*time.Second), "held", dir)
	writeRollout(t, codexHome, now.Add(-20*time.Second), "r2", dir)
	agents := []*board.Agent{
		{Name: "c2", Profile: "codex", Dir: dir, Created: now.Add(-55 * time.Second)},
		{Name: "c1", Profile: "codex", Dir: dir, Created: now.Add(-60 * time.Second)},
		{Name: "late", Profile: "codex", Dir: dir, Created: now.Add(-10 * time.Second)},
		{Name: "kept", Profile: "codex", Dir: dir, Created: now.Add(-time.Hour), SessionID: "mine"},
		{Name: "u1", Profile: "claude", Dir: dir, Created: now.Add(-time.Hour), SessionID: "held"},
		{Name: "v1", Profile: "vibe", Dir: dir, Created: now.Add(-time.Minute)},
		{Name: "away", Profile: "codex", Dir: other, Created: now.Add(-time.Minute)},
		{Name: "dead", Profile: "codex", Dir: dir, Created: now.Add(-90 * time.Second)},
	}
	if err := f.Store.Update(func(b *board.Board) error {
		for _, a := range agents {
			b.Agents[a.Name] = a
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	refresh := func(at time.Time) {
		found := f.codexSessions(func(n string) bool { return n != "dead" }, at)
		if err := f.Store.Update(func(b *board.Board) error { f.applyCodexSessions(b, found); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	refresh(now)
	want := map[string]string{"c1": "r1", "c2": "r2", "late": "", "kept": "mine", "u1": "held", "v1": "", "away": "", "dead": ""}
	check := func() {
		t.Helper()
		for name, id := range want {
			if got := f.Store.Load().Agents[name].SessionID; got != id {
				t.Errorf("%s: session id %q want %q", name, got, id)
			}
		}
	}
	check()
	// A rollout that turns up later is found once the agent's throttle lets
	// it look again, not on the next poll.
	writeRollout(t, codexHome, now.Add(-5*time.Second), "r3", dir)
	refresh(now.Add(time.Second))
	check()
	refresh(now.Add(codexScanEvery + time.Second))
	want["late"] = "r3"
	check()
	// Every codex agent with a live pane is accounted for; "dead" still waits.
	if f.codex.none {
		t.Error("a codex agent still waiting, but the scan says none")
	}
}

// The host is told to re-attach the session's MCP servers after a model
// switch only for a profile that asks for it and passes them over the
// session: Hermes, not Claude or Copilot.
func TestACPReattachMCPFlag(t *testing.T) {
	f := newOffline(t)
	hermes := f.Profiles["hermes"]
	off := hermes
	off.ACPMCPReattach = false
	noSession := f.Profiles["copilot"]
	noSession.ACPMCPReattach = true
	cases := []struct {
		name string
		p    tools.Profile
		want bool
	}{
		{"hermes", hermes, true},
		{"session MCP without the key", off, false},
		{"the key without session MCP", noSession, false},
	}
	for _, c := range cases {
		_, o, err := f.acpSetup("a1", c.name, c.p, "", tools.Vars{})
		if err != nil {
			t.Fatal(err)
		}
		argv := strings.Join(ACPHostArgv("/bin/lattice", "a1", "/d", o, []string{"tool"}), " ")
		if o.ReattachMCP != c.want || strings.Contains(argv, " --reattach-mcp ") != c.want {
			t.Errorf("%s: ReattachMCP %v, argv %q; want %v", c.name, o.ReattachMCP, argv, c.want)
		}
		if c.want && !strings.Contains(argv, `"lattice-peer"`) {
			t.Errorf("%s: flag without the servers: %q", c.name, argv)
		}
	}
	if f.Profiles["claude"].ACPMCPReattach {
		t.Error("claude re-attaches MCP servers")
	}
}
