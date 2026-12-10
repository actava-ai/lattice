package campaign

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/findings"
	"github.com/actava-ai/lattice/internal/pool"
)

// Restore undoes a dismiss of finding ref (a short or a full id) of a
// running campaign: a record of agent lattice, as Dismiss writes.
// Every dismissed repeat of it (same unit, same headline) is restored too.
// The finding has whatever status it would have without the dismiss. The
// reason is optional. A finding that is not dismissed is an error.
func Restore(ctx context.Context, home, id, ref, reason string, feed func(context.Context) ([]pool.Discovery, error), now time.Time) (string, error) {
	if strings.TrimSpace(ref) == "" {
		return "", errors.New("restore: a finding id is required")
	}
	c, err := openChange(ctx, home, id, ref, "restore", feed)
	if err != nil {
		return "", err
	}
	if !dismissed(c) {
		return "", fmt.Errorf("restore: %s is not dismissed", c.short)
	}
	// As dismiss took every open repeat, restore gives back every dismissed one.
	rep := repeats(c.ds, c.st, c.target, c.full, findings.Dismissed)
	for i, tid := range append([]string{c.full}, rep...) {
		if err := c.write("restore", tid, strings.TrimSpace(reason), now.Add(time.Duration(i))); err != nil {
			return "", err
		}
	}
	return c.reply("restored", len(rep), "it is back on the board within a minute"), nil
}

// dismissed says the fold holds c's finding as dismissed.
func dismissed(c change) bool {
	for _, f := range findings.Fold(c.ds, FoldUnits(c.st)) {
		if f.ID == c.full {
			return f.Status == findings.Dismissed
		}
	}
	return false
}
