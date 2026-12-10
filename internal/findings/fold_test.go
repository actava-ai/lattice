package findings

import (
	"fmt"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

var t0 = time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

func rec(id, agent string, mins int, mut func(*pool.Discovery)) pool.Discovery {
	d := pool.Discovery{
		ID: id, Agent: agent, Campaign: "c", Unit: "u", Pool: "p",
		At: t0.Add(time.Duration(mins) * time.Minute), Importance: "normal", Headline: id,
	}
	if mut != nil {
		mut(&d)
	}
	return d
}

func change(id, agent, unit, action, target, reason string, mins int) pool.Discovery {
	return rec(id, agent, mins, func(d *pool.Discovery) {
		d.Unit, d.Action, d.Target, d.Reason, d.Headline = unit, action, target, reason, ""
	})
}

func TestFold(t *testing.T) {
	blocker := func(d *pool.Discovery) { d.Kind = KindBlocker }
	type want struct{ status, why string }
	tests := []struct {
		name  string
		recs  []pool.Discovery
		units map[string]Unit
		want  map[string]want
		count int
	}{
		{"open result", []pool.Discovery{rec("a", "c-u-1", 0, nil)},
			map[string]Unit{"u": {Latest: 1}}, map[string]want{"a": {Open, ""}}, 1},
		{"result superseded by a later attempt", []pool.Discovery{rec("a", "c-u-1", 0, nil)},
			map[string]Unit{"u": {Latest: 2}}, map[string]want{"a": {Superseded, "superseded by attempt 2"}}, 1},
		{"blocker stays open while the retry runs", []pool.Discovery{rec("a", "c-u-1", 0, blocker)},
			map[string]Unit{"u": {Latest: 2}}, map[string]want{"a": {Open, ""}}, 1},
		{"blocker superseded once the retry ended done", []pool.Discovery{rec("a", "c-u-1", 0, blocker)},
			map[string]Unit{"u": {Latest: 2, Done: true}}, map[string]want{"a": {Superseded, "its unit ended done"}}, 1},
		{"blocker superseded when its own attempt ended done", []pool.Discovery{rec("a", "c-u-1", 0, blocker)},
			map[string]Unit{"u": {Latest: 1, Done: true}}, map[string]want{"a": {Superseded, "its unit ended done"}}, 1},
		{"blocker stays open while its own attempt runs", []pool.Discovery{rec("a", "c-u-1", 0, blocker)},
			map[string]Unit{"u": {Latest: 1}}, map[string]want{"a": {Open, ""}}, 1},
		{"blocker stays open when its unit failed", []pool.Discovery{rec("a", "c-u-2", 0, blocker)},
			map[string]Unit{"u": {Latest: 2}}, map[string]want{"a": {Open, ""}}, 1},
		{"blocker of a later attempt than the state knows stays open", []pool.Discovery{rec("a", "c-u-3", 0, blocker)},
			map[string]Unit{"u": {Latest: 2, Done: true}}, map[string]want{"a": {Open, ""}}, 1},
		{"result of the latest attempt stays open when it ended done", []pool.Discovery{rec("a", "c-u-1", 0, nil)},
			map[string]Unit{"u": {Latest: 1, Done: true}}, map[string]want{"a": {Open, ""}}, 1},
		{"retracted by its own unit", []pool.Discovery{rec("a", "c-u-1", 0, nil), change("x", "c-u-1", "u", "retract", "a", "wrong premise", 1)},
			map[string]Unit{"u": {Latest: 1}}, map[string]want{"a": {Retracted, "wrong premise"}}, 1},
		{"retract from another unit is ignored", []pool.Discovery{rec("a", "c-u-1", 0, nil), change("x", "c-v-1", "v", "retract", "a", "nope", 1)},
			map[string]Unit{"u": {Latest: 1}}, map[string]want{"a": {Open, ""}}, 1},
		{"replace", []pool.Discovery{rec("old", "c-u-1", 0, nil), rec("new", "c-u-1", 1, func(d *pool.Discovery) { d.Action, d.Target = "replace", "old" })},
			map[string]Unit{"u": {Latest: 1}}, map[string]want{"old": {Superseded, "replaced by u/1"}, "new": {Open, ""}}, 2},
		{"dismiss by lattice", []pool.Discovery{rec("a", "c-u-1", 0, nil), change("x", "lattice", "other", "dismiss", "a", "fixed", 1)},
			map[string]Unit{"u": {Latest: 1}}, map[string]want{"a": {Dismissed, "fixed"}}, 1},
		{"change aimed at an unknown id", []pool.Discovery{rec("a", "c-u-1", 0, nil), change("x", "lattice", "", "dismiss", "zzz", "r", 1)},
			map[string]Unit{"u": {Latest: 1}}, map[string]want{"a": {Open, ""}}, 1},
		{"pool: no attempts", []pool.Discovery{rec("a", "w1", 0, func(d *pool.Discovery) { d.Campaign, d.Unit = "", "" })},
			nil, map[string]want{"a": {Open, ""}}, 1},
		{"pool agent retracts its own", []pool.Discovery{rec("a", "w1", 0, func(d *pool.Discovery) { d.Campaign, d.Unit = "", "" }),
			change("x", "w1", "", "retract", "a", "mine", 1)},
			nil, map[string]want{"a": {Retracted, "mine"}}, 1},
		{"pool agent retract of another's is ignored", []pool.Discovery{rec("a", "w1", 0, func(d *pool.Discovery) { d.Campaign, d.Unit = "", "" }),
			change("x", "w2", "", "retract", "a", "nope", 1)},
			nil, map[string]want{"a": {Open, ""}}, 1},
		{"unparsable agent", []pool.Discovery{rec("a", "laptop", 0, nil)},
			map[string]Unit{"u": {Latest: 3}}, map[string]want{"a": {Open, ""}}, 1},
		{"last change wins", []pool.Discovery{rec("a", "c-u-1", 0, nil),
			change("x2", "lattice", "", "dismiss", "a", "late", 5), change("x1", "c-u-1", "u", "retract", "a", "early", 2)},
			map[string]Unit{"u": {Latest: 1}}, map[string]want{"a": {Dismissed, "late"}}, 1},
		{"dismiss then restore: open again", []pool.Discovery{rec("a", "c-u-1", 0, nil),
			change("x1", "lattice", "", "dismiss", "a", "wrong", 1), change("x2", "lattice", "", "restore", "a", "", 2)},
			map[string]Unit{"u": {Latest: 1}}, map[string]want{"a": {Open, ""}}, 1},
		{"restore then dismiss: dismissed", []pool.Discovery{rec("a", "c-u-1", 0, nil),
			change("x1", "lattice", "", "dismiss", "a", "first", 1), change("x2", "lattice", "", "restore", "a", "", 2),
			change("x3", "lattice", "", "dismiss", "a", "again", 3)},
			map[string]Unit{"u": {Latest: 1}}, map[string]want{"a": {Dismissed, "again"}}, 1},
		{"restore of a superseded finding stays superseded", []pool.Discovery{rec("a", "c-u-1", 0, nil),
			change("x1", "lattice", "", "dismiss", "a", "wrong", 1), change("x2", "lattice", "", "restore", "a", "", 2)},
			map[string]Unit{"u": {Latest: 2}}, map[string]want{"a": {Superseded, "superseded by attempt 2"}}, 1},
		{"restore of a retracted finding leaves it retracted", []pool.Discovery{rec("a", "c-u-1", 0, nil),
			change("x0", "c-u-1", "u", "retract", "a", "mine", 1), change("x1", "lattice", "", "dismiss", "a", "wrong", 2),
			change("x2", "lattice", "", "restore", "a", "", 3)},
			map[string]Unit{"u": {Latest: 1}}, map[string]want{"a": {Retracted, "mine"}}, 1},
		{"restore of a finding never dismissed changes nothing", []pool.Discovery{rec("a", "c-u-1", 0, nil),
			change("x2", "lattice", "", "restore", "a", "", 2)},
			map[string]Unit{"u": {Latest: 1}}, map[string]want{"a": {Open, ""}}, 1},
		{"restore from a unit is ignored", []pool.Discovery{rec("a", "c-u-1", 0, nil),
			change("x1", "lattice", "", "dismiss", "a", "wrong", 1), change("x2", "c-u-1", "u", "restore", "a", "", 2)},
			map[string]Unit{"u": {Latest: 1}}, map[string]want{"a": {Dismissed, "wrong"}}, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Fold(tc.recs, tc.units)
			if len(got) != tc.count {
				t.Fatalf("got %d findings, want %d: %+v", len(got), tc.count, got)
			}
			for _, f := range got {
				w, ok := tc.want[f.ID]
				if !ok {
					t.Fatalf("unexpected finding %q", f.ID)
				}
				if f.Status != w.status || f.Why != w.why {
					t.Errorf("%s = (%q, %q), want (%q, %q)", f.ID, f.Status, f.Why, w.status, w.why)
				}
			}
		})
	}
}

