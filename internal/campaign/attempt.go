package campaign

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

// Attempt is what a campaign holds of one pool agent: the pool its units
// run in, the unit and attempt the agent ran as, and the unit as the log
// has it now.
type Attempt struct {
	Campaign string
	Pool     string
	Unit     string
	N        int
	State    UnitState
}

// Running says the attempt is the one its unit runs now.
func (a Attempt) Running() bool { return a.State.State == Running && a.State.Attempts == a.N }

// RunningPod is the worker pod of pool that a campaign under home has
// agent running in, by its log: where to find the agent when the pool's
// index, which lags behind the pods, does not list it. A campaign that
// runs in another pool says nothing of this one.
func RunningPod(home, pool, agent string) (string, bool) {
	a, ok := AttemptOf(home, agent)
	if !ok || a.Pool != pool || !a.Running() || a.State.Box == LocalBox {
		return "", false
	}
	return a.State.Box, true
}

// AttemptOf finds the campaign under home that started agent (AgentName)
// and reads its log; ok is false when no campaign here did. Ids and unit
// names hold dashes, so every campaign whose id starts the name is tried,
// the longest id first.
func AttemptOf(home, agent string) (Attempt, bool) {
	ids, err := List(home)
	if err != nil {
		return Attempt{}, false
	}
	slices.SortFunc(ids, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	for _, id := range ids {
		rest, ok := strings.CutPrefix(agent, id+"-")
		i := strings.LastIndexByte(rest, '-')
		if !ok || i < 1 {
			continue
		}
		n, err := strconv.Atoi(rest[i+1:])
		if err != nil || n < 1 {
			continue
		}
		spec, st, err := Current(home, id)
		if err != nil {
			continue
		}
		if us, ok := st.Units[rest[:i]]; ok && n <= us.Attempts {
			return Attempt{Campaign: id, Pool: spec.Pool, Unit: rest[:i], N: n, State: us}, true
		}
	}
	return Attempt{}, false
}
