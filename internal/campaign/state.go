package campaign

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Event kinds in state.jsonl.
const (
	EvStarted = "started" // an attempt was assigned to a worker pod
	EvDone    = "done"
	EvFailed  = "failed" // the attempt exited non-zero or its sandbox was lost
	EvSkipped = "skipped"
	EvStopped = "stopped" // the whole campaign, by `lattice campaign stop`
	EvBudget  = "budget"  // no more starts: the budget would be passed
	// EvTimeUp: no more starts, as the provider ends the campaign's
	// sandboxes soon (E2B Hobby's hour); Note says why. EvTimeLifted: a
	// runner with time left (a new hub) lifts it, and nothing else (hour.go).
	EvTimeUp     = "time_up"
	EvTimeLifted = "time_lifted"
	// Control events, appended by `lattice campaign pause|resume|scale` from
	// their own process and applied by the runner at its next step.
	EvPaused  = "paused"  // no new attempts start; running ones go on
	EvResumed = "resumed" // starts allowed again
	EvScale   = "scale"   // Ceiling: attempts running at once at most, 0 none
	// EvEnded: a runner could not start (its Note says why), so nothing
	// drives the campaign until it is resumed.
	EvEnded = "ended"
	// EvRetry: run a failed unit, or one that ended without a result, once
	// more (`lattice campaign retry`); a control event, so a
	// runner that drives the campaign takes it at its next step.
	EvRetry = "retry"
	// EvTold: the campaign's owner was told something that is told once
	// (amended): Note says what, an attempt's overtime or stall
	// (Agent is the attempt) or a failure burst (At is when). It changes no
	// unit; a runner started again reads it so it does not tell it twice.
	EvTold = "told"
)

// What an EvTold's Note says the owner was told.
const (
	toldOvertime = "overtime"
	toldStalled  = "stalled"
	toldBurst    = "burst"
)

// control is the events another process writes for the runner to apply.
var control = map[string]bool{EvStopped: true, EvPaused: true, EvResumed: true, EvScale: true, EvRetry: true}

// Event is one line of state.jsonl. The log only grows; Replay folds it.
type Event struct {
	At      time.Time `json:"at"`
	Ev      string    `json:"ev"`
	Unit    string    `json:"unit,omitempty"`
	Attempt int       `json:"attempt,omitempty"`
	Agent   string    `json:"agent,omitempty"`
	Box     string    `json:"box,omitempty"`
	Account string    `json:"account,omitempty"` // EvStarted: the account it runs under
	// Refused marks an EvFailed as its account turning the attempt away,
	// decided when it happened: a replay never re-reads notes, so
	// a log means what it meant when it was written.
	Refused bool `json:"refused,omitempty"`
	// Cut marks an EvFailed as an attempt the runner stopped at its
	// provider's time limit (hour.go): the unit runs again, on a resume,
	// without using a retry.
	Cut      bool    `json:"cut,omitempty"`
	Exit     *int    `json:"exit,omitempty"`
	SpendUSD float64 `json:"spend_usd,omitempty"`
	Note     string  `json:"note,omitempty"`
	Ceiling  int     `json:"ceiling,omitempty"` // EvScale
	// NoAnswer marks an EvDone whose unit left no Markdown file of its own
	// in its folder, as its pod saw it end, and Answered one
	// whose unit left one. A done event with neither is from a lattice
	// that recorded only the first, or neither.
	NoAnswer bool `json:"no_answer,omitempty"`
	Answered bool `json:"answered,omitempty"`
}

// Unit states after Replay.
const (
	Pending = "pending"
	Running = "running"
	Done    = "done"
	Failed  = "failed" // out of retries
	Skipped = "skipped"
)

// MaxRefused is how many times an account may turn a unit's attempt away
// before that counts as the unit failing.
const MaxRefused = 5

