package main

import (
	"slices"
	"testing"

	"github.com/actava-ai/lattice/internal/mcp"
)

// Every command lattice --help lists has a CLIParity entry (a tool or a
// reason why the admiral needs none), and every tool it names exists.
func TestEveryCommandHasAdmiralParity(t *testing.T) {
	tools := mcp.ToolNames()
	for _, d := range cmdDocs {
		if d.name == "acp-host" {
			continue // lattice starts it in an agent's pane; no one calls it
		}
		v, ok := mcp.CLIParity[d.name]
		if !ok {
			t.Errorf("lattice %s: no entry in mcp.CLIParity; add its admiral tool or why it needs none", d.name)
			continue
		}
		if tool := mcp.ParityTool(v); tool != "" && !slices.Contains(tools, tool) {
			t.Errorf("lattice %s: CLIParity names %s, which the admiral server lacks", d.name, tool)
		}
	}
	if len(cmdDocs) < 30 {
		t.Fatalf("only %d commands have help", len(cmdDocs))
	}
}
