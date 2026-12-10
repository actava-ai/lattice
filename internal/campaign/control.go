package campaign

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
	"github.com/actava-ai/lattice/internal/sysx"
)

// Steering a running campaign: pause, resume and scale are
// events appended to its log from another process, which the runner
// applies at the top of its next step; a note to one unit is a file in that
// unit's folder, which its agent is told to read.

// ErrRunnerAlive is HoldRunner's answer when another process drives the
// campaign.
var ErrRunnerAlive = errors.New("a runner already drives this campaign")

// runnerLock names, in a campaign's dir, the file its runner holds locked
// while it runs: the lock goes when the process does, however it ends.
const runnerLock = "runner.lock"

// lockWait is how long HoldRunner waits out a lock held for a moment, by
// RunnerAlive's probe.
const lockWait = time.Second

// HoldRunner marks this process as campaign id's one runner until release
// is called or it exits; ErrRunnerAlive when another holds it.
func HoldRunner(home, id string) (release func(), err error) {
	f, err := os.OpenFile(filepath.Join(Dir(home, id), runnerLock), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("campaign %s: runner lock: %w", id, err)
	}
	for deadline := time.Now().Add(lockWait); ; time.Sleep(50 * time.Millisecond) {
		err = sysx.Flock(f, sysx.LockEx|sysx.LockNB)
		if err == nil {
			return func() { sysx.Unlock(f); f.Close() }, nil
		}
		if !sysx.LockBusy(err) {
			f.Close()
			return nil, fmt.Errorf("campaign %s: runner lock: %w", id, err)
		}
		if time.Now().After(deadline) {
			f.Close()
			return nil, fmt.Errorf("campaign %s: %w", id, ErrRunnerAlive)
		}
	}
}

// RunnerAlive says whether a process drives campaign id now. Its probe is
// a shared lock, which a runner's exclusive one refuses; a runner starting
// meanwhile waits it out (HoldRunner).
func RunnerAlive(home, id string) bool {
	f, err := os.OpenFile(filepath.Join(Dir(home, id), runnerLock), os.O_RDONLY, 0)
	if err != nil {
		return false // no lock file: no runner has ever held it
	}
	defer f.Close()
	if err := sysx.Flock(f, sysx.LockSh|sysx.LockNB); err != nil {
		return sysx.LockBusy(err)
	}
	sysx.Unlock(f)
	return false
}

// Control appends one control event to campaign id's log, refusing a
// campaign that has ended.
func Control(home, id string, e Event) (*State, error) {
	s, log, err := Load(home, id)
	if err != nil {
		return nil, err
	}
	evs, err := log.Read()
	if err != nil {
		return nil, err
	}
	st := Replay(s, evs)
	if Finished(st) {
		return st, fmt.Errorf("campaign %s has ended (%s)", id, Summarize(s, st).State)
	}
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	if err := log.Append(e); err != nil {
		return st, err
	}
	st.Apply(e)
	return st, nil
}

// ParseScale reads `scale`'s argument: n sets the ceiling (0: none), +n
// and -n move it from the current ceiling, or from the attempts running
// now when there is none. A move never lands below 1: pause stops starts.
func ParseScale(arg string, st *State) (int, error) {
	n, err := strconv.Atoi(arg)
	if err != nil {
		return 0, fmt.Errorf("scale %q: a number of agents (80), or a change (+20, -10)", arg)
	}
	if !strings.HasPrefix(arg, "+") && !strings.HasPrefix(arg, "-") {
		return n, nil
	}
	base := st.Ceiling
	if base == 0 {
		base = Counts(st)[Running]
	}
	return max(1, base+n), nil
}

// SteerFile is the note a unit's agent is told to read: what the person
// running the campaign said to it with `lattice campaign send`.
const SteerFile = pool.SteerFile

// SteerPath is unit's note under root (the volume, or the laptop's copy).
func SteerPath(root, id, unit string) string {
	return filepath.Join(root, strings.TrimPrefix(pool.UnitDir(id, unit), pool.Root), SteerFile)
}

