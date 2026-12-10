package modalx

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
)

// Reloads of one hub take turns, and callers that waited through another's
// reload are served by one reload begun after they asked.
func TestGatedReloadTakesTurns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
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
		var wg sync.WaitGroup
		wg.Go(func() { _ = gatedReload(t.Context(), "hub-turns", reload) })
		synctest.Wait() // the first reload is in flight
		for range 3 {
			wg.Go(func() { _ = gatedReload(t.Context(), "hub-turns", reload) })
		}
		synctest.Wait() // three wait their turn
		close(release)
		wg.Wait()
		if most.Load() != 1 {
			t.Errorf("%d reloads of one hub ran at once, want 1", most.Load())
		}
		if calls.Load() != 2 {
			t.Errorf("%d reloads, want 2: the first, then one for the three that waited", calls.Load())
		}
	})
}

// A reload refused over open files is tried again, three times in all; any
// other error returns at once.
func TestGatedReloadRetriesOpenFiles(t *testing.T) {
	openFiles := errors.New("rpc error: open files preventing the operation")
	for _, tc := range []struct {
		name      string
		fails     int
		err       error
		wantTries int
		wantErr   bool
	}{
		{"succeeds on the third try", 2, openFiles, 3, false},
		{"refused every time", 5, openFiles, 3, true},
		{"another error", 5, errors.New("sandbox gone"), 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tries := 0
				err := gatedReload(t.Context(), "hub-"+tc.name, func(context.Context) error {
					tries++
					if tries <= tc.fails {
						return tc.err
					}
					return nil
				})
				if tries != tc.wantTries || (err != nil) != tc.wantErr {
					t.Errorf("%d tries, err %v; want %d tries, error %v", tries, err, tc.wantTries, tc.wantErr)
				}
			})
		})
	}
}