func TestFoldFields(t *testing.T) {
	recs := []pool.Discovery{
		rec("old", "c-u-1", 0, nil),
		rec("new", "c-u-1", 1, func(d *pool.Discovery) { d.Action, d.Target = "replace", "old" }),
		rec("b", "c-w-1", 2, nil),
		change("x", "lattice", "", "dismiss", "b", "fixed", 3),
	}
	by := map[string]Finding{}
	for _, f := range Fold(recs, nil) {
		by[f.ID] = f
	}
	if by["old"].ReplacedBy != "u/2" || by["new"].Replaces != "u/3" {
		t.Errorf("chain: old=%+v new=%+v", by["old"], by["new"])
	}
	if by["b"].By != "lattice" || !by["b"].Changed.Equal(t0.Add(3*time.Minute)) {
		t.Errorf("dismiss: By=%q Changed=%v", by["b"].By, by["b"].Changed)
	}
}

func TestFoldOrder(t *testing.T) {
	recs := []pool.Discovery{
		rec("normal-old", "c-a-1", 0, func(d *pool.Discovery) { d.Unit = "a" }),
		rec("stale", "c-s-1", 9, func(d *pool.Discovery) { d.Unit = "s" }),
		rec("normal-new", "c-b-1", 5, func(d *pool.Discovery) { d.Unit = "b" }),
		rec("high-old", "c-h-1", 1, func(d *pool.Discovery) { d.Unit, d.Importance = "h", pool.High }),
	}
	units := map[string]Unit{"s": {Latest: 2}, "a": {Latest: 1}, "b": {Latest: 1}, "h": {Latest: 1}}
	var ids []string
	for _, f := range Fold(recs, units) {
		ids = append(ids, f.ID)
	}
	want := []string{"high-old", "normal-new", "normal-old", "stale"}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("order = %v, want %v", ids, want)
		}
	}
}

