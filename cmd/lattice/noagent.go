package main

import (
	"errors"
	"fmt"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/poolctl"
)

// A pool finds a campaign's agent through its hub's index, which misses a
// running agent whenever the hub's view of the volume is behind. The
// campaign's own log on this machine names each attempt's pod, so a lookup
// is told that first (campaign.RunningPod), and a lookup that still fails
// says what the log knows.

// withAgentWhy adds, to a pool's no-such-agent error, what a campaign here
// knows of the agent that was not found (the error names it, whichever of
// a command's agents it was); any other error passes through.
func withAgentWhy(err error) error {
	na, ok := errors.AsType[*poolctl.NoAgentError](err)
	if !ok {
		return err
	}
	a, ok := campaign.AttemptOf(logx.Home(), na.Agent)
	if !ok {
		return err
	}
	return fmt.Errorf("%w\n%s", err, agentWhy(a, na.Pool, time.Now()))
}

// agentWhy says where the attempt that ran as an agent is now, for a
// lookup of it in pool.
func agentWhy(a campaign.Attempt, pool string, now time.Time) string {
	us := a.State
	what := fmt.Sprintf("attempt %d of unit %s in campaign %s", a.N, a.Unit, a.Campaign)
	switch {
	case a.Pool != pool:
		return fmt.Sprintf("it is %s, which runs in pool %s, not %s", what, a.Pool, pool)
	case a.Running() && us.Box == campaign.LocalBox:
		return "it is " + what + ", which runs on this machine, not in the pool"
	case a.Running():
		return fmt.Sprintf("it is %s, started %s ago in %s, but that pod is no longer one of the pool's sandboxes", what, span(now.Sub(us.Started)), us.Box)
	case us.State == campaign.Running:
		return fmt.Sprintf("it was %s and has ended: the unit now runs attempt %d, as %s", what, us.Attempts, us.Agent)
	case us.State == campaign.Done:
		return fmt.Sprintf("it was %s and has ended: the unit is done (lattice campaign results %s %s prints its answer)", what, a.Campaign, a.Unit)
	case us.State == campaign.Failed:
		return fmt.Sprintf("it was %s and has ended: the unit failed (lattice campaign status %s says why)", what, a.Campaign)
	}
	return fmt.Sprintf("it was %s and has ended: the unit waits to run again", what)
}
