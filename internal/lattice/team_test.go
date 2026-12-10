package lattice

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/theme"
	"github.com/actava-ai/lattice/internal/tmux"
)

func TestTeamTagsSendClose(t *testing.T) {
	home := t.TempDir()
	t.Setenv("LATTICE_CONFIG", filepath.Join(home, "no-config.toml"))
	tc := &tmux.Client{Socket: fmt.Sprintf("lattice-test-%d", rand.Int63()), Config: "/dev/null"}
	t.Cleanup(func() { tc.KillServer() })
	os.WriteFile(filepath.Join(home, "tools.toml"), []byte(`[yn]
command = "sh"
args = ["-c", "printf 'Approve? [y/n] '; cat"]
patterns = "fake"
`), 0o644)
	f, err := New(tc, home, "/nonexistent")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"a1", "a2", "a3"} {
		if _, err := f.Spawn(n, "yn", home, ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.Teams.Add("alpha", "a1", "a2", "ghost"); err != nil {
		t.Fatal(err)
	}
	tags := func(agent string) string {
		p, _ := f.Pane(agent)
		out, _ := tc.Run("display-message", "-p", "-t", p, "#{@lattice_team}|#{@lattice_team_color}")
		return out
	}
	f.Refresh()
	for _, n := range []string{"a1", "a2"} {
		if got := tags(n); got != "alpha|"+theme.TeamHex("purple") {
			t.Errorf("%s tags %q", n, got)
		}
	}
	if got := tags("a3"); got != "|" {
		t.Errorf("a3 tags %q", got)
	}
	ps, _ := tc.ListPanes("")
	for _, p := range ps {
		if p.Agent == "a1" && (p.Team != "alpha" || p.TeamColor != theme.TeamHex("purple")) {
			t.Errorf("PaneInfo %+v", p)
		}
	}

	rs, err := f.TeamSend("alpha", "hello team", true)
	if err != nil {
		t.Fatal(err)
	}
	if got := FormatResults("sent", rs); got != "sent: a1, a2; skipped: ghost (not running)" {
		t.Errorf("send results %q", got)
	}
	for _, n := range []string{"a1", "a2"} {
		var out string
		for i := 0; i < 30 && !strings.Contains(out, "hello team"); i++ {
			time.Sleep(100 * time.Millisecond)
			out, _ = f.Peek(n, 0)
		}
		if !strings.Contains(out, "hello team") {
			t.Errorf("%s never got the text: %q", n, out)
		}
	}
	if out, _ := f.Peek("a3", 0); strings.Contains(out, "hello team") {
		t.Error("a3 is not in the team but got the text")
	}

	f.Teams.Remove("alpha", "a2")
	f.Refresh()
	if got := tags("a2"); got != "|" {
		t.Errorf("a2 tags after remove %q", got)
	}

	if err := f.Close("a1"); err != nil {
		t.Fatal(err)
	}
	if tm, _ := f.Teams.Of("a1"); tm != "" {
		t.Errorf("close left a1 in %q", tm)
	}

	f.Teams.Add("beta", "a2", "a3")
	rs, err = f.TeamClose("beta")
	if err != nil || FormatResults("closed", rs) != "closed: a2, a3" {
		t.Fatalf("team close %v %v", rs, err)
	}
	if len(f.Store.Load().Agents) != 0 {
		t.Error("team close left agents")
	}
	if _, err := f.Teams.Members("beta"); err != nil {
		t.Error("team close removed the team")
	}
}
