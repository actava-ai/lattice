package main

// A campaign's view as a lattice: its cells in bands, a band a
// group of units, ordered by campaign.Layers; each unit's cell carries
// what its tile and its record say (its findings, time, spend, attempt
// and needs), and each band its numbers. A done unit's line is its
// result: its representative finding, else its summary.md's headline.

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/findings"
	"github.com/actava-ai/lattice/internal/gridview"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/pool"
)

// unitBands is a campaign's cells and bands as one snapshot shows them.
type unitBands struct {
	cells  []gridview.Cell
	bands  []gridview.Band
	hollow []string // the done units that left no answer
	codex  int      // the units on Codex
}

// latticeOf lays the campaign's units out in their bands.
func (s *campaignSource) latticeOf(st *campaign.State, live map[string]pool.Status, fs []findings.Finding, state string, now time.Time) unitBands {
	var out unitBands
	high, found, counts := highUnits(fs), unitLines(fs), findingCounts(fs)
	units := make(map[string]campaign.Unit, len(s.spec.Units))
	for _, u := range s.spec.Units {
		units[u.ID] = u
	}
	ids := campaign.UnitIDs(s.spec)
	needs := newNeedWords(s.spec, st)
	for _, lb := range campaign.Layers(s.spec) {
		band := gridview.Band{Name: lb.Name, From: len(out.cells), N: len(lb.Units), Depth: lb.Depth, Bond: lb.Bond, Also: lb.Also}
		var first, last time.Time
		for _, id := range lb.Units {
			u, us := units[id], st.Units[id]
			line := s.unitLine(id, us, live, found)
			switch {
			case us.State == campaign.Pending && us.Fails == 0 && state == "running":
				line = queuedWhy(s.spec, st, u, ids, now)
			case us.State == campaign.Pending && us.Fails == 0:
				line = needs.notRun(u, state)
			}
			cell := gridview.Cell{
				ID: id, State: unitCell(us, live, high[id], noAnswer(us, line, found[id])),
				Line: line, Agent: us.Agent, Live: us.State == campaign.Running,
				Local: us.Box == campaign.LocalBox, Use: unitUse(us, live[us.Agent]),
			}
			if cell.State == gridview.Hollow {
				out.hollow = append(out.hollow, id)
			}
			if cell.State == gridview.Queued && state != "running" { // the legend says so too
				cell.Word = notRunWord
			}
			if isCodex(u) { // Claude is the default; only a Codex unit says its tool
				cell.Line, out.codex = "codex · "+cell.Line, out.codex+1
			}
			cell.Ran, cell.Limit, cell.Over = unitClock(u, us, now)
			cell.Unit = s.unitInfo(u, us, counts[id], needs.words(u), now)
			out.cells = append(out.cells, cell)
			band.Findings += counts[id]
			band.Spent += us.SpendUSD
			switch us.State {
			case campaign.Done:
				band.Done++
			case campaign.Failed:
				band.Failed++
			}
			start := us.First // its first attempt's: a retry does not shorten the band
			if start.IsZero() {
				start = us.Started
			}
			if !start.IsZero() && (first.IsZero() || start.Before(first)) {
				first = start
			}
			end := us.Ended
			if us.State == campaign.Running {
				end = now
			}
			if end.After(last) {
				last = end
			}
		}
		if !first.IsZero() && last.After(first) {
			band.Ran = last.Sub(first)
		}
		out.bands = append(out.bands, band)
	}
	return out
}

// unitInfo is what a unit's tile and record say beyond its line.
func (s *campaignSource) unitInfo(u campaign.Unit, us campaign.UnitState, found int, needs string, now time.Time) *gridview.UnitInfo {
	info := &gridview.UnitInfo{Group: u.Group, Item: u.Item, Attempt: us.Attempts, Attempts: u.Retries + 1,
		Findings: found, Spent: us.SpendUSD, Ended: us.Ended, Needs: u.Needs, NeedsText: needs}
	switch {
	case us.State == campaign.Running && !us.Started.IsZero():
		info.Ran = now.Sub(us.Started)
	case !us.Started.IsZero() && us.Ended.After(us.Started):
		info.Ran = us.Ended.Sub(us.Started)
	}
	if us.State == campaign.Done && len(s.spec.Units) <= cellLines {
		info.Wrote = wroteFiles(filepath.Join(campaign.ResultsDir(logx.Home(), s.id), u.ID))
	}
	return info
}

// notRunWord is the word of a unit an ended campaign never ran: the
// legend counts it so, not as queued.
const notRunWord = "not run"

// findingCounts is each unit's findings, withdrawn ones too: the Results
// table's n and a tile's ★N.
func findingCounts(fs []findings.Finding) map[string]int {
	n := map[string]int{}
	for _, f := range fs {
		n[f.Unit]++
	}
	return n
}

