package campaign

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseWatch(t *testing.T) {
	const units = "[unit.fit]\ncount = \"2\"\ncmd = \"true\"\n[unit.reflect]\ncmd = \"true\"\nunit_time = \"30m\"\n"
	for _, tc := range []struct {
		name, top string
		want      Watch
		fit       [2]time.Duration // fit-001's soft and hard limits
		reflect   [2]time.Duration
		line      string
		err       string
	}{
		{name: "none: unchanged", want: Watch{FailBurst: DefaultFailBurst}, reflect: [2]time.Duration{30 * time.Minute, 0},
			line: "1 unit has its own time limits"},
		{name: "limits and an override", top: "unit_time = \"120m\"\nunit_time_max = \"3h\"\n",
			want: Watch{UnitTime: 2 * time.Hour, UnitTimeMax: 3 * time.Hour, FailBurst: DefaultFailBurst},
			fit:  [2]time.Duration{2 * time.Hour, 3 * time.Hour}, reflect: [2]time.Duration{30 * time.Minute, 3 * time.Hour},
			line: "units overtime at 2h, stopped at 3h, 1 unit has its own time limits"},
		{name: "pause rules", top: "unit_time = \"30m\"\npause_on_fail = [\"reflect*\", \"fit-00?\"]\npause_on_fail_rate = \"0.5\"\nfail_burst = \"0\"\n",
			want: Watch{UnitTime: 30 * time.Minute, PauseOnFail: []string{"reflect*", "fit-00?"}, PauseOnFailRate: 0.5},
			fit:  [2]time.Duration{30 * time.Minute, 0}, reflect: [2]time.Duration{30 * time.Minute, 0},
			line: "units overtime at 30m, pauses when reflect* or fit-00? fails, pauses when over 50% of attempts fail"},
		{name: "not a duration", top: "unit_time = \"soon\"\n", err: `unit_time "soon"`},
		{name: "max under soft", top: "unit_time_max = \"20m\"\n", err: "unit reflect: unit_time_max 20m is under unit_time 30m"},
		{name: "rate out of range", top: "pause_on_fail_rate = \"1.5\"\n", err: "pause_on_fail_rate"},
		{name: "bad glob", top: "pause_on_fail = [\"[\"]\n", err: `pause_on_fail "["`},
		{name: "empty list", top: "pause_on_fail = []\n", err: "pause_on_fail: want a list"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := Parse("[campaign]\npool = \"p\"\n" + tc.top + units)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("err %v, want %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if w := s.Watch; w.UnitTime != tc.want.UnitTime || w.UnitTimeMax != tc.want.UnitTimeMax || w.FailBurst != tc.want.FailBurst ||
				w.PauseOnFailRate != tc.want.PauseOnFailRate || !slices.Equal(w.PauseOnFail, tc.want.PauseOnFail) {
				t.Errorf("watch %+v, want %+v", w, tc.want)
			}
			for _, u := range s.Units {
				want := tc.fit
				if u.ID == "reflect" {
					want = tc.reflect
				}
				if got := [2]time.Duration{u.Time, u.TimeMax}; got != want {
					t.Errorf("unit %s limits %v, want %v", u.ID, got, want)
				}
			}
			if got := s.WatchLine(); got != tc.line {
				t.Errorf("line %q, want %q", got, tc.line)
			}
		})
	}
}

func TestSpan(t *testing.T) {
	for d, want := range map[time.Duration]string{
		30 * time.Second: "30s", 45 * time.Minute: "45m", 3 * time.Hour: "3h",
		2*time.Hour + 3*time.Minute + 20*time.Second: "2h03m",
	} {
		if got := Span(d); got != want {
			t.Errorf("Span(%v) = %q, want %q", d, got, want)
		}
	}
}

// A wave is a group when any group has several units, else a needs layer.
func TestWavesOf(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		want       map[string][]string
	}{
		{"needs layers", diamond, map[string][]string{"1": {"fetch"}, "2": {"fit", "flaky"}, "3": {"synth"}}},
		{"groups", digestFile, map[string][]string{"fetch": {"fetch"}, "fit": {"fit-001", "fit-002", "fit-003"}, "synth": {"synth"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := wavesOf(mustParse(t, tc.text))
			if len(w.units) != len(tc.want) {
				t.Fatalf("waves %v, want %v", w.units, tc.want)
			}
			for name, ids := range tc.want {
				if !slices.Equal(w.units[name], ids) {
					t.Errorf("wave %s = %v, want %v", name, w.units[name], ids)
				}
			}
		})
	}
}

