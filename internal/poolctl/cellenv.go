package poolctl

// Account secrets in worker pods. A pod gets the cell variables
// as they were when it started, and keeps them: a pod a resumed campaign
// still runs may lack an account signed in since, or hold its old token.
// Each pod's box records a fingerprint of every variable it got, so the
// runner can tell such a pod and stop giving it cells.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"maps"
)

// SetCellEnv gives every worker pod started from now on env (as
// pool.Backend.SetCellEnv), and records its fingerprints for their boxes.
func (c *Ctl) SetCellEnv(ctx context.Context, env map[string]string) error {
	if err := c.B.SetCellEnv(ctx, env); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cellEnv = Fingerprints(env)
	return nil
}

// cellStamp is the fingerprints the pods started now get.
func (c *Ctl) cellStamp() map[string]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return maps.Clone(c.cellEnv)
}

// Fingerprints is each variable's fingerprint: enough to tell two values
// apart, never the value.
func Fingerprints(env map[string]string) map[string]string {
	if len(env) == 0 {
		return nil
	}
	out := make(map[string]string, len(env))
	for k, v := range env {
		sum := sha256.Sum256([]byte(v))
		out[k] = hex.EncodeToString(sum[:8])
	}
	return out
}

// Stale says whether worker box was started without some of the cell
// variables pods get now, or with an older value of one. A box that is
// not in boxes.json is not stale: it is not a pod this pool started.
func (c *Ctl) Stale(box string) bool {
	reg, err := c.Registry()
	if err != nil {
		return false // unknown: the cell's own guard (accounts.Shell) still catches a missing secret
	}
	b, ok := reg.Boxes[box]
	if !ok {
		return false
	}
	return StaleEnv(b.CellEnv, c.cellStamp())
}

// StaleEnv says whether a pod that got have lacks one of want or holds an
// older value of it. Variables it holds beyond want (an account since
// removed) do no harm.
func StaleEnv(have, want map[string]string) bool {
	for k, v := range want {
		if have[k] != v {
			return true
		}
	}
	return false
}