func TestFoldDerivesIDFromFeedName(t *testing.T) {
	d := rec("", "c-u-1", 0, nil)
	got := Fold([]pool.Discovery{d}, nil)
	if len(got) != 1 || got[0].ID != fmt.Sprintf("%019d-%s", d.At.UnixNano(), d.Agent) {
		t.Fatalf("got %+v", got)
	}
}

func TestAttempt(t *testing.T) {
	tests := []struct {
		name string
		d    pool.Discovery
		want int
	}{
		{"parses", pool.Discovery{Campaign: "c", Unit: "u", Agent: "c-u-3"}, 3},
		{"dashes in names", pool.Discovery{Campaign: "wsp-pilot", Unit: "sq-1", Agent: "wsp-pilot-sq-1-12"}, 12},
		{"no campaign", pool.Discovery{Unit: "u", Agent: "u-2"}, 0},
		{"other agent", pool.Discovery{Campaign: "c", Unit: "u", Agent: "laptop"}, 0},
		{"not a number", pool.Discovery{Campaign: "c", Unit: "u", Agent: "c-u-x"}, 0},
		{"other unit", pool.Discovery{Campaign: "c", Unit: "u", Agent: "c-v-2"}, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Attempt(tc.d); got != tc.want {
				t.Errorf("Attempt = %d, want %d", got, tc.want)
			}
		})
	}
}
