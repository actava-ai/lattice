package main

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/gridview"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/termui"
)

// campaign ls and campaign status on a terminal; a pipe gets
// the lines it always had.

// stateWord is a campaign's state as a status word.
func stateWord(sum campaign.Summary) string {
	if sum.Paused && sum.State == "running" {
		return "paused"
	}
	return sum.State
}

// countsLine is what a campaign has done, zero counts left out:
// `8/8 done · 2 running · $0.08 of $2.00`.
func countsLine(o *termui.Out, sum campaign.Summary, extra ...string) string {
	parts := []string{fmt.Sprintf("%d/%d done", sum.Done, sum.Planned)}
	for _, c := range []struct {
		n    int
		word string
	}{{sum.Running, "running"}, {sum.Pending, "pending"}, {sum.Recovered, "recovered"}, {sum.Failed, "failed"}, {sum.Skipped, "skipped"}} {
		if c.n > 0 {
			parts = append(parts, strconv.Itoa(c.n)+" "+c.word)
		}
	}
	spend := gridview.Money(sum.SpentUSD) + " spent"
	if sum.BudgetUSD > 0 {
		spend = gridview.Money(sum.SpentUSD) + " of " + dollars(sum.BudgetUSD)
	}
	parts = append(parts, spend)
	for _, e := range extra {
		if e != "" {
			parts = append(parts, e)
		}
	}
	return strings.Join(parts, o.Sep())
}

// stoppedNote says why a campaign's runner stopped and how to resume it;
// "" while it runs.
func stoppedNote(id string, sum campaign.Summary, st *campaign.State) string {
	if sum.State != campaign.RunnerStopped {
		return ""
	}
	note := campaign.ResumeHint(id)
	if why := campaign.StartFailure(campaign.Dir(logx.Home(), id), st); why != "" {
		note = "its start failed: " + why + "; " + note
	}
	return strings.ReplaceAll(note, "`", "")
}

// headWidth is where a campaign's state sits at most: on a wide terminal
// it stays near the name rather than across the screen.
const headWidth = 80

// writeCampaignHead is `id · pool p` with the state at the right edge,
// then the counts, the pace and the watch rules.
func writeCampaignHead(w io.Writer, o *termui.Out, id string, spec campaign.Spec, sum campaign.Summary, st *campaign.State, f progressFacts) {
	left := o.Bold(id) + o.Dim(o.Sep()+"pool "+spec.Pool)
	right := o.Status(stateWord(sum))
	pad := max(min(o.Width, headWidth)-ansi.StringWidth(left)-ansi.StringWidth(right), 2)
	fmt.Fprintln(w, left+strings.Repeat(" ", pad)+right)
	pace := ""
	if sum.State == "running" {
		pace = f.pace
	}
	fmt.Fprintln(w, countsLine(o, sum, f.perUnit, pace))
	if note := stoppedNote(id, sum, st); note != "" {
		for _, l := range termui.Wrap(note, o.Width) {
			fmt.Fprintln(w, l)
		}
	}
	if rules := spec.WatchLine(); rules != "" {
		fmt.Fprintln(w, o.Dim("watch: "+rules))
	}
}

// writeUnitsRich is the units table: the ones not plainly done in a big
// campaign, at most 60.
func writeUnitsRich(w io.Writer, o *termui.Out, spec campaign.Spec, st *campaign.State) {
	t := termui.Table{Cols: []termui.Column{{Head: "unit"}, {Head: "state", Status: true}, {Head: "tries", Right: true},
		{Head: "fails", Right: true}, {Head: "spend", Right: true}, {Head: "note", Flex: true}}}
	more := 0
	for _, u := range spec.Units {
		us := st.Units[u.ID]
		if len(spec.Units) > 30 && us.State == campaign.Done && !us.Recovered() {
			continue
		}
		if len(t.Rows) == 60 {
			more++
			continue
		}
		t.Rows = append(t.Rows, []string{u.ID, us.State, strconv.Itoa(us.Attempts), strconv.Itoa(us.Fails), fmt.Sprintf("$%.3f", us.SpendUSD), oneLine(us.Note)})
	}
	if len(t.Rows) == 0 {
		return
	}
	fmt.Fprintln(w)
	fmt.Fprint(w, o.Render(t))
	if more > 0 {
		fmt.Fprintln(w, o.Dim(fmt.Sprintf("… and %d more", more)))
	}
}

// writeCampaignsRich is campaign ls: one row a campaign.
func writeCampaignsRich(w io.Writer, o *termui.Out, ids []string) {
	t := termui.Table{Cols: []termui.Column{{Head: "campaign"}, {Head: "pool"}, {Head: "state", Status: true},
		{Head: "done", Right: true}, {Head: "spend", Right: true}, {Head: "note", Flex: true}}}
	for _, id := range ids {
		spec, st, err := campaign.Current(logx.Home(), id)
		if err != nil {
			continue
		}
		sum := campaign.Status(logx.Home(), id, spec, st)
		note := stoppedNote(id, sum, st)
		if note == "" && sum.Failed > 0 {
			note = strconv.Itoa(sum.Failed) + " failed"
		}
		t.Rows = append(t.Rows, []string{id, spec.Pool, stateWord(sum), fmt.Sprintf("%d/%d", sum.Done, sum.Planned), gridview.Money(sum.SpentUSD), note})
	}
	if len(t.Rows) == 0 {
		fmt.Fprintln(w, "No campaigns yet. Start one: "+o.Accent("lattice campaign run <file>"))
		return
	}
	fmt.Fprint(w, o.Render(t))
}
