package poolctl

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// Two processes (two Ctls on one directory) that both find the reload
// stamp stale do not reload the hub at once: the second waits for the
// first, and is served by its reload.
func TestReloadHubTakesTurnsAcrossControllers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		var (
			inFlight, most, calls atomic.Int32
			release               = make(chan struct{})
		)
		reload := func(context.Context) error {
			calls.Add(1)
			n := inFlight.Add(1)
			defer inFlight.Add(-1)
			for {
				m := most.Load()
				if n <= m || most.CompareAndSwap(m, n) {
					break
				}
			}
			<-release
			return nil
		}
		a := &Ctl{Dir: dir, hubReload: reload}
		b := &Ctl{Dir: dir, hubReload: reload}
		var wg sync.WaitGroup
		wg.Go(func() { _ = a.reloadHub(t.Context()) })
		synctest.Wait() // a's reload is in flight
		wg.Go(func() { _ = b.reloadHub(t.Context()) })
		synctest.Wait() // b found the stamp stale too, and waits its turn
		if n := calls.Load(); n != 1 {
			t.Errorf("%d reloads begun while the first is in flight, want 1", n)
		}
		close(release)
		wg.Wait()
		if most.Load() != 1 {
			t.Errorf("%d reloads of one hub ran at once, want 1", most.Load())
		}
		if calls.Load() != 1 {
			t.Errorf("%d reloads, want 1: the second process is served by the first's", calls.Load())
		}
	})
}

// A wait for the reload's turn ends with its context, and nothing reloads.
func TestReloadHubWaitEndsWithItsContext(t *testing.T) {
	c := &Ctl{Dir: t.TempDir(), hubReload: func(context.Context) error {
		t.Error("reloaded without its turn")
		return nil
	}}
	unlock, err := lockFile(t.Context(), c.reloadStamp()+".lock")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := c.reloadHub(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("err %v, want the context's", err)
	}
}

// A process stuck with the reload lock costs the others one wait, not one
// a read: the first reload waits reloadLockWait and runs anyway; after it,
// for reloadStuckFor, an unforced reload is skipped at once and a forced
// one runs at once, while the lock is still held. Once it is free, reloads
// take their turn again.
func TestReloadHubRemembersAStuckLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := 0
		c := &Ctl{Dir: t.TempDir(), hubReload: func(context.Context) error { n++; return nil }}
		t.Cleanup(func() { reloadStuck.Delete(c.reloadStamp() + ".lock") })
		unlock, err := lockFile(t.Context(), c.reloadStamp()+".lock") // another process, stuck in its reload
		if err != nil {
			t.Fatal(err)
		}
		for _, step := range []struct {
			name    string
			free    bool // the stuck process lets go first
			reload  func(context.Context) error
			took    time.Duration
			reloads int
		}{
			{"the first read waits its turn out", false, c.reloadHub, reloadLockWait, 1},
			{"the next read does not wait again", false, c.reloadHub, 0, 1},
			{"a forced reload does not wait either", false, c.forceReloadHub, 0, 2},
			{"the lock is free again", true, c.reloadHub, 0, 3},
			{"and reloads take their turn as before", false, c.forceReloadHub, 0, 4},
		} {
			if step.free {
				unlock()
			}
			time.Sleep(2 * reloadGap) // the stamp is stale: a read would reload
			t0 := time.Now()
			if err := step.reload(t.Context()); err != nil {
				t.Fatalf("%s: %v", step.name, err)
			}
			if took := time.Since(t0); took < step.took || took > step.took+time.Second || n != step.reloads {
				t.Errorf("%s: took %s with %d reloads so far, want about %s and %d", step.name, took, n, step.took, step.reloads)
			}
		}
	})
}

// A change to boxes.json does not wait for ever for a process that holds
// the file: it fails after registryLockWait, naming the file. Boxes just
// started are recorded even when the command was interrupted while it
// waited, since a sandbox in no boxes.json would bill unseen.
func TestRegistryLockWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &Ctl{B: &fakeBackend{vol: pool.FullVolume}, Cfg: pool.Config{Name: "p"}, Dir: t.TempDir()}
		unlock, err := lockFile(t.Context(), c.registryPath()+".lock") // another process holds boxes.json
		if err != nil {
			t.Fatal(err)
		}
		t0 := time.Now()
		err = c.updateRegistry(t.Context(), func(Registry) {})
		if err == nil || !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), c.registryPath()+" is held by another lattice process") {
			t.Errorf("err %v, want one that names boxes.json as held", err)
		}
		if took := time.Since(t0); took < registryLockWait || took > registryLockWait+time.Second {
			t.Errorf("waited %s, want %s", took, registryLockWait)
		}

		ctx, cancel := context.WithCancel(t.Context())
		cancel() // Ctrl-C after the sandboxes were created
		done := make(chan error, 1)
		go func() { done <- c.recordStarted(ctx, map[string]Box{"c-w001": {ID: "sb-1", Slots: 4, Campaign: "c"}}) }()
		synctest.Wait() // it waits for the file, though its context has ended
		unlock()
		if err := <-done; err != nil {
			t.Fatalf("record the started boxes: %v", err)
		}
		if reg, err := c.Registry(); err != nil || reg.Boxes["c-w001"].ID != "sb-1" {
			t.Errorf("boxes.json %+v, %v: want the started box recorded", reg.Boxes, err)
		}
	})
}
