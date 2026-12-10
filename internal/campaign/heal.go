package campaign

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// Repairs the runner makes on its own: a failed read of the pool
// skips a step, an attempt is called never started only after a second
// look, and a duplicate attempt is stopped.

// neverStarted begins the note of an attempt its live box never showed.
const neverStarted = "lost: never started in "

func byAgent(sts []pool.Status) map[string]pool.Status {
	by := make(map[string]pool.Status, len(sts))
	for _, s := range sts {
		by[s.Name] = s
	}
	return by
}

// readFailed says whether err, the step's read of the pool, failed. A
// failure is logged once until a read succeeds again: a hub reload refused
// for a moment must not fail units, and the next step tries again.
func (r *Runner) readFailed(err error) bool {
	if err == nil {
		if r.readErr != "" {
			fmt.Fprintf(r.Out, "lattice campaign: read the pool again after: %s\n", r.readErr)
			r.readErr = ""
		}
		return false
	}
	if r.readErr == "" {
		fmt.Fprintf(r.Out, "lattice campaign: read the pool (skipping this step, trying again each step): %v\n", err)
	}
	r.readErr = err.Error()
	return true
}

// observe is Observe, with a second look before an attempt is called never
// started: the pool is read once more, and an attempt that shows up there
// is not lost. That read is IndexFresh: Index right after the step's own
// would answer from the same view of the volume, and look at nothing new.
// If the read fails, the call waits for the next step.
func (r *Runner) observe(ctx context.Context, by map[string]pool.Status, now time.Time) []Event {
	isNever := func(e Event) bool { return strings.HasPrefix(e.Note, neverStarted) }
	ended := Observe(r.st, by, r.Pool.Live, r.slow, now)
	if !slices.ContainsFunc(ended, isNever) {
		return ended
	}
	sts, err := r.Pool.IndexFresh(ctx)
	if err != nil {
		return slices.DeleteFunc(ended, isNever)
	}
	return Observe(r.st, byAgent(sts), r.Pool.Live, r.slow, now)
}

// slow says whether box has not written its pod file since started, when
// an attempt was assigned to it: still pulling its image, or behind. Such
// a box gets twice AssignGrace before the attempt counts as never started.
func (r *Runner) slow(box string, started time.Time) bool {
	at, ok := r.Pool.Ready()[box]
	return !ok || at.Before(started)
}

// stopStrays stops each attempt the pool runs for this campaign that the
// log does not hold as its unit's running attempt: one recorded lost that
// started after all. Left running, it would duplicate the retry's work and
// spend.
func (r *Runner) stopStrays(ctx context.Context, sts []pool.Status) {
	for _, s := range sts {
		if s.Campaign != r.ID || s.Unit == "" || s.Finished() || r.strays[s.Name] {
			continue
		}
		if us := r.st.Units[s.Unit]; us.State == Running && us.Agent == s.Name {
			continue
		}
		if err := r.Pool.StopAgent(ctx, s.Sandbox, s.Name); err != nil {
			fmt.Fprintf(r.Out, "lattice campaign: stop %s, a duplicate attempt of unit %s in %s: %v\n", s.Name, s.Unit, s.Sandbox, err)
			continue
		}
		if r.strays == nil {
			r.strays = map[string]bool{}
		}
		r.strays[s.Name] = true
		fmt.Fprintf(r.Out, "lattice campaign: stopped %s in %s: unit %s's attempt the campaign had counted as lost\n", s.Name, s.Sandbox, s.Unit)
	}
}
