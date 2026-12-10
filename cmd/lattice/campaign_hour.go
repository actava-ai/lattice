package main

import (
	"fmt"
	"io"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/e2bx"
	"github.com/actava-ai/lattice/internal/pool"
)

// hobbyWarning is the line a campaign on an E2B Hobby pool starts with.
const hobbyWarning = "E2B Hobby runs each sandbox for at most an hour: this campaign stops starting units at 55 minutes and brings home what is done."

// hobbyDeadline is the deadline of a campaign on an E2B Hobby pool: its
// sandboxes end an hour after its hub started, or after now when the hub's
// start is not known; ok false on any other pool.
func hobbyDeadline(cfg pool.Config, hub time.Time, known bool, now time.Time) (campaign.Deadline, bool) {
	if cfg.Provider != pool.ProviderE2B || cfg.E2BPlan != pool.E2BHobby {
		return campaign.Deadline{}, false
	}
	start := now
	if known && hub.Before(now) {
		start = hub
	}
	return campaign.DeadlineAt("E2B Hobby hour", start.Add(e2bx.Plans[pool.E2BHobby].MaxLife)), true
}

// startHour gives r its hour on an E2B Hobby pool and says so.
func startHour(r *campaign.Runner, cfg pool.Config, hub time.Time, known bool, out io.Writer) {
	d, ok := hobbyDeadline(cfg, hub, known, time.Now())
	if !ok {
		return
	}
	r.Deadline = d
	fmt.Fprintln(out, hobbyWarning)
}
