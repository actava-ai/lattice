package poolctl

import (
	"context"
	"encoding/json"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// fakeVolume stands for one pool's hub and Modal's list of its sandboxes, for
// the Ctls of several processes. Pods commit to the volume; the hub reads
// its own view of it, which only a reload brings up to date.
type fakeVolume struct {
	committed, view []pool.Status
	running         map[string]bool
	reloads         int
}

// ctl is a Ctl on the hub with its state in dir, as after Up.
func (h *fakeVolume) ctl(dir string) *Ctl {
	return &Ctl{
		B: &fakeBackend{vol: pool.FullVolume}, Cfg: pool.Config{Name: "p"}, Dir: dir, hub: "sb-hub", hubBin: "/usr/local/bin/lattice-test",
		hubReload: func(context.Context) error {
			h.reloads++
			h.view = slices.Clone(h.committed)
			return nil
		},
		hubIn: func(_ context.Context, _ io.Reader, argv ...string) ([]byte, error) {
			if !slices.Equal(argv[1:], []string{"pod", "index"}) {
				return nil, nil // rm and sync of a dropped pod's files
			}
			return json.Marshal(map[string]any{"agents": h.view})
		},
		listRunning: func(context.Context) (map[string]bool, error) { return h.running, nil },
	}
}

func names(sts []pool.Status) []string {
	out := make([]string, len(sts))
	for i, st := range sts {
		out[i] = st.Name
	}
	return out
}

// Index within reloadGap of another read answers from the same view of the
// volume; IndexFresh reloads first, so it sees what a pod wrote since. The
// second look before a unit counts as never started needs the latter.
func TestIndexFreshSeesWhatIndexCannot(t *testing.T) {
	h := &fakeVolume{running: map[string]bool{"sb-1": true}}
	c := h.ctl(t.TempDir())
	reg := Registry{Boxes: map[string]Box{"c-w001": {ID: "sb-1", Slots: 2, Campaign: "c", Created: time.Now().Add(-time.Hour)}}}
	if err := reg.save(c.registryPath()); err != nil {
		t.Fatal(err)
	}
	read := func(index func(context.Context) ([]pool.Status, error)) []string {
		t.Helper()
		sts, err := index(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return names(sts)
	}
	if got := read(c.Index); len(got) != 0 {
		t.Fatalf("first index %v, want no agent yet", got)
	}
	h.committed = []pool.Status{{Name: "c-u-1", Pool: "p", Sandbox: "c-w001", State: pool.Working}} // its pod writes it a moment later
	for _, step := range []struct {
		name    string
		index   func(context.Context) ([]pool.Status, error)
		want    []string
		reloads int
	}{
		{"index again at once", c.Index, nil, 1},
		{"a fresh index", c.IndexFresh, []string{"c-u-1"}, 2},
		{"index after it", c.Index, []string{"c-u-1"}, 2},
	} {
		if got := read(step.index); !slices.Equal(got, step.want) || h.reloads != step.reloads {
			t.Errorf("%s: agents %v after %d reloads, want %v after %d", step.name, got, h.reloads, step.want, step.reloads)
		}
	}
}

// A campaign's runner and a grid view index one pool (two Ctls on one
// directory). The view looks first each time, so it is the one that drops
// the dead worker pod; the pod is told once all the same.
func TestIndexDropsADeadPodAndTellsOnce(t *testing.T) {
	h := &fakeVolume{running: map[string]bool{"sb-2": true}}
	dir := t.TempDir()
	view, runner := h.ctl(dir), h.ctl(dir)
	old := time.Now().Add(-time.Hour)
	reg := Registry{Boxes: map[string]Box{
		"c-w001": {ID: "sb-1", Slots: 2, Campaign: "c", Created: old}, // its sandbox ended
		"c-w002": {ID: "sb-2", Slots: 2, Campaign: "c", Created: old},
	}}
	if err := reg.save(view.registryPath()); err != nil {
		t.Fatal(err)
	}
	reported := podsGone(t)
	for range 3 {
		for _, c := range []*Ctl{view, runner} {
			if _, err := c.Index(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !slices.Equal(*reported, []string{"c-w001/c"}) {
		t.Errorf("told %v, want once: [c-w001/c]", *reported)
	}
	after, err := runner.Registry()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := after.Boxes["c-w001"]; ok || len(after.Boxes) != 1 {
		t.Errorf("boxes.json %+v, want c-w002 alone", after.Boxes)
	}
	if runner.Live("c-w001") || !runner.Live("c-w002") {
		t.Error("the runner's view of which pods are live is wrong")
	}
}
