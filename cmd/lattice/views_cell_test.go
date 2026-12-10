package main

import (
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/gridview"
	"github.com/actava-ai/lattice/internal/pod"
	"github.com/actava-ai/lattice/internal/pool"
)

// A unit's cell says what it really does: between turns, its
// background work running, or nothing run for 5 minutes; a quiet screen
// mid tool call stays working; and a done unit with no answer is told
// from one with an answer.
func TestUnitCell(t *testing.T) {
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	between := func(f func(*pool.Status)) pool.Status {
		st := pool.Status{State: pool.Idle, Line: pod.BetweenTurns, Watched: true, Since: at, Updated: at.Add(time.Minute)}
		f(&st)
		return st
	}
	running := campaign.UnitState{State: campaign.Running, Agent: "a"}
	done := campaign.UnitState{State: campaign.Done, Agent: "a"}
	for _, c := range []struct {
		name    string
		us      campaign.UnitState
		st      pool.Status
		hollow  bool
		want    string
		wantNow string // a running cell's line, when it is not the screen's
	}{
		{"between turns, training", running, between(func(s *pool.Status) { s.Kids, s.CPUPct, s.GPUPct, s.Top = 1, 340, 92, "python train.py" }), false, gridview.Background, "python train.py, 340% CPU, GPU 92%"},
		{"between turns, its status names no process", running, between(func(s *pool.Status) { s.Kids, s.CPUPct = 2, 180 }), false, gridview.Background, "2 processes, 180% CPU"},
		{"between turns, idle 6 min", running, between(func(s *pool.Status) { s.Updated = at.Add(6 * time.Minute) }), false, gridview.Stalled, "between turns, nothing has run for 6 min"},
		{"between turns, idle 1 min", running, between(func(*pool.Status) {}), false, gridview.Working, ""},
		{"between turns, not watched", running, between(func(s *pool.Status) { s.Watched, s.Updated = false, at.Add(time.Hour) }), false, gridview.Working, ""},
		{"long tool call", running, pool.Status{State: pool.Idle, Line: `→ Bash {"command":"timeout 590 python3 run.py"}`}, false, gridview.Working, ""},
		{"printing", running, pool.Status{State: pool.Working, Line: "● Row 54 came back ok"}, false, gridview.Working, ""},
		{"asks", running, pool.Status{State: pool.Waiting, Line: pod.BetweenTurns}, false, gridview.Waiting, ""},
		{"done, no summary", done, pool.Status{State: pool.Done}, true, gridview.Hollow, ""},
		{"done, summary", done, pool.Status{State: pool.Done}, false, gridview.Done, ""},
		{"recovered, no summary", campaign.UnitState{State: campaign.Done, Fails: 1, Agent: "a"}, pool.Status{}, true, gridview.Hollow, ""},
	} {
		if got := unitCell(c.us, map[string]pool.Status{"a": c.st}, false, c.hollow); got != c.want {
			t.Errorf("%s: unitCell = %q, want %q", c.name, got, c.want)
		}
		want := c.wantNow
		if want == "" {
			want = c.st.Line
		}
		if got := runningLine(c.st); c.us.State == campaign.Running && got != want {
			t.Errorf("%s: line %q, want %q", c.name, got, want)
		}
	}
	if got := unitCell(running, nil, false, false); got != gridview.Working {
		t.Errorf("no live status: unitCell = %q, want working", got)
	}
}

// A done unit has no answer when its pod saw none or its results came home
// without one, unless it filed a finding; a unit that did not finish was
// not asked for one.
func TestUnitNoAnswer(t *testing.T) {
	for _, c := range []struct {
		name          string
		us            campaign.UnitState
		line, finding string
		want          bool
	}{
		{"the pod saw none", campaign.UnitState{State: campaign.Done, NoAnswer: true}, "result: success", "", true},
		{"its results came home without one", campaign.UnitState{State: campaign.Done}, noSummary, "", true},
		{"it ran again and left an answer: the results are the earlier attempt's", campaign.UnitState{State: campaign.Done, Checked: true}, noSummary, "", false},
		{"it ran again and left none", campaign.UnitState{State: campaign.Done, Checked: true, NoAnswer: true}, "result: success", "", true},
		{"a finding is an answer", campaign.UnitState{State: campaign.Done, NoAnswer: true}, "", "binding energy -9.1", false},
		{"it wrote summary.md", campaign.UnitState{State: campaign.Done}, "binding energy -9.1", "", false},
		{"failed", campaign.UnitState{State: campaign.Failed, NoAnswer: true}, "", "", false},
	} {
		if got := noAnswer(c.us, c.line, c.finding); got != c.want {
			t.Errorf("%s: noAnswer = %v, want %v", c.name, got, c.want)
		}
	}
}

