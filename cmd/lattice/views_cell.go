package main

// A unit's cell says what it is really doing: between turns its
// agent's background work runs (▷) or nothing has run for minutes (⧗),
// and a unit that ended done without an answer is told from one that left
// one (□).

import (
	"fmt"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/gridview"
	"github.com/actava-ai/lattice/internal/pod"
	"github.com/actava-ai/lattice/internal/pool"
)

// unitCell is a unit's cell: its campaign state, sharpened by what its
// running agent shows and does, by a discovery flagged high, and, done,
// by whether it left an answer (hollow).
func unitCell(us campaign.UnitState, live map[string]pool.Status, high, hollow bool) string {
	switch us.State {
	case campaign.Done:
		switch {
		case high:
			return gridview.Found
		case hollow:
			return gridview.Hollow
		case us.Recovered():
			return gridview.Recovered
		}
		return gridview.Done
	case campaign.Running:
		st, ok := live[us.Agent]
		switch {
		case ok && (st.State == pool.Waiting || st.State == pool.Error):
			return gridview.Waiting
		case !ok:
			return gridview.Working
		}
		// Headless Claude ended a turn and stays up for background work it
		// started: its tree says whether that work runs. A quiet screen
		// alone is not this: a long tool call is quiet too.
		switch pod.Turn(st) {
		case pod.Background:
			return gridview.Background
		case pod.Stalled:
			return gridview.Stalled
		}
		return gridview.Working
	case campaign.Pending:
		if us.Fails > 0 {
			return gridview.Retrying
		}
		return gridview.Queued
	case campaign.Failed:
		return gridview.Failed
	case campaign.Skipped:
		return gridview.Skipped
	}
	return gridview.Queued
}

// noAnswer says a done unit left no answer: its pod saw no Markdown of its
// own in its folder as its latest attempt ended, or, for a unit that
// ended before lattice recorded that, its results came home without one.
// A finding is an answer too.
func noAnswer(us campaign.UnitState, line, finding string) bool {
	return us.State == campaign.Done && finding == "" && (us.NoAnswer || !us.Checked && line == noSummary)
}

// unitClock is how long a running unit's attempt has run ("41m"), the
// time it is given when it has a limit ("2h"), and whether it has run
// past it: its cell shows them.
func unitClock(u campaign.Unit, us campaign.UnitState, now time.Time) (ran, limit string, over bool) {
	if us.State != campaign.Running || us.Started.IsZero() {
		return "", "", false
	}
	if u.Time > 0 {
		limit = campaign.Span(u.Time)
	}
	_, over = campaign.Overtime(u, us, now)
	return campaign.Span(max(0, now.Sub(us.Started))), limit, over
}

// unitUse is what runs under a running unit's agent, as its tile's border
// says it, the least telling first ("3 processes, 340% CPU, GPU 92%");
// "" when its pod does not watch its processes (the Mac) or it has none.
func unitUse(us campaign.UnitState, st pool.Status) string {
	if us.State != campaign.Running || !st.Watched || st.Kids == 0 {
		return ""
	}
	return strings.Join(pod.Use(st), ", ")
}

// unitNowLine is the line under a running unit's state line in its view:
// how long it has run, and what runs under its agent, "41m of 2h. Under
// it now: python train.py, 3 processes, 340% CPU, GPU 92%".
func unitNowLine(u campaign.Unit, us campaign.UnitState, st pool.Status, now time.Time) string {
	line, limit, _ := unitClock(u, us, now)
	if limit != "" {
		line += " of " + limit
	}
	use := unitUse(us, st)
	if use == "" {
		return line
	}
	if st.Top != "" {
		use = st.Top + ", " + use
	}
	if line == "" {
		return "Under it now: " + use
	}
	return line + ". Under it now: " + use
}

// runningLine is a running unit's line: its agent's last screen line, or
// between turns what runs under it, or how long nothing has.
func runningLine(st pool.Status) string {
	switch pod.Turn(st) {
	case pod.Background:
		return pod.Doing(st)
	case pod.Stalled:
		return fmt.Sprintf("between turns, nothing has run for %d min", int(pod.Quiet(st).Minutes()))
	}
	return st.Line
}

// hollowItems is the Failed list's line for the units that ended without
// a result: one line for them all, as a cause groups failed units, so
// they can be found and run again.
func hollowItems(units []string) []gridview.Item {
	if len(units) == 0 {
		return nil
	}
	it := gridview.Item{Unit: units[0], State: gridview.Hollow, Text: "ended without a result", Group: "hollow"}
	if len(units) > 1 {
		it.Units = units
	}
	return []gridview.Item{it}
}

// alertsTitle heads the list of units that need a look: "Failed" as before,
// and when units ended without a result it says so, since those
// did not fail.
func alertsTitle(failed, hollow int) string {
	switch {
	case hollow == 0:
		return "Failed"
	case failed == 0:
		return "No result"
	}
	return "Failed or no result"
}
