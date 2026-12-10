package campaign

import (
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
)

// A pace counts the units that ended in the last 10 minutes, done or out
// of attempts (not a failure retried), and says nothing below two.
func TestPaceOf(t *testing.T) {
	now := time.Date(2026, 12, 3, 16, 0, 0, 0, time.UTC)
	ago := func(m int) time.Time { return now.Add(-time.Duration(m) * time.Minute) }
	start := Event{At: ago(60), Ev: EvStarted, Unit: "a"}
	for _, tc := range []struct {
		name  string
		evs   []Event
		units map[string]UnitState
		ok    bool
		ended int
		span  time.Duration
	}{
		{"one ended: too few", []Event{start, {At: ago(3), Ev: EvDone, Unit: "a", SpendUSD: 2}},
			map[string]UnitState{"a": {State: Done}}, false, 0, 0},
		{"one ended long ago, one now: too few", []Event{start, {At: ago(30), Ev: EvDone, Unit: "a"}, {At: ago(1), Ev: EvDone, Unit: "b"}},
			map[string]UnitState{"a": {State: Done}, "b": {State: Done}}, false, 0, 0},
		{"a retried failure is no end", []Event{start, {At: ago(4), Ev: EvDone, Unit: "a"}, {At: ago(2), Ev: EvFailed, Unit: "b"}},
			map[string]UnitState{"a": {State: Done}, "b": {State: Pending, Fails: 1}}, false, 0, 0},
		{"done and failed out", []Event{start, {At: ago(4), Ev: EvDone, Unit: "a", SpendUSD: 2}, {At: ago(2), Ev: EvFailed, Unit: "b", SpendUSD: 1}},
			map[string]UnitState{"a": {State: Done}, "b": {State: Failed}}, true, 2, PaceWindow},
		{"a minute old: too soon to say", []Event{{At: ago(1), Ev: EvStarted, Unit: "a"}, {At: now.Add(-30 * time.Second), Ev: EvDone, Unit: "a"}, {At: now, Ev: EvDone, Unit: "b"}},
			map[string]UnitState{"a": {State: Done}, "b": {State: Done}}, false, 0, 0},
		{"a young campaign's window is its age", []Event{{At: ago(5), Ev: EvStarted, Unit: "a"}, {At: ago(4), Ev: EvDone, Unit: "a"}, {At: ago(2), Ev: EvDone, Unit: "b"}},
			map[string]UnitState{"a": {State: Done}, "b": {State: Done}}, true, 2, 5 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, ok := PaceOf(tc.evs, &State{Units: tc.units}, now)
			if ok != tc.ok || p.Ended != tc.ended || p.Span != tc.span {
				t.Errorf("pace %+v %v, want ok %v, %d ended over %v", p, ok, tc.ok, tc.ended, tc.span)
			}
		})
	}
	p := Pace{Ended: 6, Span: PaceWindow, SpendUSD: 12}
	if got := p.Per(PaceWindow); got != 6 {
		t.Errorf("per 10 min %v, want 6", got)
	}
	if got := p.ETA(9, now); !got.Equal(now.Add(15 * time.Minute)) {
		t.Errorf("eta %v, want 15 min on", got)
	}
	if got := p.AtEnd(70, 10); math.Abs(got-90) > 1e-9 {
		t.Errorf("at end %v, want 90", got)
	}
}

// The runner's rate-limit brake lives in its memory; it writes it to
// runner.json the round it changes, so the view can say it.
func TestRunnerRecordsItsBrake(t *testing.T) {
	fp := newFakePool()
	fp.refuse = map[string]string{}
	for i := range 6 {
		fp.refuse[fmt.Sprintf("fit-%03d", i+1)] = "failed: 429 Too Many Requests"
	}
	r := newRunner(t, wave, fp, 4, 5)
	for range 10 {
		if _, err := r.Step(t.Context()); err != nil {
			t.Fatal(err)
		}
		if r.cap > 0 {
			break
		}
	}
	if r.cap == 0 {
		t.Fatal("no rate limit braked the runner")
	}
	b, ok := ReadBeat(filepath.Dir(r.Log.Path))
	if !ok || b.Cap != r.cap {
		t.Errorf("runner.json %+v (%v), want cap %d", b, ok, r.cap)
	}
}

// With accounts the brake is each account's: the runner writes the ones a
// rate limit halved to runner.json the round it learns them.
func TestRunnerRecordsTheAccountsItBraked(t *testing.T) {
	fp := newFakePool()
	fp.refuseOver, fp.refuseLine = 2, "failed: 429 Too Many Requests"
	r := newRunner(t, goals, fp, 4, 10)
	r.Accounts, r.AccountsHome = accounts.NewBalancer([]accounts.Account{{Name: "alpha", Kind: accounts.OAuth}, {Name: "beta", Kind: accounts.OAuth}}), t.TempDir()
	for range 10 {
		if _, err := r.Step(t.Context()); err != nil {
			t.Fatal(err)
		}
		if len(r.Accounts.Braked()) > 0 {
			break
		}
	}
	want := r.Accounts.Braked()
	if len(want) == 0 {
		t.Fatal("no rate limit braked an account")
	}
	if b, _ := ReadBeat(filepath.Dir(r.Log.Path)); !slices.Equal(b.Braked, want) || b.Cap != 0 {
		t.Errorf("runner.json %+v, want braked %v and no campaign cap", b, want)
	}
}
