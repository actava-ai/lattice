package main

import (
	"context"
	"fmt"
	"time"

	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/sessions"
)

// cmdPeekSummary prints a few lines about one agent from the cheap model.
// It fails open: an unreachable model is an error on
// this command, never a problem for the rest of lattice.
func cmdPeekSummary(f *lattice.Lattice, name string) error {
	r, err := f.PeekSummary(context.Background(), name)
	if err != nil {
		return fmt.Errorf("no summary for %s: %w (try lattice peek %s)", name, err, name)
	}
	fmt.Println(r.Text)
	switch {
	case r.Stale:
		fmt.Printf("\n(cached %s ago, the screen has moved on since)\n", sessions.Age(time.Since(r.At)))
	case r.Cached:
		fmt.Printf("\n(cached, the screen has not changed since %s ago)\n", sessions.Age(time.Since(r.At)))
	}
	return nil
}
