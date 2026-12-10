package lattice

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/supervisor"
)

// consoleScript stands in for what a grid's left pane shows. "claude" draws
// Claude Code's prompt box (a rule, the ❯ row, a rule, the mode footer) with
// the cursor in the box, takes a line on Enter and draws the box again
// empty; "insert" and "visual" are that box with vim mode's line under it;
// "stale" is the box left on screen above a shell prompt; "chevron" and
// "dollar" are the shell Claude leaves behind when it quits. Every line the
// pane is handed with Enter is appended to $2.
//
// These screens are written by hand, not captured from Claude Code. The
// box and its footer follow the captures in internal/status/testdata/claude;
// what a quit Claude leaves on screen ("stale", the shells) and where vim
// mode writes "-- INSERT --" are what we expect, not what was recorded.
const consoleScript = `rule=────────────────────────────────────────
foot='  ⏵⏵ bypass permissions on (shift+tab to cycle)'
while :; do
  case "$1" in
  claude) printf '\033[2J\033[H%s\n❯ \n%s\n%s\033[2;3H' "$rule" "$rule" "$foot" ;;
  insert) printf '\033[2J\033[H%s\n❯ \n%s\n  -- INSERT --\n%s\033[2;3H' "$rule" "$rule" "$foot" ;;
  visual) printf '\033[2J\033[H%s\n❯ \n%s\n  -- VISUAL --\n%s\033[2;3H' "$rule" "$rule" "$foot" ;;
  stale) printf '\033[2J\033[H%s\n❯ \n%s\n%s\nuser@host ~ %% ' "$rule" "$rule" "$foot" ;;
  chevron) printf '\033[2J\033[H~/repo\n❯ ' ;;
  dollar) printf '\033[2J\033[Huser@host:~$ ' ;;
  esac
  IFS= read -r l || exit 0
  printf '%s\n' "$l" >> "$2"
done
`

// claudeUp, claudeGone and noRecord are what a grid pane's own command has
// recorded about Claude: running, exited to the shell, or nothing at all (a
// grid started by a lattice from before the record).
const (
	claudeUp   = supervisor.GridClaudeUp
	claudeGone = supervisor.GridClaudeGone
	noRecord   = ""
)

// gridConsole is the left pane of one grid in a test.
type gridConsole struct {
	pane string
	out  string // the lines the pane was handed with Enter
}

func (c gridConsole) taken(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(c.out)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var out []string
	for l := range strings.SplitSeq(string(b), "\n") {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

// until polls ok for up to 5 s.
func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// openConsole starts the grid session's left pane showing kind and marks it
// as `lattice grid` does, with record as its command would have left it. It
// returns once the pane has drawn its prompt.
func openConsole(t *testing.T, f *Lattice, session, kind, record string) gridConsole {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "console.sh")
	if err := os.WriteFile(script, []byte(consoleScript), 0o644); err != nil {
		t.Fatal(err)
	}
	c := gridConsole{out: filepath.Join(dir, "taken")}
	pane, err := f.T.Spawn(session, "grid", dir, nil, "sh "+script+" "+kind+" "+c.out)
	if err != nil {
		t.Fatal(err)
	}
	c.pane = pane
	for k, v := range map[string]string{"@role": supervisor.GridRole, supervisor.GridPaneOption: supervisor.GridConsole} {
		if err := f.T.SetPaneOption(pane, k, v); err != nil {
			t.Fatal(err)
		}
	}
	if record != noRecord {
		if err := f.T.SetPaneOption(pane, supervisor.GridClaudeOption, record); err != nil {
			t.Fatal(err)
		}
	}
	prompt := map[string]string{"insert": "bypass permissions", "visual": "bypass permissions", "claude": "bypass permissions", "stale": "user@host ~ %", "chevron": "❯", "dollar": "$"}[kind]
	until(t, "the "+kind+" pane to draw", func() bool {
		text, _ := f.T.Capture(pane, 0)
		return strings.Contains(text, prompt)
	})
	return c
}

// fastGuard shortens the Enter guard's waits for one test.
func fastGuard(t *testing.T) {
	t.Helper()
	g, p := GuardWait, SubmitPause
	GuardWait, SubmitPause = 400*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { GuardWait, SubmitPause = g, p })
}

// attachClient attaches a control-mode client to session, which tmux counts
// as a key press now (client_activity).
func attachClient(t *testing.T, f *Lattice, session string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "tmux", "-L", f.T.Socket, "-f", "/dev/null", "-C", "attach-session", "-t", session)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = in.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	until(t, "the client to attach", func() bool {
		out, _ := f.T.Run("list-clients", "-F", "#{client_activity}")
		return strings.TrimSpace(out) != ""
	})
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
