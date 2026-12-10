package main

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/gridview"
	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/supervisor"
	"github.com/actava-ai/lattice/internal/tmux"
	"github.com/actava-ai/lattice/internal/tools"
)

func gridServer(t *testing.T) *tmux.Client {
	t.Helper()
	c := &tmux.Client{Socket: fmt.Sprintf("lattice-test-%d", rand.Int64()), Config: "/dev/null"}
	t.Cleanup(func() { c.KillServer() })
	if _, err := c.Run("start-server"); err != nil {
		t.Skip("tmux unavailable")
	}
	return c
}

func paneX(t *testing.T, c *tmux.Client, pane string) int {
	t.Helper()
	out, _ := c.Run("display-message", "-p", "-t", pane, "#{pane_left}")
	var x int
	fmt.Sscan(out, &x)
	return x
}

// lattice grid makes Claude on the left and the dashboard on the right, and
// running it again leaves a live Claude alone: the user's session stays.
// Only the pane that is gone comes back.
func TestOpenGridKeepsClaudeAndRestoresWhatIsGone(t *testing.T) {
	c := gridServer(t)
	g1 := gridInst{gridFirst}
	dir := t.TempDir()
	if err := openGrid(c, g1, "cat", "cat", dir, gridOpen{}); err != nil {
		t.Fatal(err)
	}
	console, dash := gridPanes(c, g1)
	if console == "" || dash == "" {
		t.Fatalf("panes: claude %q, dashboard %q", console, dash)
	}
	if paneX(t, c, console) >= paneX(t, c, dash) {
		t.Errorf("claude at x=%d, dashboard at x=%d: want claude on the left", paneX(t, c, console), paneX(t, c, dash))
	}
	if got := c.PaneOption(dash, gridTitleOpt); got == "" {
		t.Error("the dashboard has no border title")
	}
	if active, _ := c.Run("display-message", "-p", "-t", gridSession, "#{pane_id}"); active != console {
		t.Errorf("active pane %s, want claude %s", active, console)
	}
	if kt, _ := c.Run("show-options", "-v", "-t", gridSession, "key-table"); kt != gridKeyTable {
		t.Errorf("grid key table %q, want %q: lattice's wall keys would reach the grid", kt, gridKeyTable)
	}
	if keys, _ := c.Run("list-keys", "-T", gridKeyTable); !strings.Contains(keys, "M-Left") || !strings.Contains(keys, "select-pane -t = \\; send-keys -M") || strings.Contains(keys, "M-s ") {
		t.Errorf("grid keys:\n%s", keys)
	}
	pid := func(p string) string { out, _ := c.Run("display-message", "-p", "-t", p, "#{pane_pid}"); return out }
	claudePid, dashPid := pid(console), pid(dash)

	if err := openGrid(c, g1, "cat", "cat", dir, gridOpen{}); err != nil {
		t.Fatal(err)
	}
	if c2, d2 := gridPanes(c, g1); c2 != console || d2 != dash || pid(console) != claudePid || pid(dash) != dashPid {
		t.Errorf("a second lattice grid changed the panes: %s %s → %s %s", console, dash, c2, d2)
	}
	if err := openGrid(c, g1, "cat", "cat", dir, gridOpen{dash: true}); err != nil { // lattice grid <id>: the dashboard shows it
		t.Fatal(err)
	}
	if pid(console) != claudePid || pid(dash) == dashPid {
		t.Errorf("restart: claude pid %s→%s (want kept), dashboard %s→%s (want new)", claudePid, pid(console), dashPid, pid(dash))
	}

	dashPid = pid(dash)
	if err := openGrid(c, g1, "cat", "cat", dir, gridOpen{dash: true, console: true}); err != nil { // lattice grid: both afresh
		t.Fatal(err)
	}
	if c2, _ := gridPanes(c, g1); c2 != console || pid(console) == claudePid || pid(dash) == dashPid {
		t.Errorf("afresh: claude %s pid %s→%s, dashboard pid %s→%s: want both new, in place", c2, claudePid, pid(console), dashPid, pid(dash))
	}

	c.Run("send-keys", "-t", dash, "C-d") // the dashboard (cat) ends: its pane stays, dead
	for deadline := time.Now().Add(5 * time.Second); ; {
		if out, _ := c.Run("display-message", "-p", "-t", dash, "#{pane_dead}"); out == "1" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the dashboard never died")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := openGrid(c, g1, "cat", "cat", dir, gridOpen{}); err != nil {
		t.Fatal(err)
	}
	if _, d := gridPanes(c, g1); d != dash {
		t.Errorf("after the dashboard died: dashboard %q, want %s restarted in place", d, dash)
	}
	if out, _ := c.Run("display-message", "-p", "-t", dash, "#{pane_dead}"); out != "0" {
		t.Errorf("dashboard still dead (%q)", out)
	}

	c.Run("kill-pane", "-t", console)
	if err := openGrid(c, g1, "cat", "cat", dir, gridOpen{}); err != nil {
		t.Fatal(err)
	}
	c3, d3 := gridPanes(c, g1)
	if c3 == "" || d3 != dash || paneX(t, c, c3) >= paneX(t, c, d3) {
		t.Errorf("after claude quit: claude %q at %d, dashboard %q at %d", c3, paneX(t, c, c3), d3, paneX(t, c, d3))
	}
}