// The units that ended without a result are one line of the Failed list;
// one alone opens, more show through the filter.
func TestUnitHollowItems(t *testing.T) {
	if got := hollowItems(nil); got != nil {
		t.Errorf("none: %+v", got)
	}
	one := hollowItems([]string{"u3"})
	if len(one) != 1 || one[0].Unit != "u3" || one[0].Units != nil || one[0].State != gridview.Hollow || one[0].Text != "ended without a result" {
		t.Errorf("one: %+v", one)
	}
	two := hollowItems([]string{"u3", "u7"})
	if len(two) != 1 || len(two[0].Units) != 2 || two[0].Group == "" {
		t.Errorf("two: %+v", two)
	}
}

// An ended campaign's summary counts the units that ended without a
// result beside done and failed.
func TestUnitEndedSummaryCountsHollow(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	got := endedSummary(campaign.Summary{State: "finished", Planned: 9, Done: 9}, 2, nil, 0, now)
	if want := "n = 9 · succeeded 9/9 (95% CI 70–100%), 2 without a result · $0.00"; !strings.HasPrefix(got, want) {
		t.Errorf("summary %q, want it to start %q", got, want)
	}
}

// The list of units that need a look is headed by what it holds: a unit
// that ended without a result did not fail.
func TestAlertsTitle(t *testing.T) {
	for _, tc := range []struct {
		failed, hollow int
		want           string
	}{
		{0, 0, "Failed"},
		{3, 0, "Failed"},
		{0, 2, "No result"},
		{1, 70, "Failed or no result"},
	} {
		if got := alertsTitle(tc.failed, tc.hollow); got != tc.want {
			t.Errorf("alertsTitle(%d, %d) = %q, want %q", tc.failed, tc.hollow, got, tc.want)
		}
	}
}

// A running unit's cell says how long it has run, against its time limit
// when it has one, and whether it is past it; a unit that is not running
// says nothing.
func TestUnitClock(t *testing.T) {
	limited, free := campaign.Unit{ID: "u", Time: 2 * time.Hour}, campaign.Unit{ID: "u"}
	t0 := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name       string
		u          campaign.Unit
		state      string
		after      time.Duration
		ran, limit string
		over       bool
	}{
		{"within its limit", limited, campaign.Running, 41 * time.Minute, "41m", "2h", false},
		{"past its limit", limited, campaign.Running, 2*time.Hour + 12*time.Minute, "2h12m", "2h", true},
		{"no limit", free, campaign.Running, 41 * time.Minute, "41m", "", false},
		{"its first seconds", free, campaign.Running, 12 * time.Second, "12s", "", false},
		{"ended", limited, campaign.Done, 5 * time.Hour, "", "", false},
		{"queued", limited, campaign.Pending, time.Hour, "", "", false},
	} {
		us := campaign.UnitState{State: tc.state, Started: t0}
		if ran, limit, over := unitClock(tc.u, us, t0.Add(tc.after)); ran != tc.ran || limit != tc.limit || over != tc.over {
			t.Errorf("%s: unitClock = %q, %q, %v; want %q, %q, %v", tc.name, ran, limit, over, tc.ran, tc.limit, tc.over)
		}
	}
}

// A running unit with work under its agent says what that work uses,
// whatever its screen shows, in its tile's border and in a line of its
// view; a box that does not watch its processes, or a unit with none, says
// only how long it has run.
func TestUnitUseAndNowLine(t *testing.T) {
	t0 := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	u := campaign.Unit{ID: "u", Time: 2 * time.Hour}
	running := campaign.UnitState{State: campaign.Running, Started: t0}
	train := pool.Status{State: pool.Working, Line: "● Reading the log", Watched: true, Kids: 3, CPUPct: 340, GPUPct: 92, Top: "python train.py"}
	for _, tc := range []struct {
		name     string
		u        campaign.Unit
		us       campaign.UnitState
		st       pool.Status
		use, now string
	}{
		{"working, training under it", u, running, train, "3 processes, 340% CPU, GPU 92%",
			"41m of 2h. Under it now: python train.py, 3 processes, 340% CPU, GPU 92%"},
		{"one process, no GPU", campaign.Unit{ID: "u"}, running, pool.Status{Watched: true, Kids: 1, CPUPct: 98, Top: "make test"}, "98% CPU",
			"41m. Under it now: make test, 98% CPU"},
		{"nothing under it", u, running, pool.Status{Watched: true}, "", "41m of 2h"},
		{"a box that does not watch", u, running, pool.Status{Kids: 3, CPUPct: 340}, "", "41m of 2h"},
		{"done", u, campaign.UnitState{State: campaign.Done, Started: t0}, train, "", ""},
	} {
		if got := unitUse(tc.us, tc.st); got != tc.use {
			t.Errorf("%s: unitUse = %q, want %q", tc.name, got, tc.use)
		}
		if got := unitNowLine(tc.u, tc.us, tc.st, t0.Add(41*time.Minute)); got != tc.now {
			t.Errorf("%s: unitNowLine = %q, want %q", tc.name, got, tc.now)
		}
	}
}
