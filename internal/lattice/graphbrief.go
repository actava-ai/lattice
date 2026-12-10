package lattice

import (
	"context"

	"github.com/actava-ai/lattice/internal/graph"
)

// graphBrief is the code-graph note after the prompt: the callers
// of the repo paths it names. Bounded like the other spawn-time git calls.
func (f *Lattice) graphBrief(dir, prompt string) string {
	if prompt == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), GitTimeout)
	defer cancel()
	return graph.Brief(ctx, f.Home, dir, prompt)
}