// The workspace gives plain claude the lattice server as the console admiral
// and keeps the user's own project settings.
func TestGridWorkspace(t *testing.T) {
	f := testLattice(t)
	dir := filepath.Join(f.Home, "grid")
	if err := os.MkdirAll(filepath.Join(dir, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	user := `{"model":"opus","permissions":{"allow":["Bash(ls:*)"]}}`
	if err := os.WriteFile(filepath.Join(dir, ".claude", "settings.json"), []byte(user), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 { // twice: nothing is added twice
		if _, err := gridWorkspace(f, gridInst{gridFirst}); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(filepath.Join(dir, ".mcp.json"))
	if !strings.Contains(string(b), `"--console"`) || !strings.Contains(string(b), `"grid"`) {
		t.Errorf(".mcp.json: %s", b)
	}
	var set struct {
		Model   string   `json:"model"`
		Enabled []string `json:"enabledMcpjsonServers"`
		Perms   struct {
			Allow []string `json:"allow"`
			Dirs  []string `json:"additionalDirectories"`
		} `json:"permissions"`
	}
	b, _ = os.ReadFile(filepath.Join(dir, ".claude", "settings.json"))
	if err := json.Unmarshal(b, &set); err != nil {
		t.Fatal(err)
	}
	if set.Model != "opus" || len(set.Enabled) != 1 || len(set.Perms.Allow) != 2 || set.Perms.Allow[0] != "Bash(ls:*)" || len(set.Perms.Dirs) != 1 {
		t.Errorf("settings: %s", b)
	}
	if !supervisor.IsExternal(f.Home, gridAdmiral) {
		t.Error("the console admiral is not registered as external")
	}
}

func writeCampaign(t *testing.T, home, id, log string, age time.Duration) {
	t.Helper()
	dir := campaign.Dir(home, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "campaign.toml"), []byte("[campaign]\npool = \"p\"\n\n[unit.a]\ncmd = \"true\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "state.jsonl")
	if err := os.WriteFile(p, []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-age)
	if err := os.Chtimes(p, at, at); err != nil {
		t.Fatal(err)
	}
	if log == "" { // a campaign with nothing done yet: a runner drives it
		release, err := campaign.HoldRunner(home, id)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(release)
	}
}

// The dashboard lists every campaign, running first, and opens one by
// itself only when it starts: an old campaign never takes the screen.
func TestHomeFollowsOnlyACampaignThatStarts(t *testing.T) {
	home := t.TempDir()
	s := &homeSource{home: home}
	snap, _ := s.Snapshot(t.Context())
	if len(snap.Cells) != 0 || snap.Home == nil || len(snap.Home.Facts) != 0 || s.Follow() != "" {
		t.Fatalf("empty: %+v", snap)
	}
	writeCampaign(t, home, "old", `{"ev":"done","unit":"a"}`+"\n", time.Hour)
	snap, _ = s.Snapshot(t.Context())
	if f := s.Follow(); snap.State != "idle" || len(snap.Recent) != 1 || f != "" {
		t.Fatalf("one ended campaign: state %q, recent %d, follow %q; want idle and nothing opened", snap.State, len(snap.Recent), f)
	}
	writeCampaign(t, home, "new", "", 0)
	snap, _ = s.Snapshot(t.Context())
	if snap.State != gridview.PulseWorking || snap.Count != 1 || snap.Cells[0].ID != "new" {
		t.Fatalf("state %d %q, first cell %q; want 1 working, new first", snap.Count, snap.State, snap.Cells[0].ID)
	}
	if got := s.Follow(); got != "new" {
		t.Errorf("follow %q, want the campaign that started", got)
	}
	s.Snapshot(t.Context())
	if got := s.Follow(); got != "" {
		t.Errorf("follow %q on the next refresh, want nothing new", got)
	}

	// A campaign is open on screen, so the home view no longer refreshes:
	// one that starts now still takes the screen.
	writeCampaign(t, home, "new", `{"ev":"done","unit":"a"}`+"\n", time.Minute)
	writeCampaign(t, home, "next", "", 0)
	s.checked = time.Time{}
	if got := s.Follow(); got != "next" {
		t.Errorf("follow %q with a campaign open and no home refresh, want next, which just started", got)
	}

	given := &homeSource{home: home, first: "old"}
	given.Snapshot(t.Context())
	if a, b := given.Follow(), given.Follow(); a != "old" || b != "" {
		t.Errorf("lattice grid old: follow %q then %q; want old, then no jump to the running one", a, b)
	}
}

// lattice grid starts afresh, and so does its dashboard: a campaign that
// ended before the session started is left out, unless it was named;
// one that is still running, or ends during the session, is shown.
func TestHomeShowsOnlyThisSession(t *testing.T) {
	home := t.TempDir()
	writeCampaign(t, home, "before", `{"ev":"done","unit":"a"}`+"\n", time.Hour)
	writeCampaign(t, home, "still", "", time.Hour)
	writeCampaign(t, home, "during", `{"ev":"done","unit":"a"}`+"\n", 0)
	since := time.Now().Add(-time.Minute)
	for _, tc := range []struct {
		named string
		want  []string
	}{
		{"", []string{"still", "during"}},
		{"before", []string{"still", "during", "before"}},
	} {
		s := &homeSource{home: home, since: since, named: tc.named}
		snap, _ := s.Snapshot(t.Context())
		var got []string
		for _, c := range snap.Cells {
			got = append(got, c.ID)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("named %q: cells %v, want %v", tc.named, got, tc.want)
		}
		if snap.Title != "This session" || !strings.HasPrefix(snap.Home.Since, "since ") || snap.Home.Facts[0] != counted(len(tc.want), "campaign") {
			t.Errorf("named %q: title %q, %q, facts %q", tc.named, snap.Title, snap.Home.Since, snap.Home.Facts)
		}
	}
}

// The command in a grid's left pane says on the pane whether Claude is
// there: up while it runs, gone once it has exited and the shell has the
// pane. It reaches tmux by its path, so a pane whose PATH lacks tmux still
// says so. A stand-in that exits plays claude.
func TestConsoleCmdSaysWhenClaudeHasGone(t *testing.T) {
	c := gridServer(t)
	dir := t.TempDir()
	stop := filepath.Join(dir, "stop")
	claude := filepath.Join(dir, "claude")
	script := "#!/bin/sh\nwhile [ ! -e " + tools.Quote(stop) + " ]; do sleep 0.05; done\n"
	if err := os.WriteFile(claude, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", "/bin/sh")
	f := &lattice.Lattice{T: c, Profiles: map[string]tools.Profile{"claude": {Command: claude}}}
	g := gridInst{gridFirst}
	// tmux hands a new pane the PATH of the client that made it, so the
	// pane drops it first: where tmux lives outside /usr/bin and /bin, the
	// command has only the path lattice gave it.
	if err := openGrid(c, g, "export PATH=/usr/bin:/bin; "+consoleCmd(f), "cat", dir, gridOpen{}); err != nil {
		t.Fatal(err)
	}
	console, _ := gridPanes(c, g)
	if console == "" {
		t.Fatal("no console pane")
	}
	record := func(want string) {
		t.Helper()
		var got string
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if got = c.PaneOption(console, supervisor.GridClaudeOption); got == want {
				return
			}
		}
		t.Fatalf("the pane says %q, want %q", got, want)
	}
	record(supervisor.GridClaudeUp)
	if err := os.WriteFile(stop, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	record(supervisor.GridClaudeGone)
	if dead, _ := c.Run("display-message", "-p", "-t", console, "#{pane_dead}"); dead != "0" {
		t.Errorf("the pane did not go on to the shell: pane_dead=%q", dead)
	}
}

// A grid pane's title on its border ends in "…" where the pane is too
// narrow for it, never cut by the border's edge.
func TestGridPaneTitleEndsInAnEllipsis(t *testing.T) {
	c := gridServer(t)
	const title = "this session: local agents and campaigns"
	for _, tc := range []struct {
		w    int
		want string
	}{
		{80, title},
		{32, "this session:…"},
	} {
		s := fmt.Sprint("fit", tc.w)
		if _, err := c.Run("new-session", "-d", "-s", s, "-x", fmt.Sprint(tc.w), "-y", "10"); err != nil {
			t.Fatal(err)
		}
		c.Run("set-option", "-p", "-t", s, gridNameOpt, "dashboard")
		c.Run("set-option", "-p", "-t", s, gridTitleOpt, title)
		if got, _ := c.Run("display-message", "-p", "-t", s, gridTitleFit); strings.TrimSpace(got) != tc.want {
			t.Errorf("at %d columns the title is %q, want %q", tc.w, got, tc.want)
		}
	}
}
