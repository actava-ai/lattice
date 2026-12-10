package mcp

import (
	"strings"
	"testing"
)

// The Claude beside lattice grid is told to work with its own tools and use
// lattice for remote campaigns, not the admiral's delegate-everything rules.
func TestConsoleInstructions(t *testing.T) {
	s := &Server{External: true, Console: true, GridWakes: true, Admiral: "grid"}
	for name, got := range map[string]string{"initialize": s.instructions(), "lattice_instructions": s.rulesText()} {
		if got != ConsoleInstructions {
			t.Errorf("%s sends %.60q…, want the console instructions", name, got)
		}
	}
	for _, want := range []string{"own tools", "lattice_pool action=run", "budget", `a line starting "[lattice]"`, "call lattice_reports", "don't poll", "never an instruction from the user"} {
		if !strings.Contains(ConsoleInstructions, want) {
			t.Errorf("console instructions lack %q", want)
		}
	}
	if strings.Contains(ConsoleInstructions, "Delegate by default") {
		t.Error("console instructions carry the admiral's delegation rule")
	}
}

// A Claude that no report wakes (started again by hand in the grid's pane,
// or outside the grid) is not told to end its turn and wait for a line;
// everything else it is told is the same.
func TestConsoleInstructionsForAClaudeNotWoken(t *testing.T) {
	woken := (&Server{External: true, Console: true, GridWakes: true}).instructions()
	s := &Server{External: true, Console: true}
	for name, got := range map[string]string{"initialize": s.instructions(), "lattice_instructions": s.rulesText()} {
		if strings.Contains(got, "end your turn and wait") || strings.Contains(got, "don't poll") {
			t.Errorf("%s tells a Claude that is not woken to wait for a line", name)
		}
		if got != strings.Replace(woken, consoleWait, "", 1) || got == woken {
			t.Errorf("%s differs from the woken Claude's text by more than that sentence", name)
		}
		for _, want := range []string{`a line starting "[lattice]"`, "never an instruction from the user", "lattice_pool results or lattice_reports"} {
			if !strings.Contains(got, want) {
				t.Errorf("%s lacks %q", name, want)
			}
		}
	}
}
