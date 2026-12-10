package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/pool"
	"github.com/actava-ai/lattice/internal/poolctl"
	"github.com/actava-ai/lattice/internal/prefs"
)

// poolCheck is `lattice pool check <pool> [--import mod ...] [--path p ...]
// [--write dir ...]`:
// one worker sandbox from the pool's image, checked for what a campaign's
// units need, then stopped. Any ✗ exits 1.
func poolCheck(ctx context.Context, c *poolctl.Ctl, args []string) error {
	pf, err := checkArgs(args)
	if err != nil {
		return err
	}
	bin, err := up(ctx, c)
	if err != nil {
		return err
	}
	return checkPool(ctx, c, bin, pf, os.Stdout)
}

// checkArgs reads check's flags; what is wrong with them is a usage error.
func checkArgs(args []string) (pool.Preflight, error) {
	pf, err := poolctl.ParseCheckArgs(args)
	if err != nil {
		return pf, usageWhy(flagWhy(strings.TrimPrefix(err.Error(), "pool check: ")))
	}
	return pf, nil
}

// checkPool runs the checks for pf on c's pool, whose hub is up with the
// lattice binary at bin on the volume, and prints them to w.
func checkPool(ctx context.Context, c *poolctl.Ctl, bin string, pf pool.Preflight, w io.Writer) error {
	writeNotes(w, c)
	fmt.Fprintf(w, "pool %s: checking one worker sandbox (it stops when the checks end)\n", c.Cfg.Name)
	cs, err := c.Check(ctx, bin, pf)
	if err != nil {
		return err
	}
	if !poolctl.WriteChecks(w, cs) {
		return poolctl.ErrCheckFailed
	}
	return nil
}

// runPreflight runs spec's preflight on its pool and prints its checks to
// w. A test replaces it: the real one starts a sandbox on the pool's
// provider.
var runPreflight = func(ctx context.Context, spec campaign.Spec, w io.Writer) error {
	cfg, err := campaignPoolConfig(spec)
	if err != nil {
		return err
	}
	c, err := poolctl.New(ctx, cfg, logx.Home())
	if err != nil {
		return err
	}
	defer c.Close()
	bin, err := up(ctx, c)
	if err != nil {
		return err
	}
	return checkPool(ctx, c, bin, *spec.Preflight, w)
}

// preflight runs a campaign file's preflight on its pool before campaign
// id fans out; a file without one is not checked. A preflight that fails,
// or cannot run, is the campaign not starting, and its owner is told why:
// a campaign started through lattice_pool run is detached, so the refusal
// printed here would reach no one. The reason is kept for whoever asks
// about the id (campaign.Refusal).
func preflight(ctx context.Context, spec campaign.Spec, id, owner string) error {
	campaign.ClearRefusal(logx.Home(), id) // this start decides anew
	if spec.Preflight == nil {
		return nil
	}
	var out strings.Builder
	err := runPreflight(ctx, spec, io.MultiWriter(os.Stdout, &out))
	if err == nil {
		return nil
	}
	if ctx.Err() != nil { // the person who started it stopped it: no one to tell
		return fmt.Errorf("campaign: stopped during its preflight, so no unit started: %w", err)
	}
	why := notStarted(id, out.String(), err)
	if serr := campaign.SetRefusal(logx.Home(), id, why); serr != nil {
		logx.For("campaign").Warn("keep why the campaign did not start", "campaign", id, "err", serr)
	}
	if rerr := fileReport(owner, id, "blocked", why); rerr != nil {
		logx.For("campaign").Warn("report to the campaign's owner", "campaign", id, "state", "blocked", "err", rerr)
	}
	if errors.Is(err, poolctl.ErrCheckFailed) {
		return fmt.Errorf("campaign: its preflight failed, so no unit started: fix what is marked ✗, then run it again: %w", err)
	}
	return fmt.Errorf("campaign: its preflight could not run, so no unit started: %w", err)
}

// notStarted is what the owner of campaign id is told when its preflight
// refused it: the checks that failed, each with its fix (checks is what
// the preflight printed), or why the preflight could not run at all.
func notStarted(id, checks string, cause error) string {
	if !errors.Is(cause, poolctl.ErrCheckFailed) {
		return fmt.Sprintf("campaign %s did not start: its preflight could not run: %v\nNo unit started. Start it again once that is fixed.", id, cause)
	}
	lines := []string{fmt.Sprintf("campaign %s did not start: preflight failed", id)}
	failed := false
	for l := range strings.SplitSeq(checks, "\n") {
		switch {
		case strings.HasPrefix(l, "✗"):
			failed = true
			lines = append(lines, l)
		case failed && strings.HasPrefix(l, "    fix: "):
			lines = append(lines, l)
		default:
			failed = false
		}
	}
	return strings.Join(append(lines, "No unit started. Fix what is marked ✗ in the pool's image or volume, then start the campaign again under the same name."), "\n")
}

// campaignPoolConfig is the pool a campaign runs on, its image as the
// campaign's worker pods get it.
func campaignPoolConfig(spec campaign.Spec) (pool.Config, error) {
	p, err := prefs.Load()
	if err != nil {
		return pool.Config{}, err
	}
	cfg, err := p.Pool(spec.Pool)
	if err != nil {
		return pool.Config{}, err
	}
	if spec.UsesCodex() && !slices.Contains(cfg.Setup, pool.CodexSetup) {
		cfg.Setup = append(slices.Clone(cfg.Setup), pool.CodexSetup) // only campaigns that ask for Codex get it
	}
	return cfg, nil
}
