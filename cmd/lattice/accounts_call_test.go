//go:build unix

package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/sysx"
	"github.com/actava-ai/lattice/internal/tools"
)

// fakeTool is a stand-in for claude and codex: no test runs the real ones.
// With FAKE_MODE=hang it leaves a child that holds its output open and
// waits; with escape, a child that also leaves its process group, so
// ending the group does not end it (TestHelperHoldOutput); otherwise it
// prints a stream with a quota event and a reply. It writes where it ran,
// and the child's pid, under FAKE_OUT.
const fakeTool = `#!/bin/sh
pwd > "$FAKE_OUT/cwd"
case "$FAKE_MODE" in
hang)
  sleep 300 &
  echo $! > "$FAKE_OUT/child"
  wait ;;
escape)
  LATTICE_TEST_HOLD="$FAKE_OUT" "$FAKE_HELPER" -test.run='^TestHelperHoldOutput$' &
  wait ;;
esac
echo '{"type":"rate_limit_event","rate_limit_info":{"unifiedWindows":{"seven_day":{"utilization":0.07,"resetsAt":4102444800,"status":"allowed"}}}}'
echo '{"type":"result","subtype":"success","is_error":false,"result":"OK","num_turns":1}'
`

// TestHelperHoldOutput is not a test of its own: the fake tool starts
// this test binary with LATTICE_TEST_HOLD set, as a child that leaves its
// process group (a new session) and keeps the output it inherited open
// until it is told to end. Only a bound on the wait for that output lets
// the caller return.
func TestHelperHoldOutput(t *testing.T) {
	out := os.Getenv("LATTICE_TEST_HOLD")
	if out == "" {
		return
	}
	if _, err := syscall.Setsid(); err != nil {
		t.Fatalf("leave the process group: %v", err)
	}
	if err := os.WriteFile(filepath.Join(out, "child"), []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		t.Fatal(err)
	}
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGTERM)
	<-ch
}

// fakeTools puts the fake where lattice finds claude (its claude profile)
// and codex (PATH), in a temporary lattice home, and returns that home and
// the folder the fake writes to.
func fakeTools(t *testing.T, mode string) (home, out string) {
	t.Helper()
	home, out = codexImportEnv(t), t.TempDir()
	bin := t.TempDir()
	for _, name := range []string{"claude", "codex"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(fakeTool), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(tools.Path(home), []byte("[claude]\ncommand = \""+filepath.Join(bin, "claude")+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_HELPER", self)
	t.Setenv("FAKE_OUT", out)
	t.Setenv("FAKE_MODE", mode)
	return home, out
}

// childOf is the pid the hanging fake left under out, once it wrote it.
func childOf(t *testing.T, out string) int {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if b, err := os.ReadFile(filepath.Join(out, "child")); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
				return pid
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the fake tool never started its child")
		}
	}
}

// gone waits for pid to end; false when it still runs after a while.
func gone(pid int) bool {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if errors.Is(sysx.Kill(pid, 0), syscall.ESRCH) {
			return true
		}
	}
	return false
}