// UnitState is one unit's fold of the log.
type UnitState struct {
	State    string    `json:"state"`
	Attempts int       `json:"attempts"` // attempts started
	Fails    int       `json:"fails"`
	Agent    string    `json:"agent,omitempty"` // the running or last attempt's agent
	Box      string    `json:"box,omitempty"`
	Account  string    `json:"account,omitempty"` // the account the running or last attempt runs under
	Refused  int       `json:"refused,omitempty"` // attempts its account turned away for load or quota
	Started  time.Time `json:"started,omitzero"`
	// First is when its first attempt started: a band's time runs from it,
	// though the unit was tried again since.
	First time.Time `json:"first,omitzero"`
	// Ended is when its latest attempt ended, done or failed; zero while
	// it runs or before it ran.
	Ended    time.Time `json:"ended,omitzero"`
	SpendUSD float64   `json:"spend_usd,omitempty"`
	Note     string    `json:"note,omitempty"` // why the last attempt failed
	// NoAnswer says the unit ended done without an answer in its folder:
	// no summary.md.
	NoAnswer bool `json:"no_answer,omitempty"`
	// Checked says NoAnswer is what the unit's pod saw as its latest
	// attempt ended: its done event says no answer or answered, or
	// follows proof that the log's writers check (State.checks). It is
	// false for a done event from before lattice recorded either: only
	// the results that came home can then say.
	Checked bool `json:"-"`
}

// Recovered says the unit finished after at least one failed attempt.
func (u UnitState) Recovered() bool { return u.State == Done && u.Fails > 0 }

// State is the whole campaign's fold of the log.
type State struct {
	Units      map[string]UnitState
	Stopped    bool
	BudgetStop bool
	// TimeUp is why no attempt starts until a runner with time left lifts
	// it (EvTimeUp, until EvTimeLifted): "E2B Hobby hour".
	TimeUp string
	Paused bool // EvPaused, until EvResumed
	// ResumedAt is the last EvResumed: pause_on_fail_rate counts the
	// attempts that ended after it.
	ResumedAt time.Time
	Ceiling   int // attempts running at once at most (EvScale); 0 is none
	SpentUSD  float64
	// Halted is why the last runner could not start, and HaltedAt when
	// (EvEnded); a runner's heartbeat after that says one drives it again.
	Halted   string
	HaltedAt time.Time
	retries  map[string]int
	// checks: the log's writers check whether a done unit left an answer.
	// A done event that says either way or a retry proves it, all newer
	// than the first flag (no_answer, left out when false), so a done
	// event after one that says neither was written by a lattice that
	// recorded only no_answer, and means answered. One before says
	// nothing.
	checks bool
}

// NewState is a campaign with nothing run yet.
func NewState(s Spec) *State {
	st := &State{Units: make(map[string]UnitState, len(s.Units)), retries: make(map[string]int, len(s.Units))}
	for _, u := range s.Units {
		st.Units[u.ID] = UnitState{State: Pending}
		st.retries[u.ID] = u.Retries
	}
	return st
}

// Replay folds events over the spec's units.
func Replay(s Spec, evs []Event) *State {
	st := NewState(s)
	for _, e := range evs {
		st.Apply(e)
	}
	return st
}

// Apply folds one more event.
func (st *State) Apply(e Event) {
	switch e.Ev {
	case EvStopped:
		st.Stopped = true
		return
	case EvBudget:
		st.BudgetStop = true
		return
	case EvTimeUp:
		st.TimeUp = cmp.Or(e.Note, "time up")
		return
	case EvTimeLifted:
		st.TimeUp = ""
		return
	case EvPaused, EvResumed:
		st.Paused = e.Ev == EvPaused
		if !st.Paused {
			st.ResumedAt = e.At
		}
		return
	case EvScale:
		st.Ceiling = max(0, e.Ceiling)
		return
	case EvEnded:
		st.Halted, st.HaltedAt = cmp.Or(e.Note, "the runner ended"), e.At
		return
	}
	us, ok := st.Units[e.Unit]
	if !ok {
		return // a unit removed from the file since
	}
	st.SpentUSD += e.SpendUSD
	us.SpendUSD += e.SpendUSD
	switch e.Ev {
	case EvStarted:
		us.State, us.Attempts, us.Agent, us.Box, us.Started = Running, max(us.Attempts, e.Attempt), e.Agent, e.Box, e.At
		us.Ended = time.Time{}
		if us.First.IsZero() {
			us.First = e.At
		}
		us.Account = e.Account
	case EvDone:
		st.checks = st.checks || e.NoAnswer || e.Answered
		us.State, us.NoAnswer, us.Checked, us.Ended = Done, e.NoAnswer, st.checks, e.At
	case EvFailed:
		// An account turning the attempt away is not the unit failing: it
		// runs again, under another account, without using a retry, up to
		// MaxRefused times (a unit whose own output keeps showing a 429 status stops there).
		us.Ended = e.At
		if e.Cut {
			us.State, us.Note = Pending, e.Note
			break
		}
		if e.Refused && us.Refused < MaxRefused {
			us.Refused++
			us.State, us.Note = Pending, e.Note
			break
		}
		us.Fails++
		us.State, us.Note = Pending, e.Note
		if us.Fails > st.retries[e.Unit] {
			us.State = Failed
		}
	case EvSkipped:
		us.State, us.Note = Skipped, e.Note
	case EvRetry:
		st.retry(e.Unit, &us)
	}
	st.Units[e.Unit] = us
}

