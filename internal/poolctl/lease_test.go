package poolctl

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// leasingBackend is a backend whose sandboxes end at a lease (E2B's).
type leasingBackend struct {
	*fakeBackend
	extended [][]string
	err      error
}

func (l *leasingBackend) Extend(_ context.Context, ids []string) error {
	l.extended = append(l.extended, slices.Clone(ids))
	return l.err
}

// The leases renewed are the hub's and those of the registry's boxes that
// run; a provider without leases is not asked, and a failure is only
// logged.
func TestExtendLeases(t *testing.T) {
	c, fb := fakeCtl(t, pool.RelayVolume)
	lb := &leasingBackend{fakeBackend: fb}
	c.B, c.hub = lb, "hub-1"
	reg := Registry{Boxes: map[string]Box{
		"w1": {ID: "sb-w1", Created: time.Now()},
		"w2": {ID: "sb-w2", Created: time.Now()},
		"w3": {ID: "sb-w3", Created: time.Now()},
	}}
	running := map[string]bool{"sb-w1": true, "sb-w3": true, "hub-1": true}
	c.extendLeases(t.Context(), reg, running)
	if len(lb.extended) != 1 {
		t.Fatalf("%d Extend calls", len(lb.extended))
	}
	got := lb.extended[0]
	slices.Sort(got)
	if !slices.Equal(got, []string{"hub-1", "sb-w1", "sb-w3"}) {
		t.Errorf("extended %v", got)
	}
	lb.err = errors.New("e2b: 503")
	c.extendLeases(t.Context(), reg, running) // logged, not fatal
	c.B = fb
	c.extendLeases(t.Context(), reg, running) // no leases: nothing to call
	if len(lb.extended) != 2 {
		t.Errorf("%d Extend calls, want 2", len(lb.extended))
	}
}

// Up renews the hub's lease: a pool command holds it from there.
func TestUpExtendsTheHub(t *testing.T) {
	c, fb := fakeCtl(t, pool.RelayVolume)
	lb := &leasingBackend{fakeBackend: fb}
	c.B = lb
	local := t.TempDir() + "/lattice"
	if err := os.WriteFile(local, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Up(t.Context(), local); err != nil {
		t.Fatal(err)
	}
	if len(lb.extended) != 1 || !slices.Equal(lb.extended[0], []string{"hub-1"}) {
		t.Errorf("extended %v", lb.extended)
	}
}

// A read that fails, at the reload or after it, still renews the hub and
// the boxes the last whole index saw running: the runner lives, so its
// sandboxes must not expire under it.
func TestFailedIndexStillExtends(t *testing.T) {
	h := &fakeVolume{running: map[string]bool{"sb-1": true, "sb-hub": true, "sb-other": true}}
	c := h.ctl(t.TempDir())
	lb := &leasingBackend{fakeBackend: &fakeBackend{vol: pool.RelayVolume}}
	c.B = lb
	reg := Registry{Boxes: map[string]Box{"c-w001": {ID: "sb-1", Slots: 2, Campaign: "c", Created: time.Now()}}}
	if err := reg.save(c.registryPath()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Index(t.Context()); err != nil {
		t.Fatal(err)
	}
	failing := errors.New("store: connection reset")
	c.hubReload = func(context.Context) error { return failing }
	for range 2 { // IndexFresh: Index right after another answers from the same view
		if _, err := c.IndexFresh(t.Context()); !errors.Is(err, failing) {
			t.Fatalf("index: %v", err)
		}
	}
	if len(lb.extended) != 3 {
		t.Fatalf("%d Extend calls, want one for each read: %v", len(lb.extended), lb.extended)
	}
	for _, ids := range lb.extended[1:] {
		got := slices.Sorted(slices.Values(ids))
		if !slices.Equal(got, []string{"sb-1", "sb-hub"}) {
			t.Errorf("a failed read extended %v, want the hub and the running box", got)
		}
	}
}

// HasDir asks the hub's shell for the directory, named as $0.
func TestHasDir(t *testing.T) {
	for _, answer := range []string{"yes\n", "no\n"} {
		var argv []string
		c := &Ctl{hub: "sb-hub", hubIn: func(_ context.Context, _ io.Reader, a ...string) ([]byte, error) {
			argv = a
			return []byte(answer), nil
		}}
		has, err := c.HasDir(t.Context(), "/lattice/runs/c1/units")
		if err != nil || has != (answer == "yes\n") || argv[len(argv)-1] != "/lattice/runs/c1/units" {
			t.Errorf("answer %q: HasDir = %v, %v (argv %q)", answer, has, err, argv)
		}
	}
}
