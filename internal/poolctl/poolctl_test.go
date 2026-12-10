package poolctl

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

func agents(names ...string) []pool.Agent {
	out := make([]pool.Agent, len(names))
	for i, n := range names {
		out[i] = pool.Agent{Name: n}
	}
	return out
}

func TestPack(t *testing.T) {
	for _, tc := range []struct {
		per   int
		boxes []string
	}{
		{1, []string{"a1", "a2", "a3"}},
		{0, []string{"a1", "a2", "a3"}},
		{2, []string{"a-b001", "a-b002"}},
		{8, []string{"a-b001"}},
	} {
		var got []string
		total := 0
		for _, s := range Pack("a", agents("a1", "a2", "a3"), tc.per) {
			got = append(got, s.Sandbox)
			total += len(s.Agents)
		}
		if !slices.Equal(got, tc.boxes) || total != 3 {
			t.Errorf("per %d: boxes %v (%d agents), want %v", tc.per, got, total, tc.boxes)
		}
	}
}

func TestRegistryRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "pools", "p", "boxes.json")
	r, err := loadRegistry(p)
	if err != nil || len(r.Boxes) != 0 {
		t.Fatalf("missing registry: %v, %v", r, err)
	}
	r.Boxes["b1"] = Box{ID: "sb-1", Agents: []string{"x", "y"}}
	if err := r.save(p); err != nil {
		t.Fatal(err)
	}
	r2, err := loadRegistry(p)
	if err != nil {
		t.Fatal(err)
	}
	if name, b, ok := r2.BoxOf("y"); !ok || name != "b1" || b.ID != "sb-1" {
		t.Errorf("BoxOf(y) = %s %+v %v", name, b, ok)
	}
	if _, _, ok := r2.BoxOf("z"); ok {
		t.Error("BoxOf(z): want not found")
	}
}

func TestLostAndSilent(t *testing.T) {
	now := time.Now()
	old := now.Add(-time.Minute)
	reg := Registry{Boxes: map[string]Box{
		"live":  {ID: "sb-live", Agents: []string{"a"}, Created: old},
		"dead":  {ID: "sb-dead", Agents: []string{"b"}, Created: old},
		"quiet": {ID: "sb-quiet", Agents: []string{"c"}, Created: old},
		"new":   {ID: "sb-new", Agents: []string{"d"}, Created: now},
	}}
	running := map[string]bool{"sb-live": true}
	sts := []pool.Status{
		{Name: "a", Pool: "p", Sandbox: "live", State: pool.Working},
		{Name: "b", Pool: "p", Sandbox: "dead", State: pool.Working},
		{Name: "gone", Pool: "p", Sandbox: "rm-ed", State: pool.Idle},
		{Name: "other", Pool: "q", Sandbox: "live", State: pool.Idle},
	}
	mine := Mine(sts, "p", reg)
	if len(mine) != 2 {
		t.Fatalf("Mine kept %d, want a and b (gone was removed, other is pool q)", len(mine))
	}
	MarkLost(mine, reg, running)
	if mine[0].State != pool.Working || mine[1].State != pool.Lost {
		t.Errorf("MarkLost: a=%s b=%s, want working and lost", mine[0].State, mine[1].State)
	}
	silent := Silent("p", mine, reg, running, now)
	if len(silent) != 1 || silent[0].Name != "c" || silent[0].State != pool.Lost {
		t.Errorf("Silent = %+v; want c lost (its box never reported; d's box is too new to judge)", silent)
	}
}
