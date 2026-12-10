package poolctl

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/actava-ai/lattice/internal/logx"
)

// reloadGap is how long a hub reload serves a read, from this process or
// another on this machine: the runner, a view and a results
// loop each reload before they read, and back-to-back reloads of one hub
// are what Modal refuses.
const reloadGap = 3 * time.Second

// reloadLockWait is how long a reload waits for its turn among this
// machine's processes. Past it the reload runs anyway: a process stuck in
// its own reload must not stop every other read of the pool.
const reloadLockWait = time.Minute

// reloadStuckFor is how long this process remembers that a reload's turn
// did not come: until then it does not wait for the lock again, so one
// stuck process costs the others one wait, not one a read.
const reloadStuckFor = 2 * time.Minute

// reloadStuck is, by lock path, until when the lock counts as stuck here.
var reloadStuck sync.Map

// reloadStamp is the file whose time is the pool's last hub reload here.
func (c *Ctl) reloadStamp() string { return filepath.Join(c.Dir, "hub-reloaded") }

// reloaded says whether a reload on this machine finished within reloadGap.
func (c *Ctl) reloaded() bool {
	fi, err := os.Stat(c.reloadStamp())
	return err == nil && time.Since(fi.ModTime()) < reloadGap
}

// reloadHub refreshes the hub's view of the volume before a read, unless a
// reload on this machine did within reloadGap.
func (c *Ctl) reloadHub(ctx context.Context) error {
	if c.reloaded() {
		return nil
	}
	return c.reloadInTurn(ctx, false)
}

// forceReloadHub reloads the hub's volume now, however recent the last
// reload, and stamps when: for a read that must see what was written since
// (a retry after a miss, the second look before a unit counts as lost).
func (c *Ctl) forceReloadHub(ctx context.Context) error { return c.reloadInTurn(ctx, true) }

// reloadInTurn reloads the hub under the pool's reload lock, so reloads by
// several processes on this machine never overlap: the stamp alone did not
// stop two that both found it stale. Unless forced, a reload another
// process finished while this one waited for the lock serves this one too.
// A volume that needs no refresh has nothing to reload, and takes no turn.
func (c *Ctl) reloadInTurn(ctx context.Context, force bool) error {
	reload := c.hubReload
	if reload == nil {
		if !c.B.Volume().NeedsRefresh {
			return nil
		}
		reload = func(ctx context.Context) error { return c.B.RefreshHub(ctx, c.hub) }
	}
	unlock, skip, err := c.reloadTurn(ctx, force)
	if err != nil || skip {
		return err
	}
	defer unlock()
	if !force && c.reloaded() {
		return nil
	}
	if err := reload(ctx); err != nil {
		return err
	}
	stamp, now := c.reloadStamp(), time.Now()
	if err := os.Chtimes(stamp, now, now); err != nil {
		_ = os.MkdirAll(c.Dir, 0o755)       // best effort: a missing stamp only means the next read reloads
		_ = os.WriteFile(stamp, nil, 0o644) // as above
	}
	return nil
}

// reloadTurn waits for this call's turn to reload the hub and returns its
// release, or skip when the call should not reload at all.
//
// A turn that does not come within reloadLockWait is taken anyway. For
// reloadStuckFor after that the lock is tried, not waited for: while it is
// still held, an unforced reload is skipped (the read answers from the
// hub's view as it is) and a forced one runs without the lock.
func (c *Ctl) reloadTurn(ctx context.Context, force bool) (unlock func(), skip bool, err error) {
	lock := c.reloadStamp() + ".lock"
	until, stuck := reloadStuck.Load(lock)
	stuck = stuck && time.Now().Before(until.(time.Time))
	wait := reloadLockWait
	if stuck {
		wait = 0 // one try
	}
	waitCtx, cancel := context.WithTimeout(ctx, wait)
	unlock, err = lockFile(waitCtx, lock)
	cancel()
	switch {
	case err == nil:
		reloadStuck.Delete(lock)
		return unlock, false, nil
	case ctx.Err() != nil:
		return nil, false, fmt.Errorf("hub reload: wait for its turn: %w", ctx.Err())
	case !errors.Is(err, context.DeadlineExceeded):
		// The lock cannot be taken at all (a file system without locks):
		// reads go on as they did before there was one.
		logx.For("pool").Warn("hub reload: no lock; reloading without one", "dir", c.Dir, "err", err)
	case stuck && !force:
		return nil, true, nil
	case !stuck:
		reloadStuck.Store(lock, time.Now().Add(reloadStuckFor))
		logx.For("pool").Warn("hub reload: no turn within the wait; reloading anyway, and not waiting for one again for a while",
			"dir", c.Dir, "waited", reloadLockWait, "for", reloadStuckFor)
	}
	return func() {}, false, nil
}
