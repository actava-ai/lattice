package campaign

// The shared workspace: once a pool.SyncEvery the runner has the
// pool refresh the view of the volume in every worker pod that runs cells,
// so they see their peers' snapshots, and move the laptop's files both
// ways. Pods snapshot their own cells (internal/pod/snapshot.go).

import (
	"bytes"
	"context"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

func (r *Runner) sync(ctx context.Context, now time.Time) error {
	if now.Sub(r.synced) < pool.SyncEvery {
		return nil
	}
	r.synced = now
	busy := map[string]bool{}
	for _, us := range r.st.Units {
		if us.State == Running && us.Box != LocalBox {
			busy[us.Box] = true
		}
	}
	r.publish(ctx, true) // the pods see units.json afresh in this round
	err := r.Pool.Sync(ctx, slices.Sorted(maps.Keys(busy)))
	return err
}

// publish hands the pool the units file. The sync always calls it,
// with the laptop's change records too; a Step calls it for the units alone,
// and only when they changed, so a unit that combines others sees them done
// at once, not a minute later. After a failure a Step waits a tenth of a
// sync before it tries again, so a hub that is down is not retried at Step
// cadence; the sync still tries. A failure costs freshness, not the run.
func (r *Runner) publish(ctx context.Context, force bool) {
	if !force && r.Now().Sub(r.pubFailed) < pool.SyncEvery/10 {
		return
	}
	units, err := UnitsJSON(r.st)
	if err != nil {
		slog.Warn("units file", "component", "campaign", "campaign", r.ID, "err", err)
		return
	}
	if !force && bytes.Equal(units, r.published) {
		return
	}
	if err := r.Pool.Publish(ctx, units, force); err != nil {
		r.pubFailed = r.Now()
		slog.Warn("publish units", "component", "campaign", "campaign", r.ID, "err", err)
		return
	}
	r.published = units
}