// needWords says a unit's needs in words, once a group: a group's units
// share their needs, so a 5000-unit group is worded once.
type needWords struct {
	spec   campaign.Spec
	st     *campaign.State
	group  map[string]string // a unit's group
	size   map[string]int    // a group's units
	said   map[string]string // a group's words
	notRan map[string]string // a group's "not run" line
}

func newNeedWords(spec campaign.Spec, st *campaign.State) *needWords {
	w := &needWords{spec: spec, st: st, group: map[string]string{}, size: map[string]int{}, said: map[string]string{}, notRan: map[string]string{}}
	for _, u := range spec.Units {
		g := cmp.Or(u.Group, u.ID)
		w.group[u.ID] = g
		w.size[g]++
	}
	return w
}

// words is "needs 9 research, all done", "needs prep", "needs 200 fetch,
// 118 done", "needs 40 migrate, 6 failed"; "" for a unit that needs
// nothing.
func (w *needWords) words(u campaign.Unit) string {
	if len(u.Needs) == 0 {
		return ""
	}
	g := w.group[u.ID]
	if said, ok := w.said[g]; ok {
		return said
	}
	var order []string
	per := map[string]int{}
	done, failed := 0, 0
	for _, n := range u.Needs {
		h := w.group[n]
		if per[h] == 0 {
			order = append(order, h)
		}
		per[h]++
		switch w.st.Units[n].State {
		case campaign.Done:
			done++
		case campaign.Failed, campaign.Skipped:
			failed++
		}
	}
	names := make([]string, 0, len(order))
	for _, h := range order {
		switch {
		case per[h] == 1 && w.size[h] == 1:
			names = append(names, h)
		case per[h] == 1:
			names = append(names, u.Needs[slices.IndexFunc(u.Needs, func(n string) bool { return w.group[n] == h })])
		default:
			names = append(names, fmt.Sprintf("%d %s", per[h], h))
		}
	}
	text := "needs " + strings.Join(names, " and ")
	switch {
	case len(u.Needs) == 1 && failed > 0:
		text += ", which failed"
	case len(u.Needs) == 1 && done == 0:
		text += ", not done yet"
	case len(u.Needs) == 1:
	case done == len(u.Needs):
		text += ", all done"
	case failed > 0:
		text += fmt.Sprintf(", %d failed", failed)
	default:
		text += fmt.Sprintf(", %d done", done)
	}
	w.said[g] = text
	return text
}

// notRun is the line of a unit an ended campaign never ran: why not, as
// far as the log says.
func (w *needWords) notRun(u campaign.Unit, state string) string {
	g := w.group[u.ID]
	if line, ok := w.notRan[g]; ok {
		return line
	}
	failed := 0
	for _, n := range u.Needs {
		if s := w.st.Units[n].State; s == campaign.Failed || s == campaign.Skipped {
			failed++
		}
	}
	line := "not run"
	switch {
	case failed > 0 && len(u.Needs) == 1:
		line = "not run: " + u.Needs[0] + " failed"
	case failed > 0:
		line = fmt.Sprintf("not run: %d of its %d needs failed", failed, len(u.Needs))
	case state == "stopped":
		line = "not run: the campaign was stopped"
	case state == "budget":
		line = "not run: the campaign stopped at its budget"
	case strings.HasPrefix(state, "stopped: "):
		line = "not run: " + strings.TrimPrefix(state, "stopped: ")
	}
	if failed > 0 && w.spec.OnFail == "stop" {
		line += ", and on_fail is stop"
	}
	w.notRan[g] = line
	return line
}

// noReport says why an ended campaign has no report: what was to write it
// did not run, failed or wrote nothing.
func (s *campaignSource) noReport(st *campaign.State) string {
	finals := s.spec.Finals()
	if len(finals) == 0 {
		return "no report: no unit combines the others"
	}
	if _, err := os.Stat(campaign.ResultsDir(logx.Home(), s.id)); err != nil {
		return "no report: the results have not come home"
	}
	if len(finals) == 1 {
		f := finals[0]
		switch st.Units[f].State {
		case campaign.Failed:
			return "no report: " + f + ", the unit that combines the others, failed"
		case campaign.Done:
			return "no report: " + f + ", the unit that combines the others, wrote nothing to report"
		}
		return "no report: " + f + ", the unit that combines the others, did not run"
	}
	left := 0
	for _, f := range finals {
		if st.Units[f].State != campaign.Done {
			left++
		}
	}
	if left > 0 {
		return fmt.Sprintf("no report: %d of the %d units that combine the others did not finish", left, len(finals))
	}
	return "no report: the units that combine the others wrote nothing to report"
}
