package findings

import (
	"slices"
	"testing"

	"github.com/actava-ai/lattice/internal/pool"
)

func TestVisible(t *testing.T) {
	units := map[string]Unit{"done": {Done: true}, "run": {}}
	mk := func(unit string, kind string) Finding {
		return Finding{Discovery: pool.Discovery{Unit: unit, Kind: kind}}
	}
	tests := []struct {
		name, peers, self string
		f                 Finding
		show, full        bool
	}{
		{"independent: peer result hidden", "", "me", mk("done", ""), false, false},
		{"unknown value is independent", "all", "me", mk("done", ""), false, false},
		{"independent: peer blocker shown", "independent", "me", mk("run", KindBlocker), true, true},
		{"independent: own shown", "independent", "me", mk("me", ""), true, true},
		{"finished: done peer full", "finished", "me", mk("done", ""), true, true},
		{"finished: running peer result absent", "finished", "me", mk("run", ""), false, false},
		{"finished: running peer blocker full", "finished", "me", mk("run", KindBlocker), true, true},
		{"finished: own while running full", "finished", "run", mk("run", ""), true, true},
		{"headlines: peer headline only", "headlines", "me", mk("done", ""), true, false},
		{"headlines: own full", "headlines", "me", mk("me", ""), true, true},
		{"read: peer full", "read", "me", mk("run", ""), true, true},
		{"empty self never matches a unit-less finding", "independent", "", Finding{}, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			show, full := Visible(tt.f, tt.peers, tt.self, units)
			if show != tt.show || full != tt.full {
				t.Errorf("got (%v,%v), want (%v,%v)", show, full, tt.show, tt.full)
			}
		})
	}
}

func TestHistory(t *testing.T) {
	recs := []pool.Discovery{
		rec("a", "c-u-1", 0, nil),
		rec("b", "c-u-1", 2, func(d *pool.Discovery) { d.Action, d.Target = actReplace, "a" }),
		rec("c", "c-u-1", 4, func(d *pool.Discovery) { d.Action, d.Target = actReplace, "b" }),
		change("x1", "c-v-1", "v", actRetract, "b", "not mine", 3), // ignored: another unit's
		change("x2", "c-u-1", "u", actRetract, "c", "wrong again", 5),
		rec("z", "c-u-1", 1, nil), // unrelated
	}
	ids := func(fs []Finding) []string {
		var s []string
		for _, f := range fs {
			s = append(s, f.ID)
		}
		return s
	}
	want := []string{"a", "b", "c", "x2"}
	for _, from := range []string{"a", "b", "c"} {
		got := History(recs, map[string]Unit{"u": {Latest: 1}}, from)
		if !slices.Equal(ids(got), want) {
			t.Errorf("History(%s) = %v, want %v", from, ids(got), want)
		}
	}
	if got := History(recs, nil, "c"); got[3].Status != Retracted || got[3].Why != "wrong again" {
		t.Errorf("change record %+v", got[3])
	}
	if got := History(recs, nil, "nope"); got != nil {
		t.Errorf("unknown id: %v", got)
	}
	if got := History(recs, nil, "z"); !slices.Equal(ids(got), []string{"z"}) {
		t.Errorf("unrelated chain: %v", ids(got))
	}
}
