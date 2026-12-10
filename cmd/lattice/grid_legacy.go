package main

import (
	"fmt"
	"os"

	"github.com/actava-ai/lattice/internal/legacy"
	"github.com/actava-ai/lattice/internal/tmux"
)

// oldGridHint says so when a grid started before the rename still runs on its
// own tmux server: lattice starts its grid beside it and leaves that one, and
// the agents and campaigns in it, to finish.
func oldGridHint() {
	if tmux.New(legacy.OldSocket).Running() {
		fmt.Fprintf(os.Stderr, "lattice: a grid from before the rename still runs; attach it with `tmux -L %s attach`, or stop it with `tmux -L %s kill-server` once its work is done\n",
			legacy.OldSocket, legacy.OldSocket)
	}
}
