package pod

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// scripted is a Launcher whose List answers from a script, one entry a
// call, the last one from then on: what tmux says as a server goes down.
type scripted struct {
	mu    sync.Mutex
	lists []func() (map[string]PaneState, error)
	calls int
	boots int
}

func (s *scripted) Boot(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.boots++
	return nil
}

func (s *scripted) Start(context.Context, string, string, map[string]string, []string) error {
	return nil
}

func (s *scripted) List(context.Context) (map[string]PaneState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := min(s.calls, len(s.lists)-1)
	s.calls++
	return s.lists[i]()
}

func (s *scripted) Read(context.Context, string) (Pane, error)  { return Pane{}, nil }
func (s *scripted) Paste(context.Context, string, string) error { return nil }
func (s *scripted) Kill(context.Context, string)                {}

// A tmux server that is exiting lists no sessions for a moment before it
// stops answering. An agent whose session is missing is judged a step
// later, so the same fault always leaves the same note: the server's when
// the server went, the session's when only the session did.
func TestMissingSessionIsJudgedAStepLater(t *testing.T) {
	alive := func() (map[string]PaneState, error) { return map[string]PaneState{"a": {}}, nil }
	empty := func() (map[string]PaneState, error) { return map[string]PaneState{}, nil }
	gone := func() (map[string]PaneState, error) {
		return nil, errors.New("no server running on /tmp/lattice-test-pod")
	}
	for _, tc := range []struct {
		name  string
		lists []func() (map[string]PaneState, error)
		note  string
		boots int // Boot calls after the first
	}{
		{"the server went: empty, then no answer", []func() (map[string]PaneState, error){alive, empty, gone, empty}, TmuxGone, 1},
		{"the server went at once", []func() (map[string]PaneState, error){alive, gone, empty}, TmuxGone, 1},
		{"only the session went", []func() (map[string]PaneState, error){alive, empty, empty}, sessionGone, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tm := &scripted{lists: tc.lists}
			root := t.TempDir()
			p := &Pod{
				Spec: pool.Spec{Pool: "p", Sandbox: "box", Agents: []pool.Agent{{Name: "a", Dir: t.TempDir(), Argv: []string{"true"}}}},
				Root: root, Local: t.TempDir(), Tmux: tm,
				Tick: 10 * time.Millisecond, Idle: time.Hour, Linger: time.Millisecond, MinWrite: time.Millisecond,
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			if err := p.Run(ctx); err != nil {
				t.Fatalf("Run: %v", err)
			}
			st, ok := readStatus(t, root, "a")
			if !ok || st.State != pool.Failed || st.Line != tc.note {
				t.Errorf("status %+v, want failed with %q", st, tc.note)
			}
			if got := tm.boots - 1; got != tc.boots {
				t.Errorf("%d restarts of tmux, want %d", got, tc.boots)
			}
		})
	}
}
