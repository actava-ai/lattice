package poolctl

import (
	"context"
	"maps"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

func testCtl(t *testing.T) *Ctl {
	t.Helper()
	return &Ctl{B: &fakeBackend{vol: pool.FullVolume}, Cfg: pool.Config{Name: "p"}, Dir: t.TempDir()}
}

// A worker pod's box leaves boxes.json once its sandbox has been missing
// from two indexes in a row; one miss, a young box, a fixed box and the
// hub stay.
func TestPruneDeadWorkers(t *testing.T) {
	now := time.Now()
	old := now.Add(-time.Hour)
	c := testCtl(t)
	reg := Registry{Boxes: map[string]Box{
		"c-w001":       {ID: "sb-1", Slots: 4, Campaign: "c", Created: old}, // dead
		"c-w002":       {ID: "sb-2", Slots: 4, Campaign: "c", Created: old}, // running
		"c-w003":       {ID: "sb-3", Slots: 4, Campaign: "c", Created: now}, // just started
		"a1":           {ID: "sb-4", Agents: []string{"a1"}, Created: old},  // fixed box
		pool.HubBox:    {ID: "sb-5", Slots: 1, Created: old},                // never pruned
		"c-w004-flaky": {ID: "sb-6", Slots: 4, Campaign: "c", Created: old}, // missing once, then back
		"c-w005-fresh": {ID: "sb-7", Slots: 4, Campaign: "c", Created: old}, // never listed, but its pod writes: the list is wrong
	}}
	if err := reg.save(c.registryPath()); err != nil {
		t.Fatal(err)
	}
	reported := podsGone(t)
	rounds := []struct {
		running map[string]bool
		dead    []string
	}{
		{map[string]bool{"sb-2": true}, nil},
		{map[string]bool{"sb-2": true, "sb-6": true}, []string{"c-w001"}},
		{map[string]bool{"sb-2": true}, nil},
	}
	for i, rd := range rounds {
		cur, err := c.Registry()
		if err != nil {
			t.Fatal(err)
		}
		dead := c.deadWorkers(cur, rd.running, map[string]bool{"c-w005-fresh": true}, now)
		if !slices.Equal(dead, rd.dead) {
			t.Fatalf("index %d: dead %v, want %v", i+1, dead, rd.dead)
		}
		if len(dead) > 0 {
			c.prune(t.Context(), dead)
		}
	}
	after, err := c.Registry()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"c-w002", "c-w003", "a1", pool.HubBox, "c-w004-flaky", "c-w005-fresh"} {
		if _, ok := after.Boxes[name]; !ok {
			t.Errorf("%s was dropped", name)
		}
	}
	if _, ok := after.Boxes["c-w001"]; ok {
		t.Error("c-w001 is still in boxes.json")
	}
	if !slices.Equal(*reported, []string{"c-w001/c"}) {
		t.Errorf("reported %v, want [c-w001/c]", *reported)
	}
	if c.Live("c-w001") {
		t.Error("a dropped box still reads as live")
	}
}

// podsGone records the boxes PodGone hears of as "box/campaign", in the
// order of its calls and by name within one.
func podsGone(t *testing.T) *[]string {
	t.Helper()
	var got []string
	old := PodGone
	PodGone = func(gone map[string]Box) {
		for _, box := range slices.Sorted(maps.Keys(gone)) {
			got = append(got, box+"/"+gone[box].Campaign)
		}
	}
	t.Cleanup(func() { PodGone = old })
	return &got
}

// Two processes index one pool (two Ctls on one directory: a campaign's
// runner and a grid view). Whichever drops a dead worker pod, the pod is
// told once: when the view drops it before the runner looks again, and when
// both found it dead in the same moment.
func TestPruneTellsOnceAcrossControllers(t *testing.T) {
	old := time.Now().Add(-time.Hour)
	for _, tc := range []struct {
		name string
		// each round is who looks, in order; a Ctl prunes as soon as its own
		// count says dead, or after everyone has looked (atOnce)
		rounds [][]string
		atOnce bool
	}{
		{"the view drops it first", [][]string{{"view", "runner"}, {"view", "runner"}}, false},
		{"the runner drops it first", [][]string{{"runner", "view"}, {"runner", "view"}}, false},
		{"both find it dead at once", [][]string{{"view", "runner"}, {"view", "runner"}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			ctls := map[string]*Ctl{}
			for _, who := range []string{"runner", "view"} {
				ctls[who] = &Ctl{B: &fakeBackend{vol: pool.FullVolume}, Cfg: pool.Config{Name: "p"}, Dir: dir}
			}
			reg := Registry{Boxes: map[string]Box{"c-w001": {ID: "sb-1", Slots: 4, Campaign: "c", Created: old}}}
			if err := reg.save(ctls["view"].registryPath()); err != nil {
				t.Fatal(err)
			}
			reported := podsGone(t)
			for _, round := range tc.rounds {
				found := map[string][]string{}
				for _, who := range round {
					c := ctls[who]
					cur, err := c.Registry()
					if err != nil {
						t.Fatal(err)
					}
					found[who] = c.deadWorkers(cur, nil, nil, time.Now())
					if !tc.atOnce && len(found[who]) > 0 {
						c.prune(t.Context(), found[who])
					}
				}
				for _, who := range round {
					if tc.atOnce && len(found[who]) > 0 {
						ctls[who].prune(t.Context(), found[who])
					}
				}
			}
			if !slices.Equal(*reported, []string{"c-w001/c"}) {
				t.Errorf("told %v, want once: [c-w001/c]", *reported)
			}
			if after, err := ctls["runner"].Registry(); err != nil || len(after.Boxes) != 0 {
				t.Errorf("boxes.json %+v, %v: want the dead pod gone", after.Boxes, err)
			}
		})
	}
}

