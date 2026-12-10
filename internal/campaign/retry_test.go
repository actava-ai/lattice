package campaign

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

const fives = `
[campaign]
pool = "p"
retries = "1"
budget_usd = "10"
[unit.u]
count = "5"
goal = "work {i}"
`

// retryHome is a campaign "c" in a temporary home with evs in its log.
func retryHome(t *testing.T, text string, evs ...Event) string {
	t.Helper()
	home := t.TempDir()
	dir := Dir(home, "c")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "campaign.toml"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := (Log{Path: filepath.Join(dir, "state.jsonl")}).Append(evs...); err != nil {
		t.Fatal(err)
	}
	return home
}

// u-001 failed out of its retries, u-002 ended without a result, u-003
// left one, u-004 runs, u-005 is pending.
func mixed() []Event {
	done := ev(EvDone, "u-002", 1)
	done.NoAnswer = true
	return []Event{
		ev(EvStarted, "u-001", 1), ev(EvFailed, "u-001", 1), ev(EvStarted, "u-001", 2), ev(EvFailed, "u-001", 2),
		ev(EvStarted, "u-002", 1), done,
		ev(EvStarted, "u-003", 1), ev(EvDone, "u-003", 1),
		ev(EvStarted, "u-004", 1),
	}
}

// EvRetry turns a unit pending again; one out of retries gets exactly one
// more attempt, and a later success reads as recovered.
func TestReplayRetry(t *testing.T) {
	s := mustParse(t, fives)
	log := append(mixed(), Event{Ev: EvRetry, Unit: "u-001"}, Event{Ev: EvRetry, Unit: "u-002"})
	st := Replay(s, log)
	for _, u := range []string{"u-001", "u-002"} {
		if us := st.Units[u]; us.State != Pending || us.NoAnswer {
			t.Errorf("%s after retry = %+v, want pending", u, us)
		}
	}
	if _, start := Next(s, st, 10); len(start) != 3 || start[0].ID != "u-001" {
		t.Errorf("start = %v, want u-001, u-002 and u-005", ids(start))
	}
	failedAgain := Replay(s, append(log, ev(EvStarted, "u-001", 3), ev(EvFailed, "u-001", 3)))
	if us := failedAgain.Units["u-001"]; us.State != Failed || us.Fails != 3 {
		t.Errorf("a retried unit failing again = %+v, want failed after one more attempt", us)
	}
	recovered := Replay(s, append(log, ev(EvStarted, "u-001", 3), ev(EvDone, "u-001", 3)))
	if us := recovered.Units["u-001"]; !us.Recovered() || us.Attempts != 3 {
		t.Errorf("a retried unit done = %+v, want recovered on attempt 3", us)
	}
}

func TestRetryPicksAndRefuses(t *testing.T) {
	for _, tc := range []struct {
		name  string
		req   RetryRequest
		want  []string
		err   string
		extra []Event
	}{
		{name: "failed", req: RetryRequest{Failed: true}, want: []string{"u-001"}},
		{name: "hollow", req: RetryRequest{Hollow: true}, want: []string{"u-002"}},
		{name: "both", req: RetryRequest{Hollow: true, Failed: true}, want: []string{"u-001", "u-002"}},
		{name: "named", req: RetryRequest{Units: []string{"u-002", "u-001"}}, want: []string{"u-001", "u-002"}},
		{name: "running", req: RetryRequest{Units: []string{"u-004"}}, err: "unit u-004 is running"},
		{name: "pending", req: RetryRequest{Units: []string{"u-005"}}, err: "unit u-005 is pending"},
		{name: "left a result", req: RetryRequest{Units: []string{"u-003"}}, err: "left a result; it runs again only when forced"},
		{name: "forced", req: RetryRequest{Units: []string{"u-003"}, Force: true}, want: []string{"u-003"}},
		{name: "unknown", req: RetryRequest{Units: []string{"x"}}, err: "no unit x"},
		{name: "nothing", req: RetryRequest{Hollow: true}, err: "no unit ended without a result"},
		{name: "skipped", req: RetryRequest{Units: []string{"u-005"}}, extra: []Event{{Ev: EvSkipped, Unit: "u-005", Note: "u-001 failed"}},
			err: "unit u-005 is skipped; only a failed unit or one that ended without a result runs again"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evs := mixed()
			if tc.name == "nothing" {
				evs = evs[:4]
			}
			evs = append(evs, tc.extra...)
			home := retryHome(t, fives, evs...)
			q, _, err := Retry(home, "c", tc.req, nil, time.Now())
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("err = %v, want %q", err, tc.err)
				}
				if got, _ := (Log{Path: filepath.Join(Dir(home, "c"), "state.jsonl")}).Read(); len(got) != len(evs) {
					t.Errorf("a refused retry appended %d events", len(got)-len(evs))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, r := range q {
				got = append(got, r.Unit)
			}
			if strings.Join(got, " ") != strings.Join(tc.want, " ") {
				t.Errorf("queued %v, want %v", got, tc.want)
			}
			if _, st, _ := Current(home, "c"); st.Units[tc.want[0]].State != Pending {
				t.Errorf("%s not pending after the retry", tc.want[0])
			}
		})
	}
}

