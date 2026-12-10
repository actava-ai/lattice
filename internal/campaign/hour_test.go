package campaign

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// E2B Hobby's hour: at 55 minutes no unit starts, what runs may end until
// 58, then what still runs is stopped and counted as cut, not failed; the
// campaign ends stopped, and a runner with a new hour runs the rest.
func TestDeadlineStopsStartsThenCuts(t *testing.T) {
	fp := newFakePool()
	fp.hold = map[string]bool{}
	for i := 1; i <= 10; i++ {
		fp.hold[fmt.Sprintf("fit-%03d", i)] = true
	}
	start := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	now := start
	r := newRunner(t, ten, fp, 3, 1)
	r.Now = func() time.Time { return now }
	r.Deadline = DeadlineAt("E2B Hobby hour", start.Add(time.Hour))
	out := r.Out.(*strings.Builder)
	step := func(at time.Duration) bool {
		t.Helper()
		now = start.Add(at)
		done, err := r.Step(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return done
	}
	for _, at := range []time.Duration{0, time.Minute, 54 * time.Minute} {
		step(at)
	}
	if got := Counts(r.State())[Running]; got != 3 || r.State().TimeUp != "" {
		t.Fatalf("at 54 minutes: %d running, time up %q; want 3 and none", got, r.State().TimeUp)
	}
	delete(fp.hold, "fit-001") // ends of its own, after the stop on starts
	step(55 * time.Minute)
	step(56 * time.Minute)
	if starts := fp.starts; starts != 3 {
		t.Errorf("%d attempts started; none may start after 55 minutes", starts)
	}
	if st := r.State(); st.TimeUp != "E2B Hobby hour" || st.Units["fit-001"].State != Done {
		t.Errorf("at 56 minutes: time up %q, fit-001 %s", st.TimeUp, st.Units["fit-001"].State)
	}
	if !strings.Contains(out.String(), "E2B Hobby hour: no more units start; what runs has until") {
		t.Errorf("no line says starts stopped:\n%s", out)
	}
	if done := step(58 * time.Minute); !done {
		t.Fatalf("not finished at 58 minutes: %+v", Counts(r.State()))
	}
	if len(fp.stops) != 2 {
		t.Errorf("stopped %q, want the 2 still running", fp.stops)
	}
	for _, u := range []string{"fit-002", "fit-003"} {
		if us := r.State().Units[u]; us.State != Pending || us.Fails != 0 || !strings.Contains(us.Note, "E2B Hobby hour") {
			t.Errorf("%s after the cut: %+v; want pending, no retry used", u, us)
		}
	}
	if sum := Summarize(r.Spec, r.State()); sum.State != "stopped: E2B Hobby hour" {
		t.Errorf("summary state %q", sum.State)
	}
	out.Reset()
	if err := r.Finish(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.Contains(s, "campaign c stopped: E2B Hobby hour: 1 done") || !strings.Contains(s, "lattice campaign resume c runs the 9 units left") {
		t.Errorf("finish says:\n%s", s)
	}

	// A resume: a runner whose hub is new, so its hour is too.
	fp.hold = nil
	r2 := &Runner{ID: "c", Spec: r.Spec, Log: r.Log, Pool: fp, Slots: 3, MaxPods: 1, Out: &strings.Builder{}}
	if err := r2.Load(); err != nil {
		t.Fatal(err)
	}
	later := now.Add(10 * time.Minute)
	r2.Now = func() time.Time { return later }
	r2.Deadline = DeadlineAt("E2B Hobby hour", later.Add(time.Hour))
	drive(t, r2, 50)
	if sum := Summarize(r2.Spec, r2.State()); sum.State != "finished" || sum.Done != 10 || sum.Failed != 0 {
		t.Errorf("after the resume: %+v", sum)
	}
}

// A runner started past 55 minutes into its hub's hour starts nothing.
func TestDeadlinePassedKeepsTimeUp(t *testing.T) {
	fp := newFakePool()
	now := time.Date(2026, 12, 8, 11, 0, 0, 0, time.UTC)
	r := newRunner(t, ten, fp, 3, 1)
	r.Now = func() time.Time { return now }
	r.Deadline = DeadlineAt("E2B Hobby hour", now.Add(3*time.Minute))
	done, err := r.Step(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !done || fp.starts != 0 || r.State().TimeUp == "" {
		t.Errorf("done %v, %d started, time up %q; want done with none started", done, fp.starts, r.State().TimeUp)
	}
}

// heldRunner is a runner of ten units held running, on a fake clock it
// returns a setter for, with an hour from start.
func heldRunner(t *testing.T, start time.Time) (*Runner, *fakePool, func(time.Duration) bool) {
	t.Helper()
	fp := newFakePool()
	fp.hold = map[string]bool{}
	for i := 1; i <= 10; i++ {
		fp.hold[fmt.Sprintf("fit-%03d", i)] = true
	}
	now := start
	r := newRunner(t, ten, fp, 3, 1)
	r.Now = func() time.Time { return now }
	r.Deadline = DeadlineAt("E2B Hobby hour", start.Add(time.Hour))
	return r, fp, func(at time.Duration) bool {
		t.Helper()
		now = start.Add(at)
		done, err := r.Step(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return done
	}
}

// Near the hour's end the hub's reads fail: the cut needs no read, so it
// runs all the same and the campaign ends rather than looping.
func TestDeadlineCutsWhenReadsFail(t *testing.T) {
	r, fp, step := heldRunner(t, time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC))
	step(0)
	step(time.Minute)
	fp.indexErr = errors.New("store: connection reset")
	if step(56 * time.Minute) {
		t.Fatal("finished at 56 minutes with units still running")
	}
	if !step(58 * time.Minute) {
		t.Fatalf("not finished at 58 minutes on a failed read: %+v", Counts(r.State()))
	}
	if len(fp.stops) != 3 {
		t.Errorf("stopped %q, want the 3 running", fp.stops)
	}
	for _, u := range []string{"fit-001", "fit-002", "fit-003"} {
		if us := r.State().Units[u]; us.State != Pending || us.Fails != 0 {
			t.Errorf("%s after the cut: %+v", u, us)
		}
	}
	if s := Summarize(r.Spec, r.State()).State; s != "stopped: E2B Hobby hour" {
		t.Errorf("state %q", s)
	}
}

// A new runner's hour lifts the stop and nothing else: a campaign the
// user paused stays paused.
func TestNewHourKeepsAPause(t *testing.T) {
	start := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	r, fp, step := heldRunner(t, start)
	step(0)
	if err := (Log{Path: r.Log.Path}).Append(Event{At: start.Add(10 * time.Minute), Ev: EvPaused}); err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Duration{10 * time.Minute, 55 * time.Minute, 58 * time.Minute} {
		step(at)
	}
	if st := r.State(); st.TimeUp == "" || !st.Paused || !Finished(st) {
		t.Fatalf("after the hour: time up %q, paused %v", st.TimeUp, st.Paused)
	}
	starts := fp.starts
	later := start.Add(70 * time.Minute)
	r2 := &Runner{ID: "c", Spec: r.Spec, Log: r.Log, Pool: fp, Slots: 3, MaxPods: 1, Out: &strings.Builder{}, Now: func() time.Time { return later }}
	if err := r2.Load(); err != nil {
		t.Fatal(err)
	}
	r2.Deadline = DeadlineAt("E2B Hobby hour", later.Add(time.Hour))
	if _, err := r2.Step(t.Context()); err != nil {
		t.Fatal(err)
	}
	if st := r2.State(); st.TimeUp != "" || !st.Paused || fp.starts != starts {
		t.Errorf("new hour: time up %q, paused %v, %d more started; want lifted, still paused, none", st.TimeUp, st.Paused, fp.starts-starts)
	}
	if evs, _ := r2.Log.Read(); evs[len(evs)-1].Ev != EvTimeLifted {
		t.Errorf("last event %+v, want the lift", evs[len(evs)-1])
	}
}
