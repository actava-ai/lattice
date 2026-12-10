package campaign

// A unit that stalls between turns waits for background work
// that is gone, and would wait until the campaign ends; its cell says so,
// and whoever started the campaign hears it once, since at a campaign's
// scale no one watches every cell.

import (
	"fmt"
	"time"

	"github.com/actava-ai/lattice/internal/pod"
	"github.com/actava-ai/lattice/internal/pool"
)

// reportStalls tells OnStall of each running unit whose agent stalled,
// once an attempt: the log remembers it (EvTold), so a runner started
// again does not tell it twice.
func (r *Runner) reportStalls(by map[string]pool.Status, now time.Time) {
	if r.OnStall == nil {
		return
	}
	var told []Event
	for unit, us := range r.st.Units {
		s, ok := by[us.Agent]
		if us.State != Running || !ok || r.w.stalled[us.Agent] || pod.Turn(s) != pod.Stalled {
			continue
		}
		r.w.stalled[us.Agent] = true
		r.OnStall(unit, StallNote(r.ID, unit, s))
		told = append(told, Event{At: now, Ev: EvTold, Unit: unit, Attempt: us.Attempts, Agent: us.Agent, Note: toldStalled})
	}
	r.remember(told...)
}

// StallNote is what the campaign's owner is told of a stalled unit.
func StallNote(id, unit string, s pool.Status) string {
	return fmt.Sprintf("unit %s of campaign %s stalled: its agent ended a turn and nothing has run under it for %d min, so it waits on background work that ended or died. lattice campaign view %s opens it.",
		unit, id, int(pod.Quiet(s).Minutes()), id)
}