// A stopped campaign, or one stopped at its budget, takes no retry.
func TestRetryRefusesAStoppedCampaign(t *testing.T) {
	for ev, want := range map[string]string{EvStopped: "was stopped", EvBudget: "stopped at its budget"} {
		home := retryHome(t, fives, append(mixed(), Event{Ev: ev})...)
		if _, _, err := Retry(home, "c", RetryRequest{Failed: true}, nil, time.Now()); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", ev, err, want)
		}
	}
}

// A unit whose results came home without an answer is hollow; one that
// filed a finding the campaign kept is not.
func TestRetryHollowFromResultsAndFindings(t *testing.T) {
	home := retryHome(t, fives, ev(EvStarted, "u-001", 1), ev(EvDone, "u-001", 1), ev(EvStarted, "u-002", 1), ev(EvDone, "u-002", 1))
	for _, u := range []string{"u-001", "u-002"} {
		if err := os.MkdirAll(filepath.Join(ResultsDir(home, "c"), u), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	feed, _ := json.Marshal([]pool.Discovery{{Agent: AgentName("c", "u-002", 1), Campaign: "c", Unit: "u-002", Headline: "a finding", At: time.Now()}})
	if err := os.WriteFile(filepath.Join(Dir(home, "c"), FeedFile), feed, 0o644); err != nil {
		t.Fatal(err)
	}
	q, _, err := Retry(home, "c", RetryRequest{Hollow: true}, nil, time.Now())
	if err != nil || len(q) != 1 || q[0].Unit != "u-001" || q[0].Attempt != 2 {
		t.Fatalf("queued %+v, %v; want u-001 at attempt 2", q, err)
	}
}

// A unit that ran again is judged by its latest attempt: the results on
// this machine still hold the earlier attempt's files, so a second
// --hollow while the first retry runs must not queue a unit whose retry
// left an answer. A done event that says the unit answered needs no
// results at all, so results fetched while the campaign ran cannot queue
// it. A unit that ended before the log said either way is still judged
// by its results.
func TestRetryHollowJudgesTheLatestAttempt(t *testing.T) {
	done := func(unit string, attempt int, set func(*Event)) Event {
		e := ev(EvDone, unit, attempt)
		if set != nil {
			set(&e)
		}
		return e
	}
	none, answered := func(e *Event) { e.NoAnswer = true }, func(e *Event) { e.Answered = true }
	for _, tc := range []struct {
		name    string
		evs     []Event
		checked map[string]bool
		hollow  string // the one unit --hollow queues
	}{
		{"a done event without an answer proves the log's writers check", []Event{
			ev(EvStarted, "u-002", 1), done("u-002", 1, nil), // before the log said: its results say
			ev(EvStarted, "u-001", 1), done("u-001", 1, none),
			{Ev: EvRetry, Unit: "u-001"}, ev(EvStarted, "u-001", 2), done("u-001", 2, nil), // its retry left an answer
			ev(EvStarted, "u-003", 1), done("u-003", 1, nil), // its pod saw an answer
		}, map[string]bool{"u-001": true, "u-002": false, "u-003": true}, "u-002"},
		{"a retry proves it, in a log that never said no answer", []Event{
			ev(EvStarted, "u-002", 1), done("u-002", 1, nil),
			ev(EvStarted, "u-001", 1), done("u-001", 1, nil),
			{Ev: EvRetry, Unit: "u-001"}, ev(EvStarted, "u-001", 2), done("u-001", 2, nil),
		}, map[string]bool{"u-001": true, "u-002": false}, "u-002"},
		{"the first done event says it answered", []Event{
			ev(EvStarted, "u-002", 1), done("u-002", 1, nil),
			ev(EvStarted, "u-001", 1), done("u-001", 1, answered),
		}, map[string]bool{"u-001": true, "u-002": false}, "u-002"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := retryHome(t, fives, tc.evs...)
			for u := range tc.checked { // what is on this machine: no answer in any
				if err := os.MkdirAll(filepath.Join(ResultsDir(home, "c"), u), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			s, st, err := Current(home, "c")
			if err != nil {
				t.Fatal(err)
			}
			for u, want := range tc.checked {
				if got := st.Units[u].Checked; got != want {
					t.Errorf("%s: Checked = %v, want %v", u, got, want)
				}
			}
			if got := hollowUnits(home, "c", s, st); len(got) != 1 || !got[tc.hollow] {
				t.Errorf("hollow = %v, want %s only", got, tc.hollow)
			}
			q, _, err := Retry(home, "c", RetryRequest{Hollow: true}, nil, time.Now())
			if err != nil || len(q) != 1 || q[0].Unit != tc.hollow {
				t.Errorf("queued %+v, %v; want %s only", q, err, tc.hollow)
			}
		})
	}
}

// One line of the grid's Failed list retried: every unit that can run
// again is queued and counted in one line; one that moved on since is
// left out with why, and only when none can is the request refused.
func TestRetryGroup(t *testing.T) {
	const running = "unit u-004 is running; only a failed unit or one that ended without a result runs again"
	for _, tc := range []struct {
		name   string
		units  []string
		paused bool
		want   string
		start  bool
		err    string
	}{
		{name: "all", units: []string{"u-001", "u-002"}, want: "2 units queued again", start: true},
		{name: "partly", units: []string{"u-001", "u-004", "u-002", "u-005"}, start: true,
			want: "2 units queued again, 2 could not be: " + running},
		{name: "one left", units: []string{"u-004", "u-002"}, want: "1 unit queued again, 1 could not be: " + running, start: true},
		{name: "none", units: []string{"u-004", "u-005"}, err: running},
		{name: "paused", units: []string{"u-001", "u-002"}, paused: true,
			want: "2 units queued again; campaign c is paused and no runner drives it: resume it to start them"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evs := mixed()
			if tc.paused {
				evs = append(evs, Event{Ev: EvPaused})
			}
			home := retryHome(t, fives, evs...)
			line, start, err := RetryGroup(home, "c", tc.units, "", nil, time.Now())
			if tc.err != "" {
				if err == nil || err.Error() != tc.err {
					t.Fatalf("err = %v, want %q", err, tc.err)
				}
				if got, _ := (Log{Path: filepath.Join(Dir(home, "c"), "state.jsonl")}).Read(); len(got) != len(evs) {
					t.Errorf("a refused retry appended %d events", len(got)-len(evs))
				}
				return
			}
			if err != nil || line != tc.want || start != tc.start {
				t.Errorf("RetryGroup = %q, %v, %v; want %q, %v", line, start, err, tc.want, tc.start)
			}
		})
	}
}

// A note, given or the default for a hollow unit, reaches the units'
// steer files before the events are appended.
func TestRetryNotes(t *testing.T) {
	home := retryHome(t, fives, mixed()...)
	var vol []string
	note := func(notes map[string]string) error {
		return WriteNotes(home, "c", notes, func(path, _ string) error { vol = append(vol, path); return nil })
	}
	if _, _, err := Retry(home, "c", RetryRequest{Hollow: true, Failed: true}, note, time.Now()); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(SteerPath(LocalRoot(home, "c"), "c", "u-002"))
	if err != nil || !strings.Contains(string(b), HollowNote) {
		t.Errorf("hollow unit's steer file = %q, %v", b, err)
	}
	if _, err := os.Stat(SteerPath(LocalRoot(home, "c"), "c", "u-001")); err == nil {
		t.Error("a failed unit with no note got one")
	}
	if len(vol) != 1 || vol[0] != SteerPath(pool.Root, "c", "u-002") {
		t.Errorf("volume notes = %v", vol)
	}

	home = retryHome(t, fives, mixed()...)
	note = func(notes map[string]string) error { return WriteNotes(home, "c", notes, nil) }
	if _, _, err := Retry(home, "c", RetryRequest{Units: []string{"u-001"}, Note: "use the small model"}, note, time.Now()); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(SteerPath(LocalRoot(home, "c"), "c", "u-001")); !strings.Contains(string(b), "use the small model") {
		t.Errorf("failed unit's steer file = %q", b)
	}
}

// A runner that drives the campaign reads a retry appended by another
// process at its next step, as it reads pause and scale.
func TestRetryIsAControlEvent(t *testing.T) {
	home := retryHome(t, fives, mixed()...)
	log := Log{Path: filepath.Join(Dir(home, "c"), "state.jsonl")}
	_, off, err := log.ReadWithOffset()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Retry(home, "c", RetryRequest{Failed: true}, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	evs, _, err := log.ControlAfter(off)
	if err != nil || len(evs) != 1 || evs[0].Ev != EvRetry || evs[0].Unit != "u-001" {
		t.Errorf("control after the retry = %+v, %v", evs, err)
	}
	text, start, err := RetryLines(home, "c", RetryRequest{Hollow: true}, nil, time.Now())
	if err != nil || !start || text != "u-002: queued again (attempt 2)\nno runner drives campaign c: starting one" {
		t.Errorf("RetryLines = %q, %v, %v", text, start, err)
	}
}

func TestRetryUnitsArg(t *testing.T) {
	req := RetryUnitsArg("hollow, u-001 failed u-001")
	if !req.Hollow || !req.Failed || len(req.Units) != 1 || req.Units[0] != "u-001" {
		t.Errorf("RetryUnitsArg = %+v", req)
	}
}

// A retried unit is told why in its steer.md; the prompt has it read that
// file when it begins, not only when it next updates summary.md, which a
// unit that never wrote one may never do.
func TestPromptReadsSteerFirst(t *testing.T) {
	r := &Runner{ID: "c"}
	got := r.Prompt(Unit{ID: "u", Goal: "g"}, "/lattice")
	for _, want := range []string{oldIntro, "If that file is there when you begin, read it before anything else"} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
}