// SteerTarget is unit's running attempt, which a note can reach: an
// error says why not when it is not running or runs a shell line.
func SteerTarget(s Spec, st *State, unit string) (UnitState, error) {
	us, ok := st.Units[unit]
	if !ok {
		return us, fmt.Errorf("no unit %s in this campaign", unit)
	}
	if us.State != Running {
		return us, fmt.Errorf("unit %s is %s; nothing to steer", unit, us.State)
	}
	for _, u := range s.Units {
		if u.ID == unit && u.Cmd != "" {
			return us, fmt.Errorf("unit %s runs a shell command, which reads no notes; nothing to steer", unit)
		}
	}
	return us, nil
}

// SteerNote is one message as it is added to a unit's note.
func SteerNote(text string, at time.Time) string {
	return fmt.Sprintf("\n## %s, from the person running this campaign\n\n%s\n", at.UTC().Format("2006-01-02 15:04 UTC"), strings.TrimSpace(text))
}

// AppendSteer adds a note to path in a folder that exists: the unit's
// folder belongs to its agent, and is never made here.
func AppendSteer(path, note string) error {
	if _, err := os.Stat(filepath.Dir(path)); err != nil {
		return fmt.Errorf("steer: the unit's folder is not there yet: %w", err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("steer: %w", err)
	}
	if _, err := f.WriteString(note); err != nil {
		f.Close()
		return fmt.Errorf("steer: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("steer: %w", err)
	}
	return nil
}

// LocalRoot is where the laptop's box keeps campaign id's files, its
// stand-in for the volume.
func LocalRoot(home, id string) string { return filepath.Join(home, "local", id) }

// Pause stops campaign id starting attempts; running ones go on.
func Pause(home, id string) (string, error) {
	if _, err := Control(home, id, Event{Ev: EvPaused}); err != nil {
		return "", err
	}
	if !RunnerAlive(home, id) {
		return fmt.Sprintf("campaign %s paused; no runner drives it now, and resume starts one and allows starts again", id), nil
	}
	return fmt.Sprintf("campaign %s paused: no new attempts start, and running ones go on to their end; resume allows starts again", id), nil
}

// Unpause lets a paused campaign start attempts again; it says so, or
// that it was not paused. A campaign no runner drives needs one started
// too, which is the caller's (resume does both).
func Unpause(home, id string) (string, error) {
	_, st, err := Current(home, id)
	if err != nil {
		return "", err
	}
	if !st.Paused {
		return fmt.Sprintf("campaign %s is not paused; nothing to resume", id), nil
	}
	if _, err := Control(home, id, Event{Ev: EvResumed}); err != nil {
		return "", err
	}
	return fmt.Sprintf("campaign %s resumed: new attempts start again from its runner's next step", id), nil
}

// Scale sets campaign id's ceiling from arg (n, +n or -n; ParseScale).
func Scale(home, id, arg string) (string, error) {
	_, st, err := Current(home, id)
	if err != nil {
		return "", err
	}
	n, err := ParseScale(arg, st)
	if err != nil {
		return "", err
	}
	if _, err := Control(home, id, Event{Ev: EvScale, Ceiling: n}); err != nil {
		return "", err
	}
	if n == 0 {
		return fmt.Sprintf("campaign %s: no ceiling of its own; the pool's max_running and rate limits decide", id), nil
	}
	return fmt.Sprintf("campaign %s: at most %d attempts at once (%d run now; any above that run to their end)", id, n, Counts(st)[Running]), nil
}

// SteerSent says what a note to a unit did, and what it cannot promise.
func SteerSent(unit, agent string) string {
	return fmt.Sprintf("note for unit %s (agent %s) added to its %s; the agent reads it the next time it updates summary.md, not at once. An attempt started before lattice told units to read it never looks", unit, agent, SteerFile)
}

// startable is how many of pending units may start now: none while the
// campaign is paused, no more than its ceiling leaves room for.
func startable(st *State, pending int) int {
	switch {
	case st.Paused:
		return 0
	case st.Ceiling > 0:
		return min(pending, max(0, st.Ceiling-Counts(st)[Running]))
	}
	return pending
}
