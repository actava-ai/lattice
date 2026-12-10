package lattice

import (
	"fmt"
	"strings"

	"github.com/actava-ai/lattice/internal/mail"
)

// campaignPrefix starts the sender name of every campaign's reports.
const campaignPrefix = "campaign-"

// FromCampaign reports whether from is a campaign's report sender.
func FromCampaign(from string) bool { return strings.HasPrefix(from, campaignPrefix) }

// CampaignSender is who a campaign's report comes from in the admiral's
// inbox: "campaign-<id>", cut to a mail name.
func CampaignSender(id string) string {
	from := campaignPrefix + id
	if len(from) > 32 {
		from = from[:32]
	}
	return from
}

// ReportCampaign posts a remote campaign's end to the inbox of the admiral
// that started it ("" or main: the main admiral) and queues the wake line,
// as a local agent's lattice_report does: a tmux admiral
// reads it and tells the user unasked, and so does the Claude beside lattice
// grid, woken in its pane (gridwake.go); an external admiral with no pane,
// such as Claude Desktop, finds it with lattice_reports.
func (f *Lattice) ReportCampaign(owner, id, state, text string) error {
	from := CampaignSender(id)
	box := mail.BoxOf(owner)
	m, err := f.Mail().ReportTo(from, box, state, text)
	if err != nil {
		return fmt.Errorf("report campaign %s: %w", id, err)
	}
	f.wakeBox(box, m.ID, from, state, ReportLineTo(box, from, state, mail.FoldSummary(text)))
	return nil
}
