package mcp

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/tmux"
)

// The argument checks Server.call makes before it touches tmux or state,
// pinned so the handler table keeps every message.
func TestCallArgumentErrors(t *testing.T) {
	home := t.TempDir()
	t.Setenv("LATTICE_CONFIG", filepath.Join(home, "no-config.toml"))
	f, err := lattice.New(&tmux.Client{Socket: "lattice-test-unused", Config: "/dev/null"}, home, "/nonexistent")
	if err != nil {
		t.Fatal(err)
	}
	s := New(f)
	for _, c := range []struct{ tool, args, want string }{
		{"lattice_nope", `{}`, `unknown tool "lattice_nope"`},
		{"lattice_peek", `{"name":`, "bad arguments: unexpected end of JSON input"},
		{"lattice_spawn", `{"dir":"/tmp"}`, "name is required"},
		{"lattice_adopt", `{}`, "pass exactly one of session_id or query"},
		{"lattice_adopt", `{"session_id":"a","query":"b"}`, "pass exactly one of session_id or query"},
		{"lattice_park", `{}`, "name is required"},
		{"lattice_note", `{"text":"  "}`, "text is required"},
		{"lattice_access_decide", `{"action":"maybe","a":"x","b":"y","confirmed":true}`, "action must be grant, deny or revoke"},
		{"lattice_access_decide", `{"action":"grant","a":"x","b":"y"}`, "not confirmed: ask the user, then call again with confirmed=true"},
		{"lattice_handoff", `{"summary":" "}`, "summary is required"},
	} {
		if _, err := s.call(c.tool, json.RawMessage(c.args)); err == nil || err.Error() != c.want {
			t.Errorf("%s %s: %v, want %q", c.tool, c.args, err, c.want)
		}
	}
	out, err := s.call("lattice_access", json.RawMessage(`{}`))
	if err != nil || out == "" {
		t.Errorf("lattice_access: %q %v", out, err)
	}
	if out, err := s.call("lattice_note", json.RawMessage(`{"text":"remember this"}`)); err != nil || out != "noted" {
		t.Errorf("lattice_note: %q %v", out, err)
	}
	if out, err := s.call("lattice_note", json.RawMessage(`{"text":"keep this","pin":true}`)); err != nil || out != "pinned" {
		t.Errorf("lattice_note pin: %q %v", out, err)
	}
}

// Every tool the admiral server lists has a handler in the table
// (lattice_instructions is answered in server.go before call, extension tools
// by extCall).
func TestEveryAdmiralToolHasHandler(t *testing.T) {
	for _, d := range toolDefs {
		if _, ext := extTools[d.Name]; ext || d.Name == instructionsToolDef.Name {
			continue
		}
		if toolHandlers[d.Name] == nil {
			t.Errorf("%s is listed but has no handler", d.Name)
		}
	}
}