// reported is a clocked runner whose reports the test reads.
func reported(t *testing.T, text string, fp *fakePool, slots, pods int) (*Runner, *time.Time, *[]string) {
	t.Helper()
	r, clock := clocked(t, text, fp, slots, pods)
	var got []string
	r.Report = func(state, text string) { got = append(got, state+": "+text) }
	return r, clock, &got
}

// restarted is a new runner over r's campaign, log and pool, as `lattice
// campaign resume` starts one after the first stopped.
func restarted(t *testing.T, r *Runner) *Runner {
	t.Helper()
	n := &Runner{ID: r.ID, Spec: r.Spec, Log: r.Log, Pool: r.Pool, Slots: r.Slots, MaxPods: r.MaxPods,
		Out: r.Out, Now: r.Now, Report: r.Report, OnStall: r.OnStall, Findings: r.Findings}
	if err := n.Load(); err != nil {
		t.Fatal(err)
	}
	return n
}

func matching(reports []string, sub string) []string {
	return slices.DeleteFunc(slices.Clone(reports), func(s string) bool { return !strings.Contains(s, sub) })
}

// A unit past its unit_time is reported once an attempt, also by a runner
// started again over the same log, and its cell can tell; it runs on.
func TestOvertimeReportsOnce(t *testing.T) {
	fp := newFakePool()
	fp.hold = map[string]bool{"u": true}
	r, clock, reports := reported(t, "[campaign]\npool = \"p\"\nunit_time = \"1h\"\n[unit.u]\ncmd = \"true\"\n", fp, 2, 2)
	step(t, r, 3)
	*clock = clock.Add(time.Hour + 3*time.Minute)
	step(t, r, 3)
	r = restarted(t, r)
	*clock = clock.Add(time.Minute)
	step(t, r, 3)
	if got := matching(*reports, "overtime"); len(got) != 1 || got[0] != "progress: overtime: u running 1h03m of 1h" {
		t.Errorf("overtime reports %q, want one", got)
	}
	if us := r.State().Units["u"]; us.State != Running {
		t.Errorf("unit %+v, want still running", us)
	}
	if _, over := Overtime(r.Spec.Units[0], r.State().Units["u"], *clock); !over {
		t.Error("Overtime says no")
	}
}

// At unit_time_max the attempt is stopped and fails with a note; the
// retry policy starts it again.
func TestHardLimitStopsAndRetries(t *testing.T) {
	fp := newFakePool()
	fp.hold = map[string]bool{"u": true}
	r, clock, _ := reported(t, "[campaign]\npool = \"p\"\nunit_time_max = \"3h\"\n[unit.u]\ncmd = \"true\"\n", fp, 2, 2)
	step(t, r, 3)
	first := r.State().Units["u"]
	*clock = clock.Add(3 * time.Hour)
	step(t, r, 1)
	if want := first.Box + "/" + first.Agent; !slices.Equal(fp.stops, []string{want}) {
		t.Fatalf("stops %v, want %s", fp.stops, want)
	}
	if us := r.State().Units["u"]; us.Fails != 1 || us.Note != "timed out after 3h" {
		t.Fatalf("unit %+v, want one failure timed out after 3h", us)
	}
	step(t, r, 2)
	if us := r.State().Units["u"]; us.State != Running || us.Attempts != 2 {
		t.Errorf("unit %+v, want attempt 2 running", us)
	}
}

const digestFile = `
[campaign]
pool = "p"
[unit.fetch]
cmd = "true"
[unit.fit]
count = "3"
cmd = "true"
needs = ["fetch"]
[unit.synth]
cmd = "true"
needs = ["fit"]
`

