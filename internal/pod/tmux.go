package pod

import (
	"context"
	"fmt"
	"os/exec"
	"slices"
	"strings"
)

// Launcher runs a pod's agents: tmux in a sandbox, where an interactive
// agent needs a screen; plain processes on the laptop (Procs), where every
// agent is a headless unit and lattice's own tmux server is not to be used.
type Launcher interface {
	// Boot readies the launcher before the first agent.
	Boot(ctx context.Context) error
	// Start runs argv as agent name, in dir, with env.
	Start(ctx context.Context, name, dir string, env map[string]string, argv []string) error
	// List is every agent's liveness, in one call.
	List(ctx context.Context) (map[string]PaneState, error)
	// Read is an agent's screen (or the tail of its output).
	Read(ctx context.Context, name string) (Pane, error)
	// Paste types text into an agent, then Enter.
	Paste(ctx context.Context, name, text string) error
	// Kill ends an agent and releases what it holds; gone already is fine.
	Kill(ctx context.Context, name string)
}

// Tmux runs tmux against the pod's socket, as the agent user when Run
// is set (the pod is root inside a sandbox; tests run as themselves).
type Tmux struct {
	Socket string
	// As makes cmd run as the agent user; nil runs it as this process.
	As func(cmd *exec.Cmd)
}

func (t Tmux) cmd(ctx context.Context, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, "tmux", append([]string{"-S", t.Socket, "-f", "/dev/null"}, args...)...)
	if t.As != nil {
		t.As(c)
	}
	return c
}

// Run runs one tmux command and returns its trimmed output.
func (t Tmux) Run(ctx context.Context, args ...string) (string, error) {
	out, err := t.cmd(ctx, args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("tmux %s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return strings.TrimRight(string(out), "\n"), nil
}

// Boot starts the server with a keeper session, so it outlives agents
// that exit, and keeps dead panes so their exit status can be read.
func (t Tmux) Boot(ctx context.Context) error {
	_, err := t.Run(ctx, "new-session", "-d", "-s", "_pod", "sleep", "infinity", ";",
		"set-option", "-g", "remain-on-exit", "on", ";",
		"set-option", "-g", "history-limit", "5000")
	return err
}

// Start runs argv in a new session named name, in dir, with env.
func (t Tmux) Start(ctx context.Context, name, dir string, env map[string]string, argv []string) error {
	args := []string{"new-session", "-d", "-s", name, "-x", "200", "-y", "50", "-c", dir}
	for k, v := range env {
		args = append(args, "-e", k+"="+v)
	}
	_, err := t.Run(ctx, append(args, argv...)...)
	return err
}

// PaneState is one session's liveness, from one list-panes per tick, and
// the process it runs, whose tree the memory gauge adds up.
type PaneState struct {
	Dead bool
	Exit int
	Pid  int
	// NoStatus marks a dead pane whose exit status tmux has not read yet:
	// it sees the pty close before it reaps the child, and in between
	// pane_dead is 1 with an empty status and no signal.
	NoStatus bool
}

// List is every session's first pane: dead or not, and its exit status.
// One tmux call however many agents the pod runs.
func (t Tmux) List(ctx context.Context) (map[string]PaneState, error) {
	// "|" separates the fields: names never hold one, and tmux 3.3
	// rewrites a tab in -F output.
	out, err := t.Run(ctx, "list-panes", "-a", "-F", "#{session_name}|#{pane_index}|#{pane_dead}|#{pane_dead_status}|#{pane_dead_signal}|#{pane_pid}")
	if err != nil {
		return nil, err
	}
	return parseList(out), nil
}

// parseList reads List's rows. A pane killed by a signal exits -1, as
// Procs reports it, so it counts as failed rather than done.
func parseList(out string) map[string]PaneState {
	res := map[string]PaneState{}
	for line := range strings.SplitSeq(out, "\n") {
		f := strings.Split(line, "|")
		if len(f) != 6 || f[1] != "0" {
			continue
		}
		ps := PaneState{Dead: f[2] == "1"}
		switch {
		case !ps.Dead:
		case f[3] != "":
			_, _ = fmt.Sscan(f[3], &ps.Exit)
		case f[4] != "":
			ps.Exit = -1
		default:
			ps.Exit, ps.NoStatus = -1, true
		}
		_, _ = fmt.Sscan(f[5], &ps.Pid)
		res[f[0]] = ps
	}
	return res
}

// Pane is what the pod reads off an agent's screen each tick.
type Pane struct {
	Text string
	Dead bool
	Exit int
}

// Read captures the agent's screen and whether its command has exited.
func (t Tmux) Read(ctx context.Context, name string) (Pane, error) {
	target := "=" + name + ":"
	st, err := t.Run(ctx, "display-message", "-p", "-t", target, "#{pane_dead} #{pane_dead_status}")
	if err != nil {
		return Pane{}, err
	}
	text, err := t.Run(ctx, "capture-pane", "-p", "-J", "-t", target)
	if err != nil {
		return Pane{}, err
	}
	p := Pane{Text: text}
	dead, code, _ := strings.Cut(st, " ")
	if dead == "1" {
		p.Dead = true
		_, _ = fmt.Sscan(code, &p.Exit) // an empty status (killed by a signal) reads as 0 here; Dead still holds
	}
	return p, nil
}

// Paste types text into the agent as one bracketed paste, then Enter.
func (t Tmux) Paste(ctx context.Context, name, text string) error {
	target := "=" + name + ":"
	if _, err := t.Run(ctx, "set-buffer", "-b", "lattice-pod", "--", text); err != nil {
		return err
	}
	if _, err := t.Run(ctx, "paste-buffer", "-p", "-d", "-b", "lattice-pod", "-t", target); err != nil {
		return err
	}
	_, err := t.Run(ctx, "send-keys", "-t", target, "Enter")
	return err
}

// Kill closes an agent's session, so its memory comes back.
func (t Tmux) Kill(ctx context.Context, name string) {
	_, _ = t.Run(ctx, "kill-session", "-t", "="+name) // already gone is fine
}

// lastOutput is the last line an exited command printed: tmux's "Pane is
// dead" note is not output.
func lastOutput(text string) string {
	lines := strings.Split(text, "\n")
	for _, l := range slices.Backward(lines) {
		s := strings.TrimSpace(l)
		if s != "" && !strings.HasPrefix(s, "Pane is dead") {
			return s
		}
	}
	return ""
}

// LastLine is the last non-empty line of a screen.
func LastLine(text string) string {
	for _, l := range slices.Backward(strings.Split(text, "\n")) {
		if s := strings.TrimSpace(l); s != "" {
			return s
		}
	}
	return ""
}
