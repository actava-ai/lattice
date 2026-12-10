package campaign

import (
	"slices"
	"testing"
	"time"
)

var causeNow = time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)

// A failure's cause says what failures alike share: an account's refusal by
// kind, account and reset; anything else by its message with the fixed
// prefixes, numbers, paths, times and unit names taken out.
func TestCause(t *testing.T) {
	ids := map[string]bool{"alpha": true, "fund-002": true, "fund-429": true}
	tests := []struct {
		name    string
		note    string
		account string
		want    string
	}{
		{"usage limit", "failed: lattice: claude did not finish cleanly: You've hit your usage limit", "", "usage limit"},
		{"the agent's wording", "failed: lattice: the agent did not finish cleanly: You've hit your usage limit", "", "usage limit"},
		{"5-hour limit with account and reset", "failed: lattice: the agent did not finish cleanly: You've hit your 5-hour limit · resets 4:20am (UTC)", "acct3", "5-hour limit · acct3, resets 04:20"},
		{"reset without an account", "You've hit your weekly limit · resets 4:20am (UTC)", "", "weekly limit · resets 04:20"},
		{"rate limit", "failed: API Error: 429 rate limit exceeded", "acct1", "rate limit · acct1"},
		{"sign-in", "failed: lattice: claude did not finish cleanly: Failed to authenticate. API Error: 401", "acct2", "sign-in failed · acct2"},
		{"the view's own prefix", "failed after 2 attempts: failed: lattice: claude did not finish cleanly: You've hit your usage limit", "", "usage limit"},
		{"tmux exit status", "failed: start failed: tmux new-session: exit status 1: command too long", "", "start failed: tmux new-session: exit status 1: command too long"},
		{"a pod's name", "lost: its worker pod sweep-w001 is gone", "", "lost: its worker pod … is gone"},
		{"paths", "failed: open /lattice/results/c/fund-002/summary.md: no such file", "", "open …: no such file"},
		{"home path", "failed: ~/proj/AGENT.md is missing", "", "… is missing"},
		{"times", "failed: timed out at 14:05:33 after 30 min", "", "timed out at … after N min"},
		{"unit names without digits", "failed: needs alpha, which failed", "", "needs …, which failed"},
		{"first clause only", "failed: data is empty; the agent tried 3 times. It gave up", "", "data is empty"},
		{"empty", "", "", "no reason given"},
		{"a unit's path is not a rate limit", "failed: open /lattice/results/c/fund-429/summary.md: no such file", "", "open …: no such file"},
		{"a unit's name is not a rate limit", "failed: needs fund-429", "", "needs …"},
		{"a pod's name is not an overload", "lost: its worker pod sweep-w529 is gone", "", "lost: its worker pod … is gone"},
		{"an agent's turn limit is not a quota", "failed: max turns limit reached", "", "max turns limit reached"},
		{"an exit status keeps its number", "failed: exit status 137", "", "exit status 137"},
		{"an error code keeps its number", "failed: python exited with code 2 after 40 s", "", "python exited with code 2 after N s"},
		// Four notes campaigns recorded, their names made generic.
		{"a unit never started", "lost: never started in sweep-w003", "", "lost: never started in …"},
		{"a missing module keeps its name", "failed: ModuleNotFoundError: No module named 'fit_kit'", "", "ModuleNotFoundError: No module named 'fit_kit'"},
		{"an errno and a path", "failed: PermissionError: [Errno 13] Permission denied: '/lattice/data/sweep/models'", "", "PermissionError: [Errno N] Permission denied: '…'"},
		{"an engine's error ends at its first sentence", "failed: RuntimeError: Engine core initialization failed. See root cause above. Failed core proc(s): {}", "", "RuntimeError: Engine core initialization failed"},
		// Three notes no campaign has recorded yet, constructed as the pod
		// would now write them: an error line kept with its prefix (the
		// second is a line of a unit's kept log), and the exit of a unit
		// whose screen held only noise. Alike ones share a cause whatever
		// the process id or clock.
		{"a process tag loses its pid", "failed: (EngineCore pid=33160) ValueError: No available memory for the cache blocks.", "", "(EngineCore pid=N) ValueError: No available memory for the cache blocks."},
		{"a log line loses its clock", "failed: (EngineCore pid=2611) ERROR 12-04 00:06:30 [core.py:1757] ValueError: No available memory for the cache blocks.", "", "(EngineCore pid=N) ERROR … … [core.py:N] ValueError: No available memory for the cache blocks."},
		{"a signal's exit", "failed: exit status 143", "", "exit status 143"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			us := UnitState{State: Failed, Note: tc.note, Account: tc.account}
			if got := Cause(us, ids, causeNow); got != tc.want {
				t.Errorf("Cause(%q) = %q, want %q", tc.note, got, tc.want)
			}
		})
	}
}

