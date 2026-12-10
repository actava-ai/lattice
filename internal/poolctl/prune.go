package poolctl

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/pool"
)

// Dead worker pods: a worker pod whose sandbox has ended
// leaves boxes.json, so a campaign stops counting it and can start another.
// A box missing from Modal's running list for one index stays: one list can
// miss a sandbox, and a box left listed costs a round, while one dropped by
// mistake would be a sandbox lattice no longer knows.

// pruneAfter is how many indexes in a row a worker pod's sandbox must be
// missing from the running list before the box is dropped.
const pruneAfter = 2

// freshPod is how recently a pod must have written its pod file to count
// as alive whatever Modal's list says: pods write every 30 s, so a pod
// that wrote within this runs, and a running list that misses it is the
// list's fault. Dropping it would leave a sandbox that bills while lattice
// no longer knows it.
const freshPod = 2 * time.Minute

// deadWorkers counts, for each worker box in reg, the indexes in a row its
// sandbox was not running, and returns those that reached pruneAfter. A
// box younger than silentAfter, a fixed box (pool spawn: Silent reports
// it), the hub, and a box whose pod wrote its file within freshPod never
// count.
func (c *Ctl) deadWorkers(reg Registry, running, fresh map[string]bool, now time.Time) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.missed == nil {
		c.missed = map[string]int{}
	}
	for name := range c.missed {
		if _, ok := reg.Boxes[name]; !ok {
			delete(c.missed, name)
		}
	}
	var dead []string
	for name, b := range reg.Boxes {
		if b.Slots == 0 || name == pool.HubBox || running[b.ID] || fresh[name] || now.Sub(b.Created) < silentAfter {
			delete(c.missed, name)
			continue
		}
		c.missed[name]++
		if c.missed[name] >= pruneAfter {
			dead = append(dead, name)
		}
	}
	slices.Sort(dead)
	return dead
}

// PodGone, when set, hears of the dead worker pods a Ctl of this process
// dropped from boxes.json in one index, by box name. Whichever process
// drops a box (a campaign's runner, a grid view, `lattice pool ls`, the
// MCP server: each indexes the pool) is the one that calls it, and only
// that one, so a campaign's owner is told once a pod. cmd/lattice sets it
// for the whole binary.
var PodGone func(gone map[string]Box)

// prune drops the dead worker boxes from boxes.json and their pod files
// from the volume. Their units' attempts then read as lost (Live is false),
// so a campaign's retry policy applies. A failed write leaves them for the
// next index. A box another process dropped first is not logged or told
// again here.
func (c *Ctl) prune(ctx context.Context, dead []string) {
	log := logx.For("pool")
	gone, err := c.dropBoxes(ctx, dead)
	if err != nil {
		log.Warn("drop dead worker pods", "pool", c.Cfg.Name, "boxes", dead, "err", err)
		return
	}
	c.mu.Lock()
	for _, name := range dead {
		delete(c.missed, name)
	}
	c.mu.Unlock()
	for _, name := range slices.Sorted(maps.Keys(gone)) {
		log.Info("worker pod gone: dropped from boxes.json", "pool", c.Cfg.Name, "box", name, "campaign", gone[name].Campaign)
	}
	if PodGone != nil && len(gone) > 0 {
		PodGone(gone)
	}
}
