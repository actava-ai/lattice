package supervisor

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/actava-ai/lattice/internal/tmux"
)

// A grid's session and its console admiral name each other.
func TestGridSessionAndAdmiral(t *testing.T) {
	for _, tc := range []struct {
		admiral, session string
		ok               bool
	}{
		{"grid", "lattice-grid", true},
		{"grid-2", "lattice-grid-2", true},
		{"grid-night_run", "lattice-grid-night_run", true},
		{"grid-", "", false},
		{"desktop", "", false},
		{"main", "", false},
		{"gridlock", "", false},
	} {
		session, ok := GridSessionOf(tc.admiral)
		if session != tc.session || ok != tc.ok {
			t.Errorf("GridSessionOf(%q) = %q, %v; want %q, %v", tc.admiral, session, ok, tc.session, tc.ok)
		}
		if !ok {
			continue
		}
		if back, ok := GridAdmiralOf(session); !ok || back != tc.admiral {
			t.Errorf("GridAdmiralOf(%q) = %q, %v; want %q", session, back, ok, tc.admiral)
		}
	}
}

// The pane a grid's wake is typed into is its own session's Claude pane:
// not the dashboard beside it, not another grid's Claude, and none for an
// admiral that is not a grid's or whose grid is not up.
func TestGridConsolePane(t *testing.T) {
	c := &tmux.Client{Socket: fmt.Sprintf("lattice-test-%d", rand.Int63()), Config: "/dev/null"}
	t.Cleanup(func() { _ = c.KillServer() })
	open := func(session, window, name string) string {
		t.Helper()
		pane, err := c.Spawn(session, window, "", nil, "cat")
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range map[string]string{"@role": GridRole, GridPaneOption: name} {
			if err := c.SetPaneOption(pane, k, v); err != nil {
				t.Fatal(err)
			}
		}
		return pane
	}
	open("lattice-grid", "dash", "dashboard")
	claude1 := open("lattice-grid", "grid", GridConsole)
	claude2 := open("lattice-grid-2", "grid", GridConsole)
	open("lattice-grid-3", "dash", "dashboard")
	panes, err := c.ListPanes("")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ admiral, want string }{
		{"grid", claude1},
		{"grid-2", claude2},
		{"grid-3", ""}, // its Claude pane is gone
		{"grid-4", ""}, // not up
		{"desktop", ""},
	} {
		got, err := GridConsolePane(c, panes, tc.admiral)
		if got != tc.want || (err == nil) != (tc.want != "") {
			t.Errorf("GridConsolePane(%q) = %q, %v; want %q", tc.admiral, got, err, tc.want)
		}
	}
}