// Failed units group by cause, most first, each group's units in spec
// order; a tie keeps the order of the group's first unit.
func TestFailedGroups(t *testing.T) {
	spec := Spec{Units: []Unit{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "d"}, {ID: "e"}, {ID: "f"}}}
	limit := "failed: lattice: claude did not finish cleanly: You've hit your usage limit"
	st := &State{Units: map[string]UnitState{
		"a": {State: Failed, Note: "failed: start failed: tmux new-session: exit status 1: command too long"},
		"b": {State: Failed, Note: limit},
		"c": {State: Done},
		"d": {State: Failed, Note: "failed: lattice: the agent did not finish cleanly: You've hit your usage limit"},
		"e": {State: Failed, Note: "lost: its worker pod p-w001 is gone"},
		"f": {State: Failed, Note: "lost: its worker pod p-w002 is gone"},
	}}
	got := FailedGroups(spec, st, causeNow)
	want := []FailGroup{
		{Cause: "usage limit", Units: []string{"b", "d"}},
		{Cause: "lost: its worker pod … is gone", Units: []string{"e", "f"}},
		{Cause: "start failed: tmux new-session: exit status 1: command too long", Units: []string{"a"}},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i].Cause != want[i].Cause || !slices.Equal(got[i].Units, want[i].Units) {
			t.Errorf("group %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// An account's refusals are one group whatever their reset times, keyed
// without them so a filter on the group outlives a reset; the line says the
// latest reset.
func TestFailedGroupsKeyAnAccountWithoutItsReset(t *testing.T) {
	spec := Spec{Units: []Unit{{ID: "a"}, {ID: "b"}, {ID: "c"}}}
	st := &State{Units: map[string]UnitState{
		"a": {State: Failed, Account: "acct3", Note: "You've hit your 5-hour limit · resets 4:20am (UTC)"},
		"b": {State: Failed, Account: "acct3", Note: "You've hit your 5-hour limit · resets 6:10am (UTC)"},
		"c": {State: Failed, Account: "acct1", Note: "You've hit your 5-hour limit · resets 4:20am (UTC)"},
	}}
	got := FailedGroups(spec, st, causeNow)
	if len(got) != 2 || !slices.Equal(got[0].Units, []string{"a", "b"}) || got[0].Cause != "5-hour limit · acct3, resets 06:10" {
		t.Fatalf("got %+v", got)
	}
	later := FailedGroups(spec, st, causeNow.Add(7*time.Hour)) // both resets passed: tomorrow's
	if later[0].Key != got[0].Key {
		t.Errorf("key %q changed to %q", got[0].Key, later[0].Key)
	}
}

// A need that failed is met when on_fail is "skip": the scheduler and the
// view count needs the same way.
func TestNeedsLeft(t *testing.T) {
	u := Unit{ID: "final", Needs: []string{"a", "b", "c"}}
	st := &State{Units: map[string]UnitState{"a": {State: Done}, "b": {State: Failed}, "c": {State: Running}}}
	for _, tc := range []struct {
		onFail string
		want   []string
	}{{"stop", []string{"b", "c"}}, {"skip", []string{"c"}}} {
		if got := NeedsLeft(Spec{OnFail: tc.onFail}, st, u); !slices.Equal(got, tc.want) {
			t.Errorf("on_fail %s: NeedsLeft = %v, want %v", tc.onFail, got, tc.want)
		}
	}
}
