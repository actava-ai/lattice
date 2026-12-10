package main

// What the runner's watch needs from this process: its reports
// go to the campaign's owner through the campaign report mail, and a
// wave's digest reads the findings through the hub.

import (
	"context"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/pool"
	"github.com/actava-ai/lattice/internal/poolctl"
)

// fileReport files a campaign's report in its owner's mailbox and wakes
// the owner. A test replaces it: the real one may type into a live
// admiral's pane.
var fileReport = func(owner, id, state, text string) error {
	f, err := lattice.Open()
	if err != nil {
		return err
	}
	return f.ReportCampaign(owner, id, state, text)
}

// reportToOwner files text as campaign id's report to the admiral that
// started it; a failure is logged, as the campaign goes on either way.
func reportToOwner(id, state, text string) {
	if err := fileReport(campaign.Owner(logx.Home(), id), id, state, text); err != nil {
		logx.For("campaign").Warn("report to the campaign's owner", "campaign", id, "state", state, "err", err)
	}
}

// watchRunner gives campaign id's runner its report path and findings.
func watchRunner(r *campaign.Runner, c *poolctl.Ctl) {
	r.Report = func(state, text string) { reportToOwner(r.ID, state, text) }
	r.Findings = func(ctx context.Context) ([]pool.Discovery, error) { return c.Feed(ctx, r.ID, 0) }
}
