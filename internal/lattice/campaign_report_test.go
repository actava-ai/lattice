package lattice

import (
	"os"
	"strings"
	"testing"

	"github.com/actava-ai/lattice/internal/mail"
	"github.com/actava-ai/lattice/internal/supervisor"
)

func TestReportCampaignReachesTheAdmiral(t *testing.T) {
	f := squadLattice(t)
	if err := f.ReportCampaign("", "pi-methods", "done", "campaign pi-methods finished: 21/21 units done"); err != nil {
		t.Fatal(err)
	}
	ms := f.Mail().PeekAll(mail.Admiral)
	if len(ms) != 1 || ms[0].From != "campaign-pi-methods" || !strings.HasPrefix(ms[0].Text, "done: campaign pi-methods finished") {
		t.Fatalf("admiral inbox: %+v", ms)
	}
	b, err := os.ReadFile(f.wakePath(mail.Admiral))
	if err != nil || !strings.Contains(string(b), "[lattice] report from campaign-pi-methods: done: ") {
		t.Errorf("wake queue %q, %v: want the report's wake line", b, err)
	}
	if got := CampaignSender(strings.Repeat("x", 40)); len(got) != 32 {
		t.Errorf("sender %q: want cut to 32", got)
	}
}

// A campaign started by an external admiral (the Claude beside lattice grid)
// reports to its mailbox and queues no wake: nothing is typed into it.
func TestReportCampaignReachesItsExternalOwner(t *testing.T) {
	f := squadLattice(t)
	if _, err := supervisor.AddExternal(f.Home, "grid", 5); err != nil {
		t.Fatal(err)
	}
	if err := f.ReportCampaign("grid", "pi", "done", "campaign pi finished"); err != nil {
		t.Fatal(err)
	}
	box := mail.BoxOf("grid")
	if ms := f.Mail().PeekAll(box); len(ms) != 1 || ms[0].From != "campaign-pi" {
		t.Fatalf("grid inbox: %+v", ms)
	}
	if ms := f.Mail().PeekAll(mail.Admiral); len(ms) != 0 {
		t.Errorf("main admiral got %d reports, want none", len(ms))
	}
	if _, err := os.Stat(f.wakePath(box)); err == nil {
		t.Error("a wake was queued for an external admiral")
	}
}
