package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/actava-ai/lattice/internal/campaign"
)

func TestCampaignReportForTheAdmiral(t *testing.T) {
	home := t.TempDir()
	t.Setenv("LATTICE_HOME", home)
	for _, tc := range []struct {
		sum   campaign.Summary
		state string
	}{
		{campaign.Summary{State: "finished", Planned: 21, Done: 21, SpentUSD: 1.21, BudgetUSD: 3}, "done"},
		{campaign.Summary{State: "finished", Planned: 21, Done: 20, Failed: 1}, "blocked"},
		{campaign.Summary{State: "budget", Planned: 21, Done: 5}, "blocked"},
	} {
		if got := reportState(tc.sum); got != tc.state {
			t.Errorf("%+v: state %q, want %q", tc.sum, got, tc.state)
		}
	}
	dir := campaign.ResultsDir(home, "c1")
	_ = os.MkdirAll(dir, 0o700)
	_ = os.WriteFile(filepath.Join(dir, campaign.ReportFile), []byte(strings.Repeat("r", reportBody+50)), 0o600)
	text := campaignReport("c1", campaign.Summary{State: "finished", Planned: 21, Done: 21, SpentUSD: 1.21, BudgetUSD: 3}, 42)
	for _, want := range []string{"campaign c1 finished: 21/21 units done", "$1.21 of $3.00", "42 result files", "lattice_pool results name=c1", "REPORT.md:", "… (the rest"} {
		if !strings.Contains(text, want) {
			t.Errorf("report lacks %q:\n%.300s", want, text)
		}
	}
}
