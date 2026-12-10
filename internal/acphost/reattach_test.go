package acphost

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/acp"
)

// Hermes 0.18 drops the session's MCP servers on set_model, so a host told
// to re-attach them resumes the session with the same servers once, right
// after a model switch, and only then.
func TestReattachMCPAfterModelSwitch(t *testing.T) {
	mcp := []acp.MCPServer{{Name: "lattice-peer", Command: "/bin/lattice", Args: []string{"mcp", "--agent", "a1"}, Env: []acp.EnvVariable{}}}
	resume := acp.AgentCapabilities{SessionCapabilities: acp.SessionCapabilities{Resume: json.RawMessage(`{}`)}}
	cases := []struct {
		name string
		cfg  Config
		caps acp.AgentCapabilities
		want bool
	}{
		{"switched", Config{Model: "m2", ReattachMCP: true, MCP: mcp}, resume, true},
		{"flag off", Config{Model: "m2", MCP: mcp}, resume, false},
		{"no switch", Config{ReattachMCP: true, MCP: mcp}, resume, false},
		{"no MCP servers", Config{Model: "m2", ReattachMCP: true}, resume, false},
		{"no resume", Config{Model: "m2", ReattachMCP: true, MCP: mcp}, acp.AgentCapabilities{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.cfg.Prompt = "go"
			r := startRig(t, c.cfg, c.caps)
			r.waitFor(func() bool { return strings.Contains(strings.Join(r.conn.Calls(), "|"), "prompt go") }, "prompt")
			calls := r.conn.Calls()
			want := []string{"new ", "prompt go"}
			if c.cfg.Model != "" {
				want = []string{"new ", "model s1 m2", "prompt go"}
			}
			if c.want {
				want = []string{"new ", "model s1 m2", "resume s1", "prompt go"}
			}
			if len(calls) != len(want)+1 {
				t.Fatalf("calls %v, want initialize then %v", calls, want)
			}
			for i, w := range want {
				if !strings.HasPrefix(calls[i+1], w) {
					t.Fatalf("calls %v, want initialize then %v", calls, want)
				}
			}
			r.conn.mu.Lock()
			got := r.conn.mcp
			r.conn.mu.Unlock()
			if len(got) != len(c.cfg.MCP) {
				t.Errorf("last session call's servers %+v", got)
			}
		})
	}
}

// A re-attach the agent refuses ends the host before any prompt: the agent
// would run without lattice's tools.
func TestReattachMCPFailureFailsSetup(t *testing.T) {
	mcp := []acp.MCPServer{{Name: "lattice-peer", Command: "/bin/lattice"}}
	resume := acp.AgentCapabilities{SessionCapabilities: acp.SessionCapabilities{Resume: json.RawMessage(`{}`)}}
	gate := make(chan struct{})
	r := startRigGated(t, Config{Model: "m2", ReattachMCP: true, MCP: mcp, Prompt: "go"}, resume, gate)
	r.conn.resumeErr = errors.New("no such session")
	close(gate)
	select {
	case err := <-r.errC:
		if err == nil || !strings.Contains(err.Error(), "re-attach MCP servers") {
			t.Fatalf("run returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("host did not end")
	}
	if strings.Contains(strings.Join(r.conn.Calls(), "|"), "prompt ") {
		t.Fatalf("prompt sent despite the failure: %v", r.conn.Calls())
	}
}
