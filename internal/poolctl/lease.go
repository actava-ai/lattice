package poolctl

import (
	"context"
	"maps"
	"slices"

	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/pool"
)

// extendLeases renews the leases of the boxes this pool still uses, on a
// provider whose sandboxes end at a lease (pool.Leaser): the hub, and the
// boxes in boxes.json that run. The provider skips a box it renewed a
// moment ago, so this runs on every index. A failure is logged: the next
// round tries again, long before a lease ends.
func (c *Ctl) extendLeases(ctx context.Context, reg Registry, running map[string]bool) {
	l, ok := c.B.(pool.Leaser)
	if !ok {
		return
	}
	var ids []string
	if c.hub != "" {
		ids = append(ids, c.hub)
	}
	for _, b := range reg.Boxes {
		if running[b.ID] && !slices.Contains(ids, b.ID) {
			ids = append(ids, b.ID)
		}
	}
	c.extend(ctx, l, ids)
}

// extendKnown renews the leases of the hub and of the registry's boxes
// the last whole index saw running, for a read that failed partway: the boxes
// still run, and only the laptop keeps them alive.
func (c *Ctl) extendKnown(ctx context.Context) {
	l, ok := c.B.(pool.Leaser)
	if !ok || ctx.Err() != nil {
		return
	}
	c.mu.Lock()
	running := maps.Clone(c.running)
	c.mu.Unlock()
	if reg, err := c.Registry(); err == nil {
		c.extendLeases(ctx, reg, running)
		return
	}
	ids := slices.Sorted(maps.Keys(running)) // no registry: every box seen running
	if c.hub != "" && !running[c.hub] {
		ids = append([]string{c.hub}, ids...)
	}
	c.extend(ctx, l, ids)
}

func (c *Ctl) extend(ctx context.Context, l pool.Leaser, ids []string) {
	if len(ids) == 0 {
		return
	}
	if err := l.Extend(ctx, ids); err != nil {
		logx.For("pool").Warn("extend leases", "pool", c.Cfg.Name, "err", err)
	}
}
