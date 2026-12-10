package main

// Local agents in the grid: the agents `lattice spawn` started on
// this machine, outside any campaign, are one cell on the grid's home and
// open into a view of their own, a cell each, as a campaign's units do.
// With `lattice up` on its way out, this is where they are seen.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/board"
	"github.com/actava-ai/lattice/internal/gridview"
	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/status"
)

// localCell is the home's cell for the local agents.
const localCell = "local agents"

// localCellState maps an agent's status onto the grid's cell states.
var localCellState = map[string]string{
	string(status.Working): gridview.Working, string(status.Starting): gridview.Queued,
	string(status.Waiting): gridview.Waiting, string(status.Error): gridview.Failed,
	string(status.Stuck): gridview.Retrying, string(status.Idle): gridview.Idle,
	string(status.Parked): gridview.Idle, string(status.Queued): gridview.Queued,
	string(status.Gone): gridview.Skipped, string(status.Unknown): gridview.Idle,
}

// localAgents is every agent on this machine's board, by attention: those
// waiting on the user first.
func localAgents(f *lattice.Lattice) []*board.Agent {
	if f == nil {
		return nil
	}
	as, err := f.Refresh()
	if err != nil {
		return nil
	}
	as = slices.DeleteFunc(slices.Clone(as), func(a *board.Agent) bool { return a.WhereName() != "local" })
	slices.SortStableFunc(as, func(a, b *board.Agent) int {
		return strings.Compare(rankOf(a), rankOf(b))
	})
	return as
}

// rankOf orders agents by the cell state they show, most urgent first.
func rankOf(a *board.Agent) string {
	return fmt.Sprintf("%02d %s", slices.Index(gridview.Order, cellState(a)), a.Name)
}

func cellState(a *board.Agent) string {
	if s, ok := localCellState[a.Status]; ok {
		return s
	}
	return gridview.Idle
}

// localHomeCell is the home's cell summing up the local agents; false when
// none is still there. A gone agent is left to lattice ls: a new grid does not
// open on a cell of agents that ended days ago.
func localHomeCell(as []*board.Agent) (gridview.Cell, bool) {
	as = slices.DeleteFunc(slices.Clone(as), func(a *board.Agent) bool { return a.Status == string(status.Gone) })
	if len(as) == 0 {
		return gridview.Cell{}, false
	}
	count := map[string]int{}
	best, word := gridview.Queued, ""
	for _, a := range as {
		s := cellState(a)
		count[a.Status]++
		if slices.Index(gridview.Order, s) < slices.Index(gridview.Order, best) {
			best, word = s, a.Status // the agents' own word: "error", not the cell's "failed"
		}
	}
	parts := []string{counted(len(as), "agent")}
	for _, st := range []status.Status{status.Waiting, status.Working, status.Error, status.Idle} {
		if n := count[string(st)]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, st))
		}
	}
	return gridview.Cell{ID: localCell, State: best, Word: word, Line: strings.Join(parts, " · ")}, true
}

// agentTally is how many of as are in error, waiting, stuck and working:
// what the header's state weighs (gridview.Pulse).
type agentTally struct{ errors, waiting, stuck, working int }

func tallyAgents(as []*board.Agent) agentTally {
	var t agentTally
	for _, a := range as {
		switch status.Status(a.Status) {
		case status.Error:
			t.errors++
		case status.Waiting:
			t.waiting++
		case status.Stuck:
			t.stuck++
		case status.Working:
			t.working++
		}
	}
	return t
}

// pulse is the header's state and count for t.
func (t agentTally) pulse() (string, int) {
	return gridview.Pulse(t.errors, t.waiting, t.stuck, t.working)
}

// localSource is the view of the local agents.
type localSource struct{ f *lattice.Lattice }

func (s *localSource) Every() time.Duration { return 3 * time.Second }