// An account's call that is cut off ends with everything it started, and
// returns: a child of claude or codex that still holds the call's output
// keeps neither the caller waiting nor itself running. Without that the
// accounts page would say "reading…" for good and ignore r. A child in
// the call's process group ends with the group; one that left the group
// lives on, and only the bound on the wait for its output (callWaitDelay)
// lets the call return. The call runs in the temporary folder, so no
// project's settings have a say in it.
func TestAccountCallCutOffEndsItsChildren(t *testing.T) {
	calls := map[string]func(ctx context.Context, home string) error{
		"claude": func(ctx context.Context, _ string) error {
			_, _, err := askHaiku(ctx, time.Minute, nil)
			return err
		},
		"codex": func(ctx context.Context, home string) error {
			a := accounts.Account{Name: "okey", Kind: accounts.OpenAIKey, Added: time.Now()}
			if err := accounts.Add(home, a, "sk-fake"); err != nil {
				return err
			}
			_, _, err := tryCodexAccount(ctx, a)
			return err
		},
	}
	for _, tc := range []struct {
		mode    string
		outlive bool // the child is out of the group: ending the group leaves it
	}{{"hang", false}, {"escape", true}} {
		for name, call := range calls {
			home, out := fakeTools(t, tc.mode)
			ctx, cut := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { done <- call(ctx, home) }()
			pid := childOf(t, out)
			t.Cleanup(func() { _ = sysx.Kill(pid, syscall.SIGKILL) }) // whatever the call left running
			cut()                                                     // the call is cut off while its child holds its output
			select {
			case err := <-done:
				if err == nil {
					t.Errorf("%s, %s: a call cut off is no error", name, tc.mode)
				}
			case <-time.After(callWaitDelay + 10*time.Second):
				t.Fatalf("%s, %s: the call did not return after it was cut off: a child holds its output", name, tc.mode)
			}
			switch alive := sysx.Kill(pid, 0) == nil; {
			case tc.outlive && !alive:
				t.Errorf("%s: the child that left the group is gone, so the group's end, not the wait's bound, let the call return", name)
			case tc.outlive:
				if err := sysx.Kill(pid, syscall.SIGKILL); err != nil || !gone(pid) {
					t.Errorf("%s: the helper %d did not end: %v", name, pid, err)
				}
			case !gone(pid):
				t.Errorf("%s: the call's child %d still runs after the call was cut off", name, pid)
			}
			cwd, _ := os.ReadFile(filepath.Join(out, "cwd"))
			got, _ := filepath.EvalSymlinks(strings.TrimSpace(string(cwd)))
			want, _ := filepath.EvalSymlinks(os.TempDir())
			if got != want {
				t.Errorf("%s: the call ran in %s, want the temporary folder %s", name, got, want)
			}
		}
	}
}

// Signing an account in through setup makes one call under it to see it
// works; what that call said of the quota is kept, so the new account
// does not say "quota not read yet" right after a call was spent.
func TestNewAccountKeepsItsSignInReading(t *testing.T) {
	home, _ := fakeTools(t, "reply")
	line, err := tryNewAccount(t.Context(), "work", "sk-ant-oat01-fake", false)
	if err != nil || line != "OK" {
		t.Fatalf("tryNewAccount: %q, %v", line, err)
	}
	es, err := accounts.Entries(home, accounts.Usage{}, nil, time.Now())
	if err != nil || len(es) != 1 || es[0].Name != "work" {
		t.Fatalf("accounts %+v, %v", es, err)
	}
	q := es[0].Quota
	if !q.Read() || len(q.Windows) != 1 || q.Windows[0].Name != accounts.Week || q.Windows[0].Used != 0.07 || q.From != "a check" {
		t.Fatalf("the new account's quota: %+v, want the week at 7%% from its sign-in call", q)
	}
	if text := strings.Join(accounts.ListLines(es, time.Now()), "\n"); strings.Contains(text, "not read yet") || !strings.Contains(text, "week: 7% used") {
		t.Errorf("ls after signing in:\n%s", text)
	}
}

// A read the grid gave up on (it is closing) is no failure of the
// account: the record keeps no "the last read failed: signal: killed".
func TestACancelledReadNotesNoFailure(t *testing.T) {
	home := quotaHome(t, "sub")
	sub := accounts.Account{Name: "sub", Kind: accounts.OAuth}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := checkAccount(ctx, home, sub, func(context.Context, accounts.Account) (string, *accounts.Reading, error) {
		return "", nil, errors.New("signal: killed")
	}); err == nil {
		t.Fatal("a cancelled call is no error")
	}
	if q, err := accounts.LoadQuota(home); err != nil || len(q) != 0 {
		t.Errorf("after a cancelled read the record is %+v (%v), want none", q, err)
	}
}
