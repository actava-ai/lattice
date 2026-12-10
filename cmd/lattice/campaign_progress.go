package main

// A running campaign says how it is going: how far, how
// much and when, in its cards on a wide screen and in the progress lines
// that stand in for them under 160 columns, built from the same numbers
// so a click on either filters alike; its pace from the last 10
// minutes; and what holds it back, in the header.

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/gridview"
)

// campaignStats are a campaign's cards and, while it runs, its progress
// lines: Done, Running, Failed, No result (the done units that left no
// answer, only when there are any), Spend and, while it has a
// pace and starts new units, Ends. held says nothing starts new units
// (paused, or no runner): nothing would make an end time true. Units by
// state are counted by the legend alone.
func campaignStats(sum campaign.Summary, hollow int, st *campaign.State, evs []campaign.Event, held bool, now time.Time) ([]gridview.Stat, *gridview.Progress) {
	done := gridview.Stat{Label: "Done", Value: gridview.Count(sum.Done) + " of " + gridview.Count(sum.Planned), States: []string{gridview.Done, gridview.Recovered, gridview.Found, gridview.Hollow}}
	running := gridview.Stat{Label: "Running", Value: runningCard(st), States: []string{gridview.Working, gridview.Background, gridview.Idle, gridview.Waiting, gridview.Stalled}}
	stats := []gridview.Stat{done, running, {Label: "Failed", Value: gridview.Count(sum.Failed), States: []string{gridview.Failed}}}
	if hollow > 0 {
		stats = append(stats, gridview.Stat{Label: "No result", Value: gridview.Count(hollow), States: []string{gridview.Hollow}})
	}
	f := factsOf(sum, st, evs, held, now)
	stats = append(stats, gridview.Stat{Label: "Spend", Value: f.spend, Warn: f.heading, Note: f.perUnit})
	if f.ends != "" {
		stats = append(stats, gridview.Stat{Label: "Ends", Value: f.ends, Note: f.pace})
	}
	if sum.State != "running" {
		return stats, nil
	}
	return stats, &gridview.Progress{
		Planned: sum.Planned, Done: sum.Done, Failed: sum.Failed, Skipped: sum.Skipped, Running: sum.Running, Queued: sum.Pending,
		Finished: done, Active: running,
		Spend: f.spend, Heading: f.heading, Ends: f.ends,
	}
}

// progressFacts are a campaign's money and time in words: what it spent
// of its budget ("$71.30 of $150", "$71.30 spent" with none) and a unit
// ("$1.93 a unit"); and, from the last 10 minutes when at least two units
// ended in them, its pace ("6 units in 10 min"), when it should end
// ("about 16:20") and, only when that would pass the budget, the spend it
// heads for ("heading for $163").
type progressFacts struct {
	spend, heading, perUnit string
	pace, ends              string
}

// factsOf reads the facts at now. Held (paused, or no runner), nothing
// would make the spend at its end or its end time true: neither is said.
func factsOf(sum campaign.Summary, st *campaign.State, evs []campaign.Event, held bool, now time.Time) progressFacts {
	f := progressFacts{spend: gridview.Money(sum.SpentUSD) + " spent"}
	if sum.BudgetUSD > 0 {
		f.spend = gridview.Money(sum.SpentUSD) + " of " + dollars(sum.BudgetUSD)
	}
	if sum.Done > 0 {
		f.perUnit = gridview.Money(sum.SpentUSD/float64(sum.Done)) + " a unit"
	}
	p, ok := campaign.PaceOf(evs, st, now)
	if !ok {
		return f
	}
	f.pace = unitsWord(p.Per(campaign.PaceWindow)) + " in 10 min"
	if left := sum.Running + sum.Pending; left > 0 && !held {
		f.ends = "about " + clock(p.ETA(left, now), now)
		if end := p.AtEnd(sum.SpentUSD, left); sum.BudgetUSD > 0 && end > sum.BudgetUSD {
			f.heading = "heading for " + dollars(end)
		}
	}
	return f
}

// dollars is v to the dollar ("$91", "$1,250"), with cents under $10.
func dollars(v float64) string {
	if v < 10 {
		return gridview.Money(v)
	}
	return "$" + gridview.Count(int(math.Round(v)))
}

// unitsWord is a number of units: "6 units", "1 unit", "0.4 units".
func unitsWord(n float64) string {
	switch r := math.Round(n); {
	case n < 0.95:
		return fmt.Sprintf("%.1f units", n)
	case r == 1:
		return "1 unit"
	default:
		return gridview.Count(int(r)) + " units"
	}
}

// stateNote is what holds a running campaign back, for the header: a pause
// (held: no new units start); a ceiling or the runner's rate-limit brake
// (runner.json in its dir) when either limits how many run at once; and
// the accounts a rate limit braked.
func stateNote(dir string, st *campaign.State, running int) (note string, held bool) {
	if st.Paused {
		return "paused, no new starts", true
	}
	b, _ := campaign.ReadBeat(dir) // none: no brake
	limit, braked := st.Ceiling, false
	if b.Cap > 0 && (limit == 0 || b.Cap <= limit) {
		limit, braked = b.Cap, true
	}
	var notes []string
	if limit > 0 {
		why := ""
		if braked {
			why = ", halved after a rate limit"
		}
		notes = append(notes, fmt.Sprintf("%d at once (cap %d%s)", running, limit, why))
	}
	switch n := len(b.Braked); {
	case n > 2:
		notes = append(notes, fmt.Sprintf("%d accounts halved after a rate limit", n))
	case n > 0:
		notes = append(notes, strings.Join(b.Braked, ", ")+" halved after a rate limit")
	}
	return strings.Join(notes, " · "), false
}