// Log is a campaign's state.jsonl.
type Log struct{ Path string }

// Dir is where campaign id keeps its file copy and log.
func Dir(home, id string) string { return filepath.Join(home, "campaigns", id) }

// Append writes events at the end of the log.
func (l Log) Append(evs ...Event) error {
	if err := os.MkdirAll(filepath.Dir(l.Path), 0o755); err != nil {
		return fmt.Errorf("campaign log: %w", err)
	}
	f, err := os.OpenFile(l.Path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("campaign log: %w", err)
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	for _, e := range evs {
		if err := enc.Encode(e); err != nil {
			return fmt.Errorf("campaign log: %w", err)
		}
	}
	return nil
}

// Read returns every event; a missing log is an empty one. A torn last
// line (a crash mid-write) is skipped.
func (l Log) Read() ([]Event, error) {
	evs, _, err := l.ReadWithOffset()
	return evs, err
}

// ReadWithOffset is Read and the byte offset after the last whole line
// read, where ControlAfter goes on from: a line without its newline is
// still being written, and is left for then.
func (l Log) ReadWithOffset() ([]Event, int64, error) {
	f, err := os.Open(l.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, fmt.Errorf("campaign log: %w", err)
	}
	defer f.Close()
	var (
		out []Event
		off int64
	)
	rd := bufio.NewReader(f)
	for {
		line, err := rd.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return out, off, nil
		}
		if err != nil {
			return out, off, fmt.Errorf("campaign log: %w", err)
		}
		off += int64(len(line))
		var e Event
		if json.Unmarshal(line, &e) == nil {
			out = append(out, e)
		}
	}
}

// ControlAfter returns the control events (stop, pause, resume, scale)
// written past byte off by `lattice campaign` in another process, and the
// offset after the last whole line read. The runner calls it each step so
// they take hold while it runs.
func (l Log) ControlAfter(off int64) ([]Event, int64, error) {
	f, err := os.Open(l.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, off, fmt.Errorf("campaign log: %w", err)
	}
	defer f.Close()
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return nil, off, fmt.Errorf("campaign log: %w", err)
	}
	rd := bufio.NewReader(f)
	var out []Event
	for {
		line, err := rd.ReadBytes('\n')
		if err != nil { // EOF: a line without its newline is still being written
			return out, off, nil
		}
		off += int64(len(line))
		var e Event
		if json.Unmarshal(line, &e) == nil && control[e.Ev] {
			out = append(out, e)
		}
	}
}

// ownerFile names, in a campaign's dir, the admiral that started it.
const ownerFile = "admiral"

// SetOwner records that admiral name started campaign id: its end is
// reported to that admiral ("" or main: the main admiral).
func SetOwner(home, id, name string) error {
	if name == "" || name == "main" {
		return nil
	}
	if err := os.WriteFile(filepath.Join(Dir(home, id), ownerFile), []byte(name+"\n"), 0o644); err != nil {
		return fmt.Errorf("campaign owner: %w", err)
	}
	return nil
}

// Owner is the admiral that started campaign id; "" is the main admiral.
func Owner(home, id string) string {
	b, err := os.ReadFile(filepath.Join(Dir(home, id), ownerFile))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// Updated is when campaign id's log last changed: when it started, last
// progressed or ended. Zero when it has no log.
func Updated(home, id string) time.Time {
	fi, err := os.Stat(filepath.Join(Dir(home, id), "state.jsonl"))
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}