func (s *localSource) Snapshot(context.Context) (gridview.Snapshot, error) {
	as := localAgents(s.f)
	snap := gridview.Snapshot{Taken: time.Now(), Title: fmt.Sprintf("Local agents · %d on this machine", len(as)), Noun: "agent",
		AlertsTitle: "Waiting or stuck"}
	count := map[string]int{}
	for _, a := range as {
		count[a.Status]++
		snap.Cells = append(snap.Cells, gridview.Cell{ID: a.Name, State: cellState(a), Line: a.LastLine, Agent: a.Name,
			Live: a.PaneID != "", Word: a.Status}) // no ⌂: every agent here is local
		if a.Status == string(status.Waiting) || a.Status == string(status.Error) || a.Status == string(status.Stuck) {
			snap.Alerts = append(snap.Alerts, gridview.Item{Unit: a.Name, State: cellState(a), At: a.StatusSince, Text: a.Status + ": " + a.LastLine})
		}
	}
	snap.State, snap.Count = tallyAgents(as).pulse()
	if len(as) == 0 {
		snap.Title = "No local agents: lattice spawn starts one, or ask the Claude on the left"
	}
	for _, st := range []status.Status{status.Working, status.Waiting, status.Idle} {
		snap.Stats = append(snap.Stats, gridview.Stat{Label: strings.ToUpper(string(st[:1])) + string(st[1:]), Value: gridview.Count(count[string(st)])})
	}
	snap.Stats = append([]gridview.Stat{{Label: "Agents", Value: gridview.Count(len(as))}}, snap.Stats...)
	snap.Facts = localFacts(len(as), count) // a pane too narrow for the cards says them in words
	return snap, nil
}

// localFacts are the local agents' numbers in words: how many, then each
// state that is not zero.
func localFacts(n int, count map[string]int) []string {
	facts := []string{counted(n, "agent")}
	for _, st := range []status.Status{status.Working, status.Waiting, status.Error, status.Stuck, status.Idle} {
		if c := count[string(st)]; c > 0 {
			facts = append(facts, gridview.Count(c)+" "+string(st))
		}
	}
	return facts
}

func (s *localSource) Detail(_ context.Context, name string) (gridview.Detail, error) {
	for _, a := range localAgents(s.f) {
		if a.Name != name {
			continue
		}
		d := gridview.Detail{Agent: a.Name, Live: a.PaneID != "", FilesTitle: "its screen", Lines: []string{
			fmt.Sprintf("%s for %s · %s · %s", a.Status, time.Since(a.StatusSince).Round(time.Second), a.Profile, a.Dir),
		}}
		if text, err := s.f.Peek(a.Name, 20); err == nil {
			d.Files = strings.Split(strings.TrimRight(text, "\n"), "\n")
		}
		return d, nil
	}
	return gridview.Detail{}, fmt.Errorf("no local agent %s", name)
}

func (s *localSource) Peek(_ context.Context, name string) (string, error) { return s.f.Peek(name, 60) }

// Attach moves this terminal to the agent's own pane on lattice's tmux server;
// Alt-g there brings it back (gridBackCmd). The grid is kept first: left with
// no client, it would close (destroy-unattached).
func (s *localSource) Attach(name string) *exec.Cmd {
	for _, a := range localAgents(s.f) {
		if a.Name == name && a.PaneID != "" && os.Getenv("TMUX") != "" {
			args := append([]string{"-L", lattice.Socket}, gridAttachArgs(a.PaneID)...)
			return exec.Command("tmux", args...) //nolint:noctx // tea.ExecProcess owns it; switch-client returns at once
		}
	}
	return nil
}

// gridAttachArgs is tmux's argv, run from the dashboard's pane, that keeps
// the grid, notes it on the agent's session for the way back, and switches
// this client to the agent's pane.
func gridAttachArgs(pane string) []string {
	return gridKeepThen(append(append(gridNoteReturn(pane), ";"), "switch-client", "-t", pane)...)
}

// errNoLocal is what opening the local cell says with no lattice to read.
var errNoLocal = errors.New("no local agents to show")
