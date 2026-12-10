package findings

import (
	"strings"
	"testing"

	"github.com/actava-ai/lattice/internal/pool"
)

func shortRecs() []pool.Discovery {
	u := func(unit string) func(*pool.Discovery) { return func(d *pool.Discovery) { d.Unit = unit } }
	return []pool.Discovery{
		rec("0000000000000000300-c-g1-1", "c-g1-1", 3, u("g1")),
		rec("0000000000000000100-c-g1-1", "c-g1-1", 1, u("g1")),
		rec("0000000000000000200-c-g2-1", "c-g2-1", 2, u("g2")),
		change("0000000000000000150-c-g1-1", "c-g1-1", "g1", "retract", "0000000000000000100-c-g1-1", "x", 15),
		change("0000000000000000250-lattice", "lattice", "", "dismiss", "0000000000000000200-c-g2-1", "x", 25),
		rec("0000000000000000400-c-g1-2", "c-g1-2", 4, func(d *pool.Discovery) { d.Unit, d.Action, d.Target = "g1", "replace", "0000000000000000300-c-g1-1" }),
		rec("0000000000000000500-w1", "w1", 5, func(d *pool.Discovery) { d.Campaign, d.Unit, d.Pool = "", "", "p" }),
	}
}

func TestShortIDs(t *testing.T) {
	got := ShortIDs(shortRecs())
	want := map[string]string{
		"0000000000000000100-c-g1-1": "g1/1", // ordinal in full-id order, not slice order
		"0000000000000000300-c-g1-1": "g1/2", // the retract between them is not counted
		"0000000000000000400-c-g1-2": "g1/3", // a replace record is a finding
		"0000000000000000200-c-g2-1": "g2/1", // its own who counts apart; the dismiss is no finding
		"0000000000000000500-w1":     "w1/1", // a pool agent is its own who
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("ShortIDs[%s] = %q, want %q", k, got[k], v)
		}
	}
}

func TestResolve(t *testing.T) {
	recs := shortRecs()
	tests := []struct {
		name, in, want, errHas string
	}{
		{"short", "g1/2", "0000000000000000300-c-g1-1", ""},
		{"short of a replace record", "g1/3", "0000000000000000400-c-g1-2", ""},
		{"pool agent", "w1/1", "0000000000000000500-w1", ""},
		{"full id", "0000000000000000200-c-g2-1", "0000000000000000200-c-g2-1", ""},
		{"surrounding space", " g2/1 ", "0000000000000000200-c-g2-1", ""},
		{"unknown ordinal", "g1/9", "", "no finding g1/9"},
		{"unknown who", "zz/1", "", "no finding zz/1"},
		{"zero", "g1/0", "", "no finding g1/0"},
		{"malformed", "g1", "", "no finding g1"},
		{"not a number", "g1/x", "", "no finding g1/x"},
		{"unknown full id", "0000000000000000999-c-g1-1", "", "no finding 0000000000000000999-c-g1-1"},
		{"empty", "", "", "no finding"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Resolve(recs, tc.in)
			if tc.errHas != "" {
				if err == nil || !strings.Contains(err.Error(), tc.errHas) {
					t.Fatalf("err = %v, want it to name %q", err, tc.errHas)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("Resolve(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
			}
		})
	}
}

func TestFoldCarriesShortIDs(t *testing.T) {
	for _, f := range Fold(shortRecs(), nil) {
		if f.Short == "" || !strings.Contains(f.Short, "/") {
			t.Errorf("finding %s has no short id: %q", f.ID, f.Short)
		}
	}
}

func TestHistoryAcceptsShortAndFull(t *testing.T) {
	recs := shortRecs()
	a := History(recs, nil, "g1/2")
	b := History(recs, nil, "0000000000000000300-c-g1-1")
	if len(a) == 0 || len(a) != len(b) {
		t.Fatalf("short gave %d lines, full %d", len(a), len(b))
	}
	if got := History(recs, nil, "g9/1"); got != nil {
		t.Errorf("unknown id gave %v", got)
	}
}