// A box a process started while another dropped a dead one is added to
// boxes.json as it is now: the dropped box does not come back, to be
// dropped and told a second time.
func TestUpdateRegistryKeepsAnotherProcessesChange(t *testing.T) {
	c := testCtl(t)
	other := &Ctl{B: c.B, Cfg: c.Cfg, Dir: c.Dir}
	if err := (Registry{Boxes: map[string]Box{"c-w001": {ID: "sb-1", Slots: 4, Campaign: "c"}}}).save(c.registryPath()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Registry(); err != nil { // c read boxes.json before it started sandboxes
		t.Fatal(err)
	}
	gone, err := other.dropBoxes(t.Context(), []string{"c-w001", "c-w009"})
	if err != nil || len(gone) != 1 || gone["c-w001"].ID != "sb-1" {
		t.Fatalf("dropped %+v, %v: want c-w001 alone", gone, err)
	}
	if err := c.updateRegistry(t.Context(), func(reg Registry) { reg.Boxes["c-w002"] = Box{ID: "sb-2", Slots: 4, Campaign: "c"} }); err != nil {
		t.Fatal(err)
	}
	after, err := c.Registry()
	if err != nil {
		t.Fatal(err)
	}
	if _, back := after.Boxes["c-w001"]; back || after.Boxes["c-w002"].ID != "sb-2" {
		t.Errorf("boxes.json %+v, want c-w002 alone", after.Boxes)
	}
}

// A hub reloaded on this machine within reloadGap is not reloaded again for
// a read (two Ctls stand for two processes); a forced reload, and one after
// the gap, run.
func TestReloadHubGap(t *testing.T) {
	dir := t.TempDir()
	n := 0
	count := func(context.Context) error { n++; return nil }
	a := &Ctl{Dir: dir, hubReload: count}
	b := &Ctl{Dir: dir, hubReload: count}
	steps := []struct {
		name string
		do   func() error
		want int
	}{
		{"first read", func() error { return a.reloadHub(t.Context()) }, 1},
		{"another process right after", func() error { return b.reloadHub(t.Context()) }, 1},
		{"forced", func() error { return b.forceReloadHub(t.Context()) }, 2},
		{"after the gap", func() error {
			past := time.Now().Add(-2 * reloadGap)
			if err := os.Chtimes(a.reloadStamp(), past, past); err != nil {
				return err
			}
			return a.reloadHub(t.Context())
		}, 3},
	}
	for _, s := range steps {
		if err := s.do(); err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		if n != s.want {
			t.Fatalf("%s: %d reloads, want %d", s.name, n, s.want)
		}
	}
}

// `lattice pool down` empties boxes.json whatever is in it: a file that no
// longer parses is replaced, not left to fail every later command.
func TestDownResetsACorruptRegistry(t *testing.T) {
	for _, tc := range []struct{ name, content string }{
		{"boxes", `{"boxes":{"a1":{"id":"sb-1","agents":["a1"]}}}`},
		{"not JSON", `{"boxes": {"a1": {"id": "sb-`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testCtl(t)
			c.listRunning = func(context.Context) (map[string]bool, error) { return nil, nil }
			if err := os.WriteFile(c.registryPath(), []byte(tc.content), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := c.Down(t.Context()); err != nil {
				t.Fatalf("down: %v", err)
			}
			if reg, err := c.Registry(); err != nil || len(reg.Boxes) != 0 {
				t.Errorf("boxes.json after down: %+v, %v; want it empty and readable", reg.Boxes, err)
			}
		})
	}
}
