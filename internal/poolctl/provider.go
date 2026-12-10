package poolctl

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/actava-ai/lattice/internal/daytonax"
	"github.com/actava-ai/lattice/internal/e2bx"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/modalx"
	"github.com/actava-ai/lattice/internal/pool"
)

// Providers: each opens a pool's pool.Backend on one sandbox
// provider. The table is the seam a new provider fills (an entry, keyed by
// the name a pool's config gives); there is no other.
type Opener func(ctx context.Context, cfg pool.Config) (pool.Backend, error)

// DefaultProvider is a pool's provider when its config names none.
const DefaultProvider = pool.ProviderModal

var providers = map[string]Opener{pool.ProviderModal: openModal, pool.ProviderDaytona: openDaytona, pool.ProviderE2B: openE2B}

func openModal(ctx context.Context, cfg pool.Config) (pool.Backend, error) {
	p, err := modalx.Open(ctx, cfg)
	if err != nil {
		return nil, err // no typed nil in the interface
	}
	return p, nil
}

func openDaytona(ctx context.Context, cfg pool.Config) (pool.Backend, error) {
	p, err := daytonax.Open(ctx, cfg, logx.Home())
	if err != nil {
		return nil, err // no typed nil in the interface
	}
	return p, nil
}

// openE2B opens an E2B pool; a new hub there gets this laptop's
// linux/amd64 binary, as its store is not up yet to serve one.
func openE2B(ctx context.Context, cfg pool.Config) (pool.Backend, error) {
	home := logx.Home()
	p, err := e2bx.Open(ctx, cfg, home, func() (string, error) { return LocalBinary(home) })
	if err != nil {
		return nil, err // no typed nil in the interface
	}
	return p, nil
}

// fitter is a backend that fits a pool's config to its account's limits:
// the config to use, and a note for
// each value it lowered.
type fitter interface {
	Fitted() (pool.Config, []string)
}

// openBackend opens cfg's pool on its provider ("" is the default).
func openBackend(ctx context.Context, cfg pool.Config) (pool.Backend, error) {
	name := cfg.Provider
	if name == "" {
		name = DefaultProvider
	}
	open, ok := providers[name]
	if !ok {
		known := strings.Join(slices.Sorted(maps.Keys(providers)), ", ")
		return nil, fmt.Errorf("pool %s: unknown provider %q (known: %s)", cfg.Name, name, known)
	}
	return open(ctx, cfg)
}