// Each wave's end gives exactly one digest; the last wave's end is the
// campaign's, which its end report says.
func TestWaveDigestOnce(t *testing.T) {
	fp := newFakePool()
	fp.failOnce["fit-002"] = true
	fp.spend = 0.25
	r, _, reports := reported(t, digestFile, fp, 4, 2)
	drive(t, r, 60)
	for wave, n := range map[string]int{"wave fetch ended": 1, "wave fit ended": 1, "wave synth": 0} {
		if got := matching(*reports, wave); len(got) != n {
			t.Errorf("%q: %d reports %q, want %d", wave, len(got), got, n)
		}
	}
	fit := matching(*reports, "wave fit ended")
	if len(fit) == 1 && !strings.HasSuffix(strings.SplitN(fit[0], "\n", 2)[0], "wave fit ended: 3 done, 0 failed") || !strings.Contains(strings.Join(fit, ""), "$1.00 this wave") {
		t.Errorf("fit digest %q", fit)
	}
}

// A burst of failures gives one report, then none for BurstQuiet.
func TestFailureBurstThenQuiet(t *testing.T) {
	fp := newFakePool()
	text := "[campaign]\npool = \"p\"\n[unit.a]\ncount = \"6\"\ncmd = \"true\"\n[unit.b]\ncount = \"6\"\ncmd = \"true\"\nneeds = [\"a\"]\n"
	for _, g := range []string{"a", "b"} {
		for i := 1; i <= 6; i++ {
			fp.failOnce[unitN(g, i)] = true
		}
	}
	r, _, reports := reported(t, text, fp, 6, 2)
	drive(t, r, 60)
	if got := matching(*reports, "failure burst"); len(got) != 1 || !strings.Contains(got[0], "6 attempts failed in the last 10m") {
		t.Errorf("burst reports %q, want one of 6 failures", got)
	}
}

// More than half of the last 10 attempts failing is a burst too, when they
// are fewer than fail_burst. After its report none follows for BurstQuiet,
// from a runner started again either; then the next burst is told.
func TestFailureBurstByShareThenQuietThenAgain(t *testing.T) {
	fp := newFakePool()
	text := "[campaign]\npool = \"p\"\nfail_burst = \"100\"\n" +
		"[unit.a]\ncount = \"10\"\ncmd = \"true\"\n[unit.b]\ncount = \"10\"\ncmd = \"true\"\nneeds = [\"a\"]\n[unit.c]\ncount = \"10\"\ncmd = \"true\"\nneeds = [\"b\"]\n"
	for g, fails := range map[string]int{"a": 6, "b": 7, "c": 6} {
		for i := 1; i <= fails; i++ {
			fp.failOnce[unitN(g, i)] = true
		}
	}
	fp.hold = map[string]bool{}
	for i := 1; i <= 10; i++ {
		fp.hold[unitN("c", i)] = true // c's attempts end when the test lets them
	}
	r, clock, reports := reported(t, text, fp, 10, 1)
	until := func(what string, done func(*State) bool) {
		t.Helper()
		for range 40 {
			if done(r.State()) {
				return
			}
			*clock = clock.Add(5 * time.Second)
			step(t, r, 1)
		}
		t.Fatalf("%s: not after 40 steps: %+v", what, Counts(r.State()))
	}
	groupDone := func(g string) func(*State) bool {
		return func(st *State) bool {
			for i := 1; i <= 10; i++ {
				if st.Units[unitN(g, i)].State != Done {
					return false
				}
			}
			return true
		}
	}
	bursts := func() []string { return matching(*reports, "failure burst") }

	until("a done", groupDone("a"))
	if got := bursts(); len(got) != 1 || !strings.Contains(got[0], "failure burst: 6 of the last 10 attempts failed: ") {
		t.Fatalf("after a: burst reports %q, want one of 6 of the last 10", got)
	}
	r = restarted(t, r) // the quiet half hour holds for a runner started again
	until("b done", groupDone("b"))
	if got := bursts(); len(got) != 1 {
		t.Fatalf("after b, within %s of the first: burst reports %q, want still one", Span(BurstQuiet), got)
	}
	*clock = clock.Add(BurstQuiet + time.Minute)
	fp.mu.Lock()
	fp.hold = nil
	fp.mu.Unlock()
	until("c done", groupDone("c"))
	if got := bursts(); len(got) != 2 || !strings.Contains(got[1], "failure burst: 6 of the last 10 attempts failed: ") {
		t.Errorf("after c: burst reports %q, want a second of 6 of the last 10", got)
	}
}

