package main

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/pool"
)

// A queued unit's line says what it waits for while the campaign runs:
// its needs not yet met, counted as the scheduler counts them, a resume, an
// account after one turned it away, else a slot. The runner
// records no reason of its own (memory), so none is made up.
func TestQueuedWhy(t *testing.T) {
	units := []campaign.Unit{
		{ID: "a"}, {ID: "b"}, {ID: "c"},
		{ID: "final", Needs: []string{"a", "b", "c"}},
		{ID: "one", Needs: []string{"a"}},
		{ID: "free"},
	}
	done := campaign.UnitState{State: campaign.Done}
	limit := "failed: lattice: claude did not finish cleanly: You've hit your usage limit"
	tests := []struct {
		name   string
		onFail string
		units  map[string]campaign.UnitState
		paused bool
		unit   int
		want   string
	}{
		{"needs not yet done", "stop", map[string]campaign.UnitState{"a": done, "b": {State: campaign.Running}}, false, 3, "needs 2 of 3 units"},
		{"a failed need under skip is met", "skip", map[string]campaign.UnitState{"a": done, "b": {State: campaign.Failed}, "c": {State: campaign.Running}}, false, 3, "needs 1 of 3 units"},
		{"one need names it", "stop", map[string]campaign.UnitState{"a": {State: campaign.Running}}, false, 4, "needs a"},
		{"needs done: a slot", "stop", map[string]campaign.UnitState{"a": done, "b": done, "c": done}, false, 3, "waiting for a slot"},
		{"no needs: a slot", "stop", nil, false, 5, "waiting for a slot"},
		{"paused", "stop", nil, true, 5, "paused, no new starts"},
		{"turned away by an account", "stop", map[string]campaign.UnitState{"free": {State: campaign.Pending, Refused: 1, Account: "acct2", Note: limit}}, false, 5, "turned away: usage limit · acct2, waits for an account"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			spec := campaign.Spec{Units: units, OnFail: tc.onFail}
			st := campaign.NewState(spec)
			maps.Copy(st.Units, tc.units)
			st.Paused = tc.paused
			if got := queuedWhy(spec, st, spec.Units[tc.unit], campaign.UnitIDs(spec), time.Now()); got != tc.want {
				t.Errorf("queuedWhy = %q, want %q", got, tc.want)
			}
		})
	}
}

// A finding's detail says its unit's state now: a unit waiting for its next
// attempt is retrying, not queued.
func TestUnitNow(t *testing.T) {
	for _, tc := range []struct {
		us   campaign.UnitState
		want string
	}{
		{campaign.UnitState{State: campaign.Done, Attempts: 1}, "done, attempt 1"},
		{campaign.UnitState{State: campaign.Pending, Attempts: 1, Fails: 1}, "retrying"},
		{campaign.UnitState{State: campaign.Pending}, "queued"},
		{campaign.UnitState{State: campaign.Running, Attempts: 2, Fails: 1}, "running, attempt 2"},
	} {
		if got := unitNow(tc.us); got != tc.want {
			t.Errorf("unitNow(%+v) = %q, want %q", tc.us, got, tc.want)
		}
	}
}

// The Failed list is a line a cause, most first: a group says its cause and
// holds its units; a unit alone keeps its whole note. A finding says its
// unit's state now ((d)).
func TestCampaignItemsGroupFailedByCause(t *testing.T) {
	limit := "failed: lattice: claude did not finish cleanly: You've hit your usage limit"
	spec := campaign.Spec{Units: []campaign.Unit{{ID: "fund-002"}, {ID: "fund-008"}, {ID: "solo"}, {ID: "fund-012"}}}
	st := &campaign.State{Units: map[string]campaign.UnitState{
		"fund-002": {State: campaign.Failed, Attempts: 2, Note: limit},
		"fund-008": {State: campaign.Failed, Attempts: 2, Note: limit},
		"solo":     {State: campaign.Failed, Attempts: 2, Note: "failed: start failed: tmux new-session: exit status 1: command too long"},
		"fund-012": {State: campaign.Failed, Attempts: 1, Note: limit},
	}}
	feed := []pool.Discovery{{Unit: "solo", Agent: "c-solo-2", Headline: "x"}}
	failed, recent := campaignItems(spec, st, campaign.FoldFeed(st, feed), time.Now())
	if len(failed) != 2 {
		t.Fatalf("failed = %+v, want 2 lines", failed)
	}
	if g := failed[0]; g.Unit != "fund-002" || g.Text != "usage limit" || !slices.Equal(g.Units, []string{"fund-002", "fund-008", "fund-012"}) {
		t.Errorf("group = %+v", g)
	}
	if one := failed[1]; one.Unit != "solo" || one.Units != nil || one.Text != "failed after 2 attempts: "+st.Units["solo"].Note {
		t.Errorf("a unit alone = %+v", one)
	}
	if len(recent) != 1 || recent[0].UnitNow != "failed, attempt 2" {
		t.Errorf("finding's unit now = %+v", recent)
	}
}
