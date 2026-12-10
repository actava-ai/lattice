package lattice

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/board"
	"github.com/actava-ai/lattice/internal/mail"
	"github.com/actava-ai/lattice/internal/testenv"
	"github.com/actava-ai/lattice/internal/tmux"
)

// stuckLattice spawns one agent whose pane prints a working screen and then
// goes quiet for good, with the given [defaults] config on top of
// playbook = false, and returns once that screen is drawn. It also returns
// the keys pressed so far, read under the lock the lattice's own goroutines
// append under.
func stuckLattice(t *testing.T, cfg string) (*Lattice, func() []string) {
	t.Helper()
	home := t.TempDir()
	path := filepath.Join(home, "config.toml")
	if err := os.WriteFile(path, []byte("[defaults]\nplaybook = false\nworktree = false\n"+cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LATTICE_CONFIG", path)
	os.WriteFile(filepath.Join(home, "tools.toml"), []byte(`[frozen]
command = "sh"
args = ["-c", "printf '● Task: x\n⠹ working · 3s · (esc to interrupt)\n'; sleep 600"]
patterns = "fake"
`), 0o644)
	tc := &tmux.Client{Socket: fmt.Sprintf("lattice-test-%d", rand.Int63()), Config: "/dev/null"}
	t.Cleanup(func() { tc.KillServer() })
	f, err := New(tc, home, "/nonexistent")
	if err != nil {
		t.Fatal(err)
	}
	// Only the overview reports stuck episodes; the
	// MCP server and `lattice ls` drain the queue too, so the flag that says
	// "this is the overview" is Housekeeping.
	f.DrainQueue, f.Housekeeping = true, true
	var mu sync.Mutex
	var keyed []string
	f.PressKeys = func(pane string, keys ...string) error {
		mu.Lock()
		defer mu.Unlock()
		keyed = append(keyed, strings.Join(keys, " "))
		return nil
	}
	f.SupPane = func() AdmiralView { return AdmiralView{} } // never idle: no typing
	if _, err := f.Spawn("a1", "frozen", home, ""); err != nil {
		t.Fatal(err)
	}
	// On a loaded CI runner the shell can take longer than stuck_after to
	// draw. A blank pane that long is stuck too, and the frozen screen
	// arriving afterwards is a change that opens a second episode, so the
	// tests start refreshing only once the screen they mean is on the pane.
	testenv.Eventually(t, 15*time.Second, "a1's frozen screen", func() bool {
		p := f.paneOf("a1")
		if p == "" {
			return false
		}
		out, _ := f.T.Capture(p, 0)
		return strings.Contains(out, "esc to interrupt")
	})
	return f, func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(keyed) }
}

// refreshUntilStuck refreshes until a1 is stuck, then a few more times
// inside the same episode.
func refreshUntilStuck(t *testing.T, f *Lattice) {
	t.Helper()
	testenv.Eventually(t, 15*time.Second, "a1 to go stuck", func() bool {
		as, err := f.Refresh()
		if err != nil {
			t.Fatal(err)
		}
		return len(as) == 1 && as[0].Status == "stuck"
	})
	for range 5 {
		if _, err := f.Refresh(); err != nil {
			t.Fatal(err)
		}
	}
}

// stuckClaims counts the stuck episodes Refresh claimed. The claim is
// logged under the board lock, so unlike the report, which a goroutine
// files afterwards, the count is final when Refresh returns.
func stuckClaims(t *testing.T, f *Lattice) int {
	t.Helper()
	es, err := f.Store.ReadEvents(time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range es {
		if e.Kind == board.KindStuckWake {
			n++
		}
	}
	return n
}

func stuckReports(t *testing.T, f *Lattice) []mail.Msg {
	t.Helper()
	var out []mail.Msg
	for _, m := range f.Mail().Peek(mail.Admiral) {
		if m.Kind == mail.KindReport && strings.Contains(m.Text, "stuck:") {
			out = append(out, m)
		}
	}
	return out
}

// A frozen working pane goes stuck, the admiral is told exactly once however
// many refreshes the episode spans, and nothing is paused or killed.
func TestRefreshStuckReportsOnceAndDoesNotPause(t *testing.T) {
	f, keyed := stuckLattice(t, "stuck_after = \"300ms\"\n")
	refreshUntilStuck(t, f)
	// The report goroutine queues the wake line last.
	testenv.Eventually(t, 15*time.Second, "the stuck wake line", func() bool {
		b, _ := os.ReadFile(f.wakePath(mail.Admiral))
		return strings.Contains(string(b), "a1 looks stuck")
	})
	if _, err := f.Refresh(); err != nil {
		t.Fatal(err)
	}

	if n := stuckClaims(t, f); n != 1 {
		t.Fatalf("claimed %d stuck episodes, want 1", n)
	}
	rs := stuckReports(t, f)
	if len(rs) != 1 {
		t.Fatalf("got %d stuck reports, want 1", len(rs))
	}
	if !strings.Contains(rs[0].Text, "no screen change") {
		t.Errorf("report text: %q", rs[0].Text)
	}
	if got := keyed(); len(got) != 0 {
		t.Errorf("stuck must not interrupt by default, keys sent: %v", got)
	}
	a := f.Store.Load().Agents["a1"]
	if !a.Stuck.Stuck() || !a.Stuck.Notified {
		t.Fatalf("board stuck state: %+v", a.Stuck)
	}
	// Not paused, not killed: the pane is still there and still the agent's.
	if ps, _ := f.T.ListPanes(""); len(ps) == 0 {
		t.Error("the agent's pane is gone")
	}
	// The wake line names the agent and says it was not paused.
	b, _ := os.ReadFile(f.wakePath(mail.Admiral))
	if l := string(b); !strings.Contains(l, "Not paused") {
		t.Errorf("wake line: %q", l)
	}
}

// stuck_action = "interrupt" is the opt-in: Escape, once, and still no kill.
func TestRefreshStuckInterruptOptIn(t *testing.T) {
	f, keyed := stuckLattice(t, "stuck_after = \"300ms\"\nstuck_action = \"interrupt\"\n")
	refreshUntilStuck(t, f)
	// The report goroutine presses the key after filing the report.
	testenv.Eventually(t, 15*time.Second, "the Escape", func() bool { return len(keyed()) > 0 })
	if _, err := f.Refresh(); err != nil {
		t.Fatal(err)
	}

	if n := stuckClaims(t, f); n != 1 {
		t.Fatalf("claimed %d stuck episodes, want 1", n)
	}
	if got := keyed(); len(got) != 1 || got[0] != "Escape" {
		t.Fatalf("keys sent: %v, want one Escape", got)
	}
	if rs := stuckReports(t, f); len(rs) != 1 || !strings.Contains(rs[0].Text, "Escape sent") {
		t.Fatalf("reports: %+v", rs)
	}
}

// A one-shot `lattice ls` neither wakes the admiral nor burns the episode's
// one notification, even though it drains the queue: only the
// overview reports.
func TestRefreshStuckOnlyReportsWhenDraining(t *testing.T) {
	f, _ := stuckLattice(t, "stuck_after = \"300ms\"\n")
	f.DrainQueue, f.Housekeeping = true, false
	refreshUntilStuck(t, f)
	if a := f.Store.Load().Agents["a1"]; !a.Stuck.Stuck() {
		t.Fatal("a1 never went stuck")
	} else if a.Stuck.Notified {
		t.Error("a non-draining refresh claimed the notification")
	}
	// Nothing was claimed, so no report goroutine ran.
	if n := stuckClaims(t, f); n != 0 {
		t.Errorf("a non-draining refresh claimed %d stuck episodes", n)
	}
	if rs := stuckReports(t, f); len(rs) != 0 {
		t.Errorf("got %d reports from a non-draining refresh", len(rs))
	}
}

func TestStuckLine(t *testing.T) {
	got := StuckLine("a1", "the same error twice in a row: ✖ Error: build failed.", "none")
	if !strings.Contains(got, "a1 looks stuck: the same error twice in a row: ✖ Error: build failed.") {
		t.Errorf("got %q", got)
	}
	if !strings.Contains(got, "Not paused") || !strings.Contains(got, "lattice_reports") {
		t.Errorf("got %q", got)
	}
	if got := StuckLine("a1", "x", "interrupt"); !strings.Contains(got, "Escape sent") {
		t.Errorf("got %q", got)
	}
	long := StuckLine("a1", strings.Repeat("y", 200), "none")
	if !strings.Contains(long, "…") || len([]rune(long)) > 200 {
		t.Errorf("not capped: %q", long)
	}
}