// A unit matching pause_on_fail that fails out of retries pauses the
// campaign and tells its owner; nothing new starts.
func TestPauseOnFailGlob(t *testing.T) {
	fp := newFakePool()
	fp.failOnce["reflect-001"] = true
	text := "[campaign]\npool = \"p\"\nretries = \"0\"\npause_on_fail = [\"reflect-*\"]\n[unit.reflect]\ncount = \"2\"\ncmd = \"true\"\n"
	r, _, reports := reported(t, text, fp, 1, 1)
	step(t, r, 10)
	st := r.State()
	if !st.Paused || st.Units["reflect-002"].State != Pending {
		t.Fatalf("paused %v, reflect-002 %s: want paused before it starts", st.Paused, st.Units["reflect-002"].State)
	}
	if got := matching(*reports, "paused"); len(got) != 1 || !strings.HasPrefix(got[0], `blocked: paused: reflect-001 failed out of retries (pause_on_fail "reflect-*")`) {
		t.Errorf("pause reports %q", got)
	}
}

// More than pause_on_fail_rate of the last 10 attempts failing pauses the
// campaign; after a resume only later attempts count.
func TestPauseOnFailRate(t *testing.T) {
	fp := newFakePool()
	for i := 1; i <= 11; i++ {
		fp.failOnce[unitN("w", i)] = true
	}
	text := "[campaign]\npool = \"p\"\npause_on_fail_rate = \"0.5\"\nfail_burst = \"0\"\n[unit.w]\ncount = \"12\"\ncmd = \"true\"\n"
	r, clock, reports := reported(t, text, fp, 12, 1)
	step(t, r, 5)
	if !r.State().Paused {
		t.Fatalf("not paused: %+v", Counts(r.State()))
	}
	if got := matching(*reports, "of the last 10 attempts failed (pause_on_fail_rate 0.5)"); len(got) != 1 {
		t.Errorf("rate reports %q", *reports)
	}
	*clock = clock.Add(time.Second)
	if err := r.Log.Append(Event{At: *clock, Ev: EvResumed}); err != nil {
		t.Fatal(err)
	}
	*clock = clock.Add(time.Second)
	drive(t, r, 20)
	if sum := Summarize(r.Spec, r.State()); sum.Done != 12 || len(matching(*reports, "paused")) != 1 {
		t.Errorf("after resume: %+v, reports %q", sum, *reports)
	}
}

func unitN(group string, i int) string { return fmt.Sprintf("%s-%03d", group, i) }

// A digest's first line names units without a result and skipped units
// only when there are any.
func TestWaveCounts(t *testing.T) {
	for _, tc := range []struct {
		done, failed, hollow, skipped int
		want                          string
	}{
		{3, 0, 0, 0, "wave fit ended: 3 done, 0 failed"},
		{2, 1, 1, 0, "wave fit ended: 2 done (1 without a result), 1 failed"},
		{0, 1, 0, 4, "wave fit ended: 0 done, 1 failed, 4 skipped because a unit they depend on failed"},
		{5, 0, 2, 1, "wave fit ended: 5 done (2 without a result), 0 failed, 1 skipped because a unit it depends on failed"},
	} {
		if got := waveCounts("fit", tc.done, tc.failed, tc.hollow, tc.skipped); got != tc.want {
			t.Errorf("waveCounts = %q, want %q", got, tc.want)
		}
	}
}

// Only ends that say something about the units count toward a burst: an
// attempt an account turned away, or one the runner cut at its provider's
// time limit (E2B's Hobby hour), is neither done nor failed by the unit.
func TestNoteEndSkipsRefusedAndCut(t *testing.T) {
	st := &State{Units: map[string]UnitState{"a": {}}}
	for _, tc := range []struct {
		name string
		ev   Event
		want int
	}{
		{"done", Event{Ev: EvDone, Unit: "a"}, 1},
		{"failed", Event{Ev: EvFailed, Unit: "a"}, 1},
		{"refused", Event{Ev: EvFailed, Unit: "a", Refused: true}, 0},
		{"cut", Event{Ev: EvFailed, Unit: "a", Cut: true}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &watcher{}
			w.noteEnd(tc.ev, st)
			if len(w.ends) != tc.want {
				t.Errorf("%d ends, want %d", len(w.ends), tc.want)
			}
		})
	}
}
