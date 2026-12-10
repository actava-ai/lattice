package mcp

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/tmux"
)

func TestInstructionsCarryTimeRule(t *testing.T) {
	const timeRule = "Time matters here: do not spend time that can be avoided, and the earlier a correct result is obtained, the better."
	if !strings.Contains(Instructions, timeRule) {
		t.Fatal("admiral instructions lost the time rule")
	}
	if strings.Index(Instructions, timeRule) > strings.Index(Instructions, "\n## Tools\n") {
		t.Error("time rule must come before the Tools section")
	}
}

// Process review (docs/process-review.md): the three rules the admiral acts on.
func TestInstructionsCarryProcessRules(t *testing.T) {
	for _, want := range []string{
		"Merge order comes from branch state (`lattice touching`), not from the coordinator's reply",
		"Assign one ADR number per agent in the spawn prompt before the batch starts",
		"check the agent's unread reports and inbox before closing",
	} {
		if !strings.Contains(Instructions, want) {
			t.Errorf("admiral instructions lost: %s", want)
		}
	}
}

// the admiral delegated too little and drafted work inline.
func TestInstructionsDelegateByDefault(t *testing.T) {
	for _, want := range []string{
		"## Delegate by default",
		"Never draft the solution in this chat and then offer to spawn",
		"Answer inline only lattice operations, status, relaying reports and trivial facts",
		"the user must confirm the exact target",
	} {
		if !strings.Contains(Instructions, want) {
			t.Errorf("admiral instructions lost: %s", want)
		}
	}
	if strings.Index(Instructions, "## Delegate by default") > strings.Index(Instructions, "\n## Tools\n") {
		t.Error("delegation rule must come before the Tools section")
	}
}

// the admiral chooses the effort level, so its instructions and the
// lattice_spawn schema must both offer it.
func TestSpawnOffersEffortLevels(t *testing.T) {
	if !strings.Contains(Instructions, "`effort` sizes it per task") {
		t.Error("admiral instructions don't tell the admiral to pick an effort level")
	}
	for _, def := range toolDefs {
		if def.Name != "lattice_spawn" {
			continue
		}
		props, _ := def.InputSchema["properties"].(map[string]any)
		e, ok := props["effort"].(map[string]any)
		if !ok {
			t.Fatal("lattice_spawn has no effort argument")
		}
		levels, _ := e["enum"].([]string)
		if len(levels) != 3 || levels[0] != "light" || levels[2] != "pro" {
			t.Fatalf("effort enum %v", levels)
		}
		return
	}
	t.Fatal("no lattice_spawn tool")
}

// lattice_spawn and lattice_squad_spawn pass driver through to the spawn.
func TestSpawnPassesDriver(t *testing.T) {
	home := t.TempDir()
	t.Setenv("LATTICE_CONFIG", filepath.Join(home, "no-config.toml"))
	f, err := lattice.New(&tmux.Client{Socket: "lattice-test-unused", Config: "/dev/null"}, home, "/nonexistent")
	if err != nil {
		t.Fatal(err)
	}
	s := New(f)
	_, err = s.call("lattice_spawn", json.RawMessage(`{"name":"c1","profile":"vibe","dir":"`+home+`","driver":"acp"}`))
	if err == nil || !strings.Contains(err.Error(), "no ACP server") {
		t.Errorf("lattice_spawn vibe driver=acp: %v", err)
	}
	for _, def := range append(append([]tool{}, toolDefs...), squadToolDefs...) {
		if def.Name == "lattice_spawn" || def.Name == "lattice_squad_spawn" {
			props, _ := def.InputSchema["properties"].(map[string]any)
			if _, ok := props["driver"]; !ok {
				t.Errorf("%s has no driver argument", def.Name)
			}
		}
	}
}

// Every admiral tool is named in the prompt's Tools table, grouped by job;
// when to use it lives in its own description.
func TestEveryToolInPromptTable(t *testing.T) {
	_, sec, _ := strings.Cut(Instructions, "## Tools\n")
	sec, _, _ = strings.Cut(sec, "\n## ")
	for _, name := range ToolNames() {
		if !strings.Contains(sec, "`"+name+"`") {
			t.Errorf("%s is not named in the Tools table of instructions.md", name)
		}
	}
}

// A claude admiral has the rules in its system prompt; its server sends a
// pointer instead of cutting them at Claude's MCP instructions cap.
func TestRulesInPromptSendsPointer(t *testing.T) {
	s := &Server{}
	if s.instructions() != Instructions {
		t.Fatal("admiral without --rules-in-prompt lost the rules")
	}
	s.RulesInPrompt = true
	if got := s.instructions(); got != RulesPointer || len(got) > 4000 {
		t.Fatalf("%q", got)
	}
}

// a card `may` covering the step replaces the user's OK; CI and
// `lattice merge`'s checks are the gate. Infra and external trackers still ask.
func TestInstructionsGatesMergeOnCI(t *testing.T) {
	if strings.Contains(Instructions, "Ask before telling any agent to merge") {
		t.Error("admiral instructions still ask before every merge")
	}
	for _, want := range []string{"green CI", "one publisher", "infrastructure", "tracker"} {
		if !strings.Contains(Instructions, want) {
			t.Errorf("admiral instructions lack %q", want)
		}
	}
}
