package poolctl

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/actava-ai/lattice/internal/sysx"
)

// Several lattice processes drive one pool on a machine: a campaign's
// runner, the grid's views, `lattice pool` commands and the MCP server.
// What only one of them may do at a time (reload the hub, rewrite
// boxes.json) is done under a file lock in the pool's directory.

// lockPoll is how often a wait for a lock looks again.
const lockPoll = 50 * time.Millisecond

// lockFile takes the lock at path and returns its release. It polls rather
// than blocks in flock, so a wait ends with ctx.
func lockFile(ctx context.Context, path string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	for {
		err := sysx.Flock(f, sysx.LockEx|sysx.LockNB)
		if err == nil {
			return func() {
				sysx.Unlock(f)
				f.Close()
			}, nil
		}
		if !sysx.LockBusy(err) {
			f.Close()
			return nil, fmt.Errorf("lock %s: %w", path, err)
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, fmt.Errorf("lock %s: %w", path, ctx.Err())
		case <-time.After(lockPoll):
		}
	}
}

// registryLockWait is how long a change to boxes.json waits for the file.
// Whoever holds it reads and writes one small file, so a longer wait means
// that process is stuck, and the change fails saying so.
const registryLockWait = 30 * time.Second

// lockRegistry takes boxes.json's lock, waiting registryLockWait at most.
func (c *Ctl) lockRegistry(ctx context.Context) (func(), error) {
	lock := c.registryPath() + ".lock"
	wait, cancel := context.WithTimeout(ctx, registryLockWait)
	defer cancel()
	unlock, err := lockFile(wait, lock)
	if err != nil && ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
		return nil, fmt.Errorf("%s is held by another lattice process for over %s (its lock is %s): %w", c.registryPath(), registryLockWait, lock, err)
	}
	return unlock, err
}

// updateRegistry changes boxes.json under its lock: it is read again there,
// so a change another process made since this one last read it is kept.
func (c *Ctl) updateRegistry(ctx context.Context, change func(reg Registry)) error {
	unlock, err := c.lockRegistry(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	reg, err := c.Registry()
	if err != nil {
		return err
	}
	change(reg)
	return reg.save(c.registryPath())
}

// resetRegistry empties boxes.json under its lock without reading it: a
// file that no longer parses is replaced too (`lattice pool down`).
func (c *Ctl) resetRegistry(ctx context.Context) error {
	unlock, err := c.lockRegistry(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	return Registry{Boxes: map[string]Box{}}.save(c.registryPath())
}
