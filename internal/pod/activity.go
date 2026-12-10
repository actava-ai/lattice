package pod

// A unit between turns: headless Claude ended a turn and stays
// up for background work it started. What its tree does says whether that
// work runs (Background), or has not run for StallAfter (Stalled: the work
// died or never started, and the agent waits forever). A unit that exits 0
// with no answer in its folder says so (NoAnswer).

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// What a unit between turns does, by Turn.
const (
	InTurn     = ""           // in a turn, between turns for less than StallAfter, or not watched
	Background = "background" // between turns, its work busy
	Stalled    = "stalled"    // between turns, nothing has run under it for StallAfter
)

// StallAfter is how long a unit between turns may run nothing before it
// is stalled: long enough for Claude to take its next turn when its last
// background job ends.
const StallAfter = 5 * time.Minute

// BusyPct is the CPU (of one core) or GPU, in percent, at which a unit's
// work counts as busy; activePct is what keeps it from stalling.
const (
	BusyPct   = 5
	activePct = 1
)

// busy says work of kids processes using cpu and gpu percent uses at least
// pct of a core or a GPU.
func busy(kids, cpu, gpu, pct int) bool { return kids > 0 && (cpu >= pct || gpu >= pct) }

// Turn is what a unit's agent does between turns, from its status: a
// screen alone cannot tell, since a long tool call is quiet too. Time is
// counted on the pod's clock (Updated), so a laptop's clock cannot skew it.
func Turn(st pool.Status) string {
	if st.Line != BetweenTurns || !st.Watched {
		return InTurn
	}
	if busy(st.Kids, st.CPUPct, st.GPUPct, BusyPct) {
		return Background
	}
	if Quiet(st) >= StallAfter {
		return Stalled
	}
	return InTurn
}

// Quiet is how long a unit has been between turns with nothing running
// under it: since its work was last active, or since its screen stopped.
func Quiet(st pool.Status) time.Duration {
	since := st.Since
	if st.BusyAt.After(since) {
		since = st.BusyAt
	}
	return max(0, st.Updated.Sub(since))
}

// Doing is a unit's work as its cell says it: "python train.py, 340%
// CPU, GPU 92%"; without the process's name when the status names none.
func Doing(st pool.Status) string {
	use := Use(st)
	if st.Top != "" {
		use = append([]string{st.Top}, use...)
	}
	return strings.Join(use, ", ")
}

// Use is what a unit's work uses, the least telling first: how many
// processes when more than one, their CPU in percent of one core, and the
// GPU on a box with one.
func Use(st pool.Status) []string {
	var parts []string
	if st.Kids > 1 {
		parts = append(parts, fmt.Sprintf("%d processes", st.Kids))
	}
	parts = append(parts, fmt.Sprintf("%d%% CPU", st.CPUPct))
	if st.GPUPct > 0 || st.GPUMiB > 0 {
		parts = append(parts, fmt.Sprintf("GPU %d%%", st.GPUPct))
	}
	return parts
}

// watched records what runs under an agent in its status, and says
// whether that is worth a status write: its processes came or went, or
// its work turned busy or quiet. The rest rides on the next write.
func watched(st *pool.Status, t Tree, now time.Time) bool {
	changed := st.Watched != t.Watched || st.Kids != t.Kids ||
		busy(st.Kids, st.CPUPct, st.GPUPct, BusyPct) != busy(t.Kids, t.CPUPct, t.GPUPct, BusyPct)
	st.Watched, st.CPUPct, st.Kids, st.Top, st.GPUPct, st.GPUMiB = t.Watched, t.CPUPct, t.Kids, t.Top, t.GPUPct, t.GPUMiB
	if busy(t.Kids, t.CPUPct, t.GPUPct, activePct) {
		st.BusyAt = now
	}
	return changed
}

// answer says whether a unit left a Markdown file of its own at the top
// of its folder, the steer note not counted: answered,
// or none. Neither for an agent that is not a unit, which has no folder
// to check, and for a folder that cannot be read: unreadable is not
// empty, so the pod says nothing.
func (p *Pod) answer(a pool.Agent) (answered, none bool) {
	if a.Unit == "" {
		return false, false
	}
	dir := p.unitDir(a) // the agent's own: local on a mirrored pool
	es, err := os.ReadDir(dir)
	if err != nil {
		return false, errors.Is(err, fs.ErrNotExist)
	}
	for _, e := range es {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".md" && e.Name() != pool.SteerFile {
			return true, false
		}
	}
	return false, true
}
