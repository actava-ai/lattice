// Package tmux is a thin adapter over the tmux CLI, bound to one socket (-L).
package tmux

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/sysx"
)

// Client runs tmux commands against one server socket.
type Client struct {
	Socket string // name passed to -L
	Config string // optional -f file (tests use /dev/null)
	// OnRun, when set, is told about every command before it runs (tests
	// count tmux execs with it).
	OnRun func(args []string)
	// Timeout bounds one command; 0 is DefaultTimeout. Commands that wait
	// on the user (Interactive) are never bounded.
	Timeout time.Duration
}

// DefaultTimeout bounds a tmux command. tmux answers in milliseconds; one
// that has not after this is hung (a wedged server, a stopped client), and
// without a bound it would stall the watcher's refresh, wakes and reaping
// for good.
const DefaultTimeout = 10 * time.Second

// Interactive reports whether a tmux command waits on the user: a popup,
// menu or prompt stays open until they close it.
func Interactive(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "display-popup", "popup", "display-menu", "menu", "confirm-before", "confirm", "command-prompt":
		return true
	}
	return false
}

func (c *Client) timeout(args []string) time.Duration {
	if Interactive(args) {
		return 0
	}
	if c.Timeout > 0 {
		return c.Timeout
	}
	return DefaultTimeout
}

// New returns a client for the given socket name.
func New(socket string) *Client { return &Client{Socket: socket} }

// base starts with -u: without a UTF-8 locale the client prints tabs in -F
// output as '_', which breaks every tab-separated parse. -u, unlike
// LC_ALL=C.UTF-8, doesn't leak into the panes' environment.
func (c *Client) base() []string {
	a := []string{"-u", "-L", c.Socket}
	if c.Config != "" {
		a = append(a, "-f", c.Config)
	}
	return a
}

// Run executes tmux with args and returns trimmed stdout. Errors are logged.
func (c *Client) Run(args ...string) (string, error) {
	return c.RunInput("", args...)
}

// ErrTmpdirGone is returned instead of running tmux when TMUX_TMPDIR is set
// but no longer exists. tmux then silently falls back to /tmp/tmux-UID, so a
// leaked test process whose sandbox was cleaned up reached the user's real
// `lattice` server and unset its badge every poll, which blinked it.
var ErrTmpdirGone = fmt.Errorf("TMUX_TMPDIR is gone; refusing to fall back to the default tmux socket dir")

func tmpdirGone() bool {
	d := os.Getenv("TMUX_TMPDIR")
	if d == "" {
		return false
	}
	st, err := os.Stat(d)
	return err != nil || !st.IsDir()
}

// RunInput is Run with stdin.
func (c *Client) RunInput(stdin string, args ...string) (string, error) {
	return c.run(stdin, noServerText, args)
}

// ask is Run for a question whose "no" is an answer, not a failure: tmux
// saying a session or window does not exist is not logged. A watcher asking
// every second whether the lattice session is up, in grid mode where it never
// is, filled the log with those lines and pushed out days of real ones.
// Timeouts and every other error are logged as Run logs them.
func (c *Client) ask(args ...string) (string, error) {
	return c.run("", absentText, args)
}

// RefreshStatus redraws the status line of every attached client. With no
// client attached, as with a grid nobody has open, tmux answers "no current
// client": there is nothing to redraw, so that is not logged.
func (c *Client) RefreshStatus() {
	quiet := func(stderr string) bool {
		return noServerText(stderr) || strings.Contains(stderr, "no current client")
	}
	_, _ = c.run("", quiet, []string{"refresh-client", "-S"}) // best effort: the next status interval redraws it
}

// run executes tmux; quiet says which stderr is an expected answer that is
// not logged.
func (c *Client) run(stdin string, quiet func(stderr string) bool, args []string) (string, error) {
	if tmpdirGone() {
		return "", ErrTmpdirGone
	}
	if c.OnRun != nil {
		c.OnRun(args)
	}
	if Headless {
		return c.headlessRun(args)
	}
	ctx := context.Background()
	if d := c.timeout(args); d > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, "tmux", append(c.base(), args...)...)
	cmd.WaitDelay = time.Second
	// A tmux server started from an agent's pane would hand that agent's
	// owner tag to every pane it opens later.
	cmd.Env = sysx.DropOwner(nil)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		err = fmt.Errorf("tmux %s: timed out after %v", strings.Join(args, " "), c.timeout(args))
		logx.For("tmux").Error("command timed out", "socket", c.Socket, "err", err)
		return strings.TrimRight(out.String(), "\n"), err
	}
	if err != nil {
		err = fmt.Errorf("tmux %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
		if !quiet(errb.String()) {
			logx.For("tmux").Warn("command failed", "socket", c.Socket, "err", err)
		}
	}
	return strings.TrimRight(out.String(), "\n"), err
}

// noServerText reports whether tmux's message says plainly that no server
// is running on the socket. A server that is there but refuses us (a
// permission error) is a real failure and is logged.
func noServerText(s string) bool {
	return strings.Contains(s, "no server running") ||
		strings.Contains(s, "error connecting") && (strings.Contains(s, "No such file or directory") || strings.Contains(s, "Connection refused"))
}

// absentText is noServerText, or tmux answering that the session or window
// asked about does not exist.
func absentText(s string) bool {
	return noServerText(s) || strings.Contains(s, "can't find session") || strings.Contains(s, "can't find window")
}

// NoServer reports whether err says plainly that no server is running on
// the socket, as opposed to one that did not answer (a timeout under load,
// a permission error).
func NoServer(err error) bool {
	return err != nil && noServerText(err.Error())
}

// Running reports whether the server is up.
func (c *Client) Running() bool {
	_, err := c.Run("list-sessions")
	return err == nil
}

// HasSession reports whether a session exists.
func (c *Client) HasSession(name string) bool {
	_, err := c.ask("has-session", "-t", "="+name)
	return err == nil
}

// KillServer stops this socket's server. Throwaway test sockets are removed too.
func (c *Client) KillServer() error {
	path := c.SocketPath()
	if path == "" {
		dir := os.Getenv("TMUX_TMPDIR")
		if dir == "" {
			dir = "/tmp"
		}
		path = fmt.Sprintf("%s/tmux-%d/%s", dir, os.Getuid(), c.Socket)
	}
	_, err := c.Run("kill-server")
	if strings.HasPrefix(c.Socket, "lattice-test-") && strings.HasSuffix(path, "/"+c.Socket) {
		os.Remove(path)
	}
	return err
}

// SocketPath returns the server socket path.
func (c *Client) SocketPath() string {
	s, _ := c.Run("display-message", "-p", "#{socket_path}")
	return s
}
