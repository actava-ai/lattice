package prefs

import (
	"sort"

	"github.com/actava-ai/lattice/internal/pool"
)

// Pool is [pools.<name>] over the pool defaults. A pool with
// no section runs on the defaults alone.
func (p *Prefs) Pool(name string) (pool.Config, error) {
	if p == nil {
		return pool.Parse(name, nil)
	}
	return pool.Parse(name, p.pools[name])
}

// PoolNames lists the configured [pools.<name>] sections.
func (p *Prefs) PoolNames() []string {
	if p == nil {
		return nil
	}
	out := make([]string, 0, len(p.pools))
	for n := range p.pools {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
