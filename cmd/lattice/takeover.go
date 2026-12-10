package main

import (
	"fmt"

	"github.com/actava-ai/lattice/internal/lattice"
)

// cmdTakeover is `lattice takeover <name> [--acp]`: the agent's
// session moves to the tool's own screen (or back to the acp host with
// --acp).
func cmdTakeover(f *lattice.Lattice, args []string) error {
	toACP, name := false, ""
	for _, a := range args {
		switch {
		case a == "--acp":
			toACP = true
		case name == "" && a != "" && a[0] != '-':
			name = a
		default:
			return fmt.Errorf("usage: lattice takeover <name> [--acp]")
		}
	}
	if name == "" {
		return fmt.Errorf("usage: lattice takeover <name> [--acp]")
	}
	a, err := f.Takeover(name, toACP)
	if err != nil {
		return err
	}
	driver := "the tool's own screen (tmux)"
	if toACP {
		driver = "lattice's acp host"
	}
	fmt.Printf("%s: session %s now runs in %s, pane %s\n", name, a.SessionID, driver, a.PaneID)
	return nil
}
