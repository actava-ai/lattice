package e2bx

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/actava-ai/lattice/internal/logx"
)

// renewBelow is how little of a lease may be left before Extend renews
// it: a box whose lease ends later is skipped, so a caller may call it
// every round, from any number of processes.
const renewBelow = 20 * time.Minute

// Extend renews the lease of each sandbox in ids the laptop still uses
// (POST /sandboxes/{id}/timeout): to Lease from now, within the sandbox's
// life counted from its start (the plan's longest for the hub, the pool's
// timeout for others). What it knows of a box (its start, role and lease
// end) comes from the creates and lists this process made, and from one
// list of the pool when a box is unknown, never a read of each; a box
// whose lease has more than renewBelow left is skipped, and one not
// running is left alone. The first failure is returned once every box was
// tried.
func (p *Pool) Extend(ctx context.Context, ids []string) error {
	if p.unknown(ids) {
		all, err := p.c.listSandboxes(ctx, map[string]string{MetaPool: p.Cfg.Name})
		if err != nil {
			return fmt.Errorf("pool %s: %w", p.Cfg.Name, err)
		}
		p.note(all)
	}
	var errs []error
	for _, id := range ids {
		if err := p.extend(ctx, id, time.Now()); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// unknown says whether any of ids is a box this process knows nothing of.
func (p *Pool) unknown(ids []string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, id := range ids {
		if b, ok := p.boxes[id]; !ok || b.started.IsZero() {
			return true
		}
	}
	return false
}

func (p *Pool) extend(ctx context.Context, id string, now time.Time) error {
	p.mu.Lock()
	b, ok := p.boxes[id]
	var started, ends time.Time
	var role string
	if ok {
		started, ends, role = b.started, b.ends, b.role
	}
	p.mu.Unlock()
	if !ok || started.IsZero() {
		return nil // not running: nothing to keep alive
	}
	if ends.Sub(now) > renewBelow {
		return nil
	}
	d, ok := leaseFor(now, started, p.life(role))
	if !ok || !now.Add(d).After(ends) {
		return nil // at its life's end: E2B ends it, as it would anyway
	}
	err := p.c.setTimeout(ctx, id, d)
	if statusOf(err) == http.StatusNotFound {
		p.forget(id)
		return nil
	}
	if err != nil {
		logx.For("e2b").Warn("extend a sandbox's lease", "pool", p.Cfg.Name, "id", id, "err", err)
		return err
	}
	p.mu.Lock()
	if b, ok := p.boxes[id]; ok {
		b.ends = now.Add(d)
	}
	p.mu.Unlock()
	return nil
}

// leaseFor is the lease a sandbox started at started, living at most life,
// gets at now: Lease, or what is left of its life when that is less;
// false when nothing is.
func leaseFor(now, started time.Time, life time.Duration) (time.Duration, bool) {
	left := life - now.Sub(started)
	if left < time.Second {
		return 0, false
	}
	return min(Lease, left), true
}

// Started is when sandbox id began, as a create or a list of this
// process said (pool.Aged).
func (p *Pool) Started(id string) (time.Time, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if b, ok := p.boxes[id]; ok && !b.started.IsZero() {
		return b.started, true
	}
	return time.Time{}, false
}
