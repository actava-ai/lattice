package campaign

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/actava-ai/lattice/internal/pod"
	"github.com/actava-ai/lattice/internal/pool"
)

// AssignGrace is how long a started attempt may be missing from its pod's
// status file before it counts as lost: a pod writes within seconds of an
// assignment, so a longer silence means the assignment never arrived.
const AssignGrace = 2 * time.Minute

// AgentName is the pool agent that runs a unit's attempt.
func AgentName(id, unit string, attempt int) string {
	return fmt.Sprintf("%s-%s-%d", id, unit, attempt)
}

// Observe turns the pool's view of running attempts into events: an
// attempt whose agent is done, failed or lost ends; so does one whose
// box is gone, or that never showed up in its live box's status within
// AssignGrace, twice that in a box slow says has not caught up since the
// attempt started (nil: none has).
func Observe(st *State, byAgent map[string]pool.Status, boxLive func(string) bool, slow func(box string, started time.Time) bool, now time.Time) []Event {
	var out []Event
	for unit, us := range st.Units {
		if us.State != Running {
			continue
		}
		grace := AssignGrace
		if slow != nil && slow(us.Box, us.Started) {
			grace *= 2
		}
		e := Event{At: now, Unit: unit, Attempt: us.Attempts, Agent: us.Agent, Box: us.Box}
		s, seen := byAgent[us.Agent]
		switch {
		case seen && s.Finished():
			e.Exit, e.SpendUSD, e.Ev, e.NoAnswer, e.Answered = s.Exit, s.SpendUSD, EvDone, s.NoAnswer, s.Answered
			if s.State != pool.Done {
				e.Ev, e.Note = EvFailed, s.State+": "+s.Line
				if s.State == pool.Lost && pod.Noise(s.Line) {
					// Its pod ended with no line drawn, or under a progress
					// bar or between turns: that one line is all there is
					// here, so say what was lost, not what was on screen.
					e.Note = podGone(us.Box)
				}
			}
		case !boxLive(us.Box):
			e.Ev, e.Note, e.SpendUSD = EvFailed, podGone(us.Box), s.SpendUSD
		case !seen && now.Sub(us.Started) > grace:
			e.Ev, e.Note = EvFailed, neverStarted+us.Box
		default:
			continue
		}
		out = append(out, e)
	}
	return out
}

// podGone is the note of an attempt whose worker pod ended under it.
func podGone(box string) string { return "lost: its worker pod " + box + " is gone" }

// NeedsLeft is the needs of u that hold it back: those not done, a failed
// one counting as met when on_fail is "skip". The scheduler starts u once
// none are left, and the view says how many there are.
func NeedsLeft(s Spec, st *State, u Unit) []string {
	var left []string
	for _, n := range u.Needs {
		ns := st.Units[n].State
		if ns != Done && (ns != Failed || s.OnFail != "skip") {
			left = append(left, n)
		}
	}
	return left
}

// Next is what to do now: units to skip (a need failed and on_fail is
// stop), and units to start, at most free of them, in file order. A paused
// campaign starts none, and one with a ceiling no more than it leaves room
// for.
func Next(s Spec, st *State, free int) (skip []string, start []Unit) {
	if st.Stopped || st.BudgetStop || st.TimeUp != "" {
		return nil, nil
	}
	if st.Paused {
		free = 0
	}
	if st.Ceiling > 0 {
		free = min(free, max(0, st.Ceiling-Counts(st)[Running]))
	}
	for _, u := range s.Units {
		if st.Units[u.ID].State != Pending {
			continue
		}
		left := NeedsLeft(s, st, u)
		ready := len(left) == 0
		blocked := slices.ContainsFunc(left, func(n string) bool {
			ns := st.Units[n].State
			return ns == Failed || ns == Skipped
		})
		switch {
		case blocked:
			skip = append(skip, u.ID)
		case ready && len(start) < free:
			start = append(start, u)
		}
	}
	return skip, start
}

// Affordable is how many of start the budget allows, counting what is
// spent and every running attempt at its cap. A unit with no cap is
// always affordable; no campaign budget allows everything.
func Affordable(s Spec, st *State, start []Unit) int {
	if s.Budget <= 0 {
		return len(start)
	}
	caps := map[string]float64{}
	for _, u := range s.Units {
		caps[u.ID] = u.Budget
	}
	left := s.Budget - st.SpentUSD
	for id, us := range st.Units {
		if us.State == Running {
			left -= caps[id]
		}
	}
	for i, u := range start {
		if u.Budget > left+1e-9 {
			return i
		}
		left -= u.Budget
	}
	return len(start)
}

// Finished says whether no unit can change any more: everything ended, or
// the campaign stopped (by hand, budget or its provider's time limit) and
// nothing still runs.
func Finished(st *State) bool {
	running, pending := false, false
	for _, us := range st.Units {
		running = running || us.State == Running
		pending = pending || us.State == Pending
	}
	if running {
		return false
	}
	return !pending || st.Stopped || st.BudgetStop || st.TimeUp != ""
}

// Counts is units by state, for status lines.
func Counts(st *State) map[string]int {
	out := map[string]int{}
	for _, us := range st.Units {
		out[us.State]++
	}
	return out
}

// PodsWanted is how many more worker pods to start: enough slots for the
// ready units, within the pod cap.
func PodsWanted(ready, freeSlots, slots, pods, maxPods int) int {
	if ready <= freeSlots || slots < 1 {
		return 0
	}
	want := int(math.Ceil(float64(ready-freeSlots) / float64(slots)))
	return max(0, min(want, maxPods-pods))
}
