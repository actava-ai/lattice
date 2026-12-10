package main

// A campaign's results: when it ends, its units' files come
// home and the admiral gets a report, as a local agent's lattice_report does.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/poolctl"
)

// reportBody is how much of REPORT.md the admiral's report quotes; the
// rest is a lattice_pool results call away.
const reportBody = 5000

// fetchResults brings campaign id's unit files home and writes its
// REPORT.md; it returns how many files came.
func fetchResults(ctx context.Context, c *poolctl.Ctl, spec campaign.Spec, id string) (int, error) {
	tgz, err := c.Collect(ctx, id)
	if err != nil || tgz == nil {
		return 0, err
	}
	dir := campaign.ResultsDir(logx.Home(), id)
	n, err := campaign.Unpack(tgz, dir)
	if err != nil {
		return n, err
	}
	if err := campaign.WriteReport(spec, dir); err != nil {
		return n, err
	}
	return n, withdrawnIntoReport(id)
}

// withdrawnIntoReport adds to REPORT.md what the kept feed (saved first)
// shows no longer stands, so the report and the summary agree.
func withdrawnIntoReport(id string) error {
	_, st, err := campaign.Current(logx.Home(), id)
	if err != nil {
		return fmt.Errorf("findings withdrawn: %w", err)
	}
	return campaign.AppendWithdrawn(campaign.ResultsDir(logx.Home(), id), campaign.FoldFeed(st, loadFeed(id)))
}

// endCampaign is what follows a campaign's end: its results and
// discoveries come home and the admiral that started it hears how it
// ended. None of it failing changes how the campaign ended, so it only logs.
func endCampaign(ctx context.Context, c *poolctl.Ctl, r *campaign.Runner) {
	log := logx.For("campaign")
	if err := saveFeed(ctx, c, r.ID); err != nil { // first: the report lists what the feed withdrew
		log.Warn("keep the discoveries", "campaign", r.ID, "err", err)
	}
	n, err := fetchResults(ctx, c, r.Spec, r.ID)
	if err != nil {
		log.Warn("bring results home", "campaign", r.ID, "err", err)
	}
	fmt.Printf("campaign %s: %d result files in %s\n", r.ID, n, campaign.ResultsDir(logx.Home(), r.ID))
	stopHub(ctx, c, r)
	f, err := lattice.Open()
	if err != nil {
		log.Warn("report to the admiral", "campaign", r.ID, "err", err)
		return
	}
	sum := campaign.Summarize(r.Spec, r.State())
	if err := f.ReportCampaign(campaign.Owner(logx.Home(), r.ID), r.ID, reportState(sum), campaignReport(r.ID, sum, n)); err != nil {
		log.Warn("report to the admiral", "campaign", r.ID, "err", err)
	}
}

// reportStall tells the admiral that started campaign id that one of its
// units stalled between turns, as its end is reported: the
// campaign's cells run unwatched, so the cell alone would go unseen.
func reportStall(id, _, text string) { reportToOwner(id, "blocked", text) }

// stopHub stops the pool's hub once a campaign has ended and nothing else
// needs it: no other campaign on this machine runs on the pool, and no
// sandbox of the pool runs. An ended campaign is read from disk, so its
// grid needs no hub; otherwise the hub idles until Modal's 24 h limit.
func stopHub(ctx context.Context, c *poolctl.Ctl, r *campaign.Runner) {
	log := logx.For("campaign")
	if poolInUse(logx.Home(), r.Spec.Pool, r.ID) {
		log.Info("hub kept: another campaign runs on the pool", "campaign", r.ID, "pool", r.Spec.Pool)
		return
	}
	stopped, err := c.StopIdleHub(ctx, time.Minute)
	if err != nil {
		log.Warn("stop the idle hub", "campaign", r.ID, "pool", r.Spec.Pool, "err", err)
	}
	log.Info("idle hub", "campaign", r.ID, "pool", r.Spec.Pool, "stopped", stopped)
	if stopped {
		fmt.Printf("campaign %s: pool %s idle, its hub stopped\n", r.ID, r.Spec.Pool)
	}
}

// poolInUse reports whether a campaign other than self is running on pool.
func poolInUse(home, pool, self string) bool {
	ids, _ := campaign.List(home) // unreadable: nothing else known to run
	for _, id := range ids {
		if id == self {
			continue
		}
		spec, st, err := campaign.Current(home, id)
		if err == nil && spec.Pool == pool && campaign.Summarize(spec, st).State == "running" {
			return true
		}
	}
	return false
}

// reportState is the report state of a campaign that ended: done when
// every unit finished, blocked when something needs the user.
func reportState(sum campaign.Summary) string {
	if sum.State == "finished" && sum.Failed == 0 && sum.Skipped == 0 {
		return "done"
	}
	return "blocked"
}

// campaignReport is the admiral's report of a campaign that ended: how it
// went, the start of REPORT.md, and where the rest is.
func campaignReport(id string, sum campaign.Summary, files int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "campaign %s %s: %d/%d units done, %d failed, %d skipped, $%.2f", id, sum.State, sum.Done, sum.Planned, sum.Failed, sum.Skipped, sum.SpentUSD)
	if sum.BudgetUSD > 0 {
		fmt.Fprintf(&b, " of $%.2f", sum.BudgetUSD)
	}
	dir := campaign.ResultsDir(logx.Home(), id)
	fmt.Fprintf(&b, ". %d result files in %s. Tell the user what it found; lattice_pool results name=%s reads the report and every unit's answer.", files, dir, id)
	if rep, err := os.ReadFile(filepath.Join(dir, campaign.ReportFile)); err == nil {
		text := strings.TrimSpace(string(rep))
		if r := []rune(text); len(r) > reportBody {
			text = string(r[:reportBody]) + "\n… (the rest: lattice_pool results name=" + id + ")"
		}
		b.WriteString("\n\nREPORT.md:\n" + text)
	}
	return b.String()
}

// campaignResults is `lattice campaign results <id> [unit] [--fetch]`: the
// report and each unit's headline, or one unit's answer in full. --fetch
// (or results not yet home) reads them off the volume first.
func campaignResults(ctx context.Context, args []string) error {
	args, fetch := cutFlag(args, "--fetch")
	switch {
	case len(args) < 1:
		return oneID(args)
	case len(args) > 2:
		return extraArg(args[2])
	}
	id := args[0]
	dir := campaign.ResultsDir(logx.Home(), id)
	if _, err := os.Stat(dir); err != nil {
		fetch = true
	}
	if fetch {
		spec, _, c, err := openCampaign(ctx, id)
		if err != nil {
			return err
		}
		defer c.Close()
		if _, err := up(ctx, c); err != nil {
			return err
		}
		if err := saveFeed(ctx, c, id); err != nil { // the report only misses its withdrawn list
			logx.For("campaign").Warn("keep the discoveries", "campaign", id, "err", err)
		}
		if _, err := fetchResults(ctx, c, spec, id); err != nil {
			return err
		}
	}
	text, err := campaign.ResultsText(logx.Home(), id, args[1:]...)
	if err != nil {
		return err
	}
	fmt.Print(text)
	return nil
}
