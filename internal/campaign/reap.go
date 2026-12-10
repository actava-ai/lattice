package campaign

// Idle worker pods: a pod that has run nothing for IdleGrace is
// stopped, unless the units still to come need its room. Before, every pod
// lived until the campaign ended: nvda-ant-deep kept 98 idle through its
// final synthesis.

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"
)

// IdleGrace is how long a worker pod runs nothing before it may stop: a
// wave's next units are usually ready within a round or two.
const IdleGrace = 30 * time.Second

// reap stops the worker pods idle past IdleGrace that the pending units
// will not need, the longest idle first.
func (r *Runner) reap(ctx context.Context, now time.Time) error {
	if r.idleSince == nil {
		r.idleSince = map[string]time.Time{}
	}
	used := map[string]int{}
	pending := 0
	for _, us := range r.st.Units {
		switch us.State {
		case Running:
			used[us.Box]++
		case Pending:
			pending++
		}
	}
	pending = startable(r.st, pending) // a paused or capped campaign needs less room
	free, coming := r.capacity()
	room := coming
	var idle, stale []string
	for box := range r.Pool.Workers() {
		if used[box] > 0 || !r.Pool.Live(box) {
			delete(r.idleSince, box)
			room += free[box]
			continue
		}
		if _, ok := r.idleSince[box]; !ok {
			r.idleSince[box] = now
		}
		if r.stale(box) {
			stale = append(stale, box) // it takes no attempts: nothing to wait for
			continue
		}
		if now.Sub(r.idleSince[box]) < IdleGrace {
			room += free[box]
			continue
		}
		idle = append(idle, box)
	}
	// Keep the idle pods the pending units need, the most recently busy.
	slices.SortFunc(idle, func(a, b string) int { return r.idleSince[a].Compare(r.idleSince[b]) })
	for len(idle) > 0 && room < pending {
		keep := idle[len(idle)-1]
		idle = idle[:len(idle)-1]
		room += free[keep]
	}
	idle = append(idle, stale...)
	if len(idle) == 0 {
		return nil
	}
	n, err := r.Pool.RemoveBoxes(ctx, idle)
	for _, box := range idle {
		delete(r.idleSince, box)
	}
	if n > 0 {
		up := len(r.Pool.Workers())
		if _, ok := r.Pool.Workers()[LocalBox]; ok {
			up-- // the laptop's box is not a pod
		}
		fmt.Fprintf(r.Out, "%s  campaign %s: stopped %d idle worker pods, %d still up\n", r.Now().Format("15:04:05"), r.ID, n, up)
	}
	return err
}

// idleBoxes is the boxes reap is timing, for tests.
func (r *Runner) idleBoxes() []string { return slices.Sorted(maps.Keys(r.idleSince)) }
