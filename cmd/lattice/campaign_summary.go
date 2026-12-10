package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/gridview"
	"github.com/actava-ai/lattice/internal/logx"
)

// endedOutcome is an ended campaign's outcome, in place of the view's
// cards, as a lab record says it: n, how many of the units that
// ended succeeded with a 95% Wilson interval (from five), its findings,
// what it cost and a unit, how long it ran and when it ended. hollow
// counts the done units that left no answer. The view fits it
// to its width; endedSummary is it whole.
func endedOutcome(sum campaign.Summary, hollow int, evs []campaign.Event, found int, now time.Time) gridview.Outcome {
	o := gridview.Outcome{N: sum.Planned, Done: sum.Done, Ended: sum.Done + sum.Failed, Hollow: hollow, Skipped: sum.Skipped,
		Findings: found, Spent: sum.SpentUSD, Budget: sum.BudgetUSD}
	if len(evs) > 0 {
		start, end := evs[0].At, evs[len(evs)-1].At
		o.Ran, o.At = end.Sub(start), clock(end, now)
	}
	return o
}

// endedSummary is endedOutcome on one line, whole.
func endedSummary(sum campaign.Summary, hollow int, evs []campaign.Event, found int, now time.Time) string {
	return endedOutcome(sum, hollow, evs, found, now).Text()
}

// clock is t as the time of day, with the date when it is not today.
func clock(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	if t.YearDay() == now.YearDay() && t.Year() == now.Year() {
		return t.Format("15:04")
	}
	return t.Format("Jan 2 15:04")
}

// span is a run time: 40 s, 16 min, 2 h 05 min.
func span(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()+0.5))
	}
	return fmt.Sprintf("%d h %02d min", int(d.Hours()), int(d.Minutes())%60)
}

// reportPath is campaign id's REPORT.md, written when its final units end.
func reportPath(id string) string {
	return filepath.Join(campaign.ResultsDir(logx.Home(), id), campaign.ReportFile)
}

// reportTitle is the campaign's report's title, for the view's report
// line: without control characters or markdown marks; "" while it has no
// report.
func (s *campaignSource) reportTitle() string {
	title := campaign.ReportTitle(campaign.ResultsDir(logx.Home(), s.id))
	title = strings.NewReplacer("**", "", "__", "", "`", "").Replace(gridview.StripControl(title))
	return strings.Join(strings.Fields(title), " ")
}

// Report is the campaign's REPORT.md, for the view's reader (R).
func (s *campaignSource) Report(context.Context) (string, error) {
	b, err := os.ReadFile(reportPath(s.id))
	if err != nil {
		return "", fmt.Errorf("read the report: %w", err)
	}
	return string(b), nil
}

// runningCard is how many units run now, and how many of them on this
// laptop when any do.
func runningCard(st *campaign.State) string {
	n, here := 0, 0
	for _, us := range st.Units {
		if us.State == campaign.Running {
			n++
			if us.Box == campaign.LocalBox {
				here++
			}
		}
	}
	if here == 0 {
		return fmt.Sprint(n)
	}
	return fmt.Sprintf("%d, %d local", n, here)
}
