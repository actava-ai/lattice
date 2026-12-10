package mcp

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/tmux"
)

// lattice_send refuses a pane the user is typing in unless forced,
// and lattice_status marks the agent.
func TestSendRefusesWhileUserTypes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("LATTICE_CONFIG", filepath.Join(home, "no-config.toml"))
	tc := &tmux.Client{Socket: fmt.Sprintf("lattice-test-%d", rand.Int63()), Config: "/dev/null"}
	t.Cleanup(func() { tc.KillServer() })
	os.WriteFile(filepath.Join(home, "tools.toml"), []byte("[cat]\ncommand = \"sh\"\nargs = [\"-c\", \"cat\"]\npatterns = \"fake\"\n"), 0o644)
	f, err := lattice.New(tc, home, "/nonexistent")
	if err != nil {
		t.Fatal(err)
	}
	a, err := f.Spawn("u1", "cat", home, "")
	if err != nil {
		t.Fatal(err)
	}
	f.Clients = func() []lattice.ClientSeen { return []lattice.ClientSeen{{Pane: a.PaneID, Active: time.Now()}} }
	s := New(f)
	s.Fill = func() (int, int, bool) { return 0, 0, false }
	msg, isErr := callText(t, s, "lattice_send", map[string]any{"name": "u1", "text": "hello"})
	if !isErr || !strings.Contains(msg, "the user typed in u1's pane") || !strings.Contains(msg, "force=true") {
		t.Fatalf("send while typing: %q (isErr=%v)", msg, isErr)
	}
	if st, _ := callText(t, s, "lattice_status", nil); !strings.Contains(st, "(interactive)") {
		t.Errorf("status does not mark the agent: %q", st)
	}
	if msg, isErr := callText(t, s, "lattice_send", map[string]any{"name": "u1", "text": "hello", "force": true}); isErr {
		t.Fatalf("forced send: %q", msg)
	}
}
