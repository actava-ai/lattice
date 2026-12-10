package mcp

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/poolctl"
)

// checkTimeout bounds a pool check: a sandbox's first start builds the
// pool's image, and a GPU one waits for a GPU.
const checkTimeout = 15 * time.Minute

// poolCheck is lattice_pool check: `lattice pool check` for an admiral, its
// ✓ and ✗ lines as the reply.
func poolCheck(s *Server, a args) (string, error) {
	if a.Name == "" {
		return "", errors.New("name: the pool")
	}
	pf, err := poolctl.ParseCheckArgs(strings.Fields(a.Text))
	if err != nil {
		return "", err
	}
	return withPoolFor(s.F.Home, a.Name, checkTimeout, func(ctx context.Context, c *poolctl.Ctl) (string, error) {
		bin, err := c.Up(ctx, "") // already up (withPoolFor): the binary's path on the volume
		if err != nil {
			return "", err
		}
		cs, err := c.Check(ctx, bin, pf)
		if err != nil {
			return "", err
		}
		var b strings.Builder
		if !poolctl.WriteChecks(&b, cs) {
			b.WriteString("a check failed: fix the image (the pool's setup in config.toml) or the volume, then check again before starting the campaign")
		}
		return strings.TrimRight(b.String(), "\n"), nil
	})
}
