package tmux

import (
	"bytes"
	"strings"
	"sync"
	"testing"

	"github.com/actava-ai/lattice/internal/logx"
)

// lockedBuf is a log sink safe for the goroutines of the code under test.
type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// Asking whether a session or window is up is not a failure when it is not:
// in grid mode the watcher asks about the lattice session every second.
// A command that fails for real is still logged.
func TestAbsentIsNotLogged(t *testing.T) {
	if Headless {
		t.Skip("needs tmux")
	}
	c := testClient(t)
	if _, err := c.Spawn("lattice-grid", "grid", "", nil, "cat"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		call func() error
		warn bool
	}{
		{"has-session of a session that is not up", func() error {
			if c.HasSession("lattice") {
				t.Error("HasSession(lattice) with only lattice-grid up")
			}
			return nil
		}, false},
		{"panes of a session that is not up", func() error {
			ps, err := c.PanesOf("lattice:main")
			if len(ps) != 0 {
				t.Errorf("PanesOf(lattice:main) = %v, want none: lattice-grid is not lattice", ps)
			}
			return err
		}, false},
		{"panes of a session that is up", func() error {
			ps, err := c.PanesOf("lattice-grid:grid")
			if len(ps) != 1 {
				t.Errorf("PanesOf(lattice-grid:grid) = %v, want its pane", ps)
			}
			return err
		}, false},
		{"a status redraw with no client attached", func() error {
			c.RefreshStatus()
			return nil
		}, false},
		{"a command that fails", func() error {
			_, err := c.Run("send-keys", "-t", "%999", "x")
			if err == nil {
				t.Error("send-keys to a missing pane did not fail")
			}
			return nil
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var log lockedBuf
			restore := logx.Capture(&log)
			defer restore()
			if err := tc.call(); err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(log.String(), "level=WARN"); got != tc.warn {
				t.Errorf("warned %v, want %v; log:\n%s", got, tc.warn, log.String())
			}
		})
	}
}

// Only a server that is plainly not there is quiet; one that refuses us is
// a failure worth a line.
func TestNoServerText(t *testing.T) {
	for _, tc := range []struct {
		stderr       string
		none, absent bool
	}{
		{"no server running on /tmp/tmux-1/lattice", true, true},
		{"error connecting to /tmp/tmux-1/lattice (No such file or directory)", true, true},
		{"error connecting to /tmp/tmux-1/lattice (Connection refused)", true, true},
		{"error connecting to /tmp/tmux-1/lattice (Permission denied)", false, false},
		{"can't find session: lattice", false, true},
		{"can't find window: main", false, true},
		{"can't find pane: %9", false, false},
	} {
		if got := noServerText(tc.stderr); got != tc.none {
			t.Errorf("noServerText(%q) = %v", tc.stderr, got)
		}
		if got := absentText(tc.stderr); got != tc.absent {
			t.Errorf("absentText(%q) = %v", tc.stderr, got)
		}
	}
}
