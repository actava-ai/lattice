package gridview

// r on the accounts page: read the quota of every subscription
// and ChatGPT login again, each with one short call, in the background.
// It is the user's choice, never the page's: a call spends the allowance
// it measures, and a subscription's first call can start a 5-hour window.
// An API key is skipped: a call costs money and reports no quota.

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/actava-ai/lattice/internal/accounts"
)

// QuotaReader is a Source that can read an account's quota again with one
// short call and keep what it said. A read that fails keeps the account's
// old reading and notes the failure; the next snapshot shows either.
type QuotaReader interface {
	ReadQuota(ctx context.Context, account string) error
}

const (
	// quotaReadTimeout cuts one account's call off.
	quotaReadTimeout = 30 * time.Second
	// quotaFresh is how new a reading must be for r to leave it alone.
	quotaFresh = time.Minute
	// quotaReadsAtOnce is how many calls run at a time.
	quotaReadsAtOnce = 4
)

// quotaReadMsg is one account's read come back, to the view that asked.
type quotaReadMsg struct {
	account string
	from    *Model
}

// readable says r reads entry e again: it has an allowance to read, and
// its reading is not under a minute old.
func readable(e accounts.Entry, now time.Time) bool {
	return accounts.Metered(e.Kind) && (!e.Quota.Read() || now.Sub(e.Quota.At) >= quotaFresh)
}

// readQuota starts a read of every readable account, a few at a time;
// nil while a read runs, when the source cannot read or when every
// reading is fresh.
func (m *Model) readQuota() tea.Cmd {
	qr, ok := m.src.(QuotaReader)
	if !ok || len(m.acctReading) > 0 {
		return nil
	}
	now, ctx := m.acctNow(), m.ctx
	sem := make(chan struct{}, quotaReadsAtOnce)
	var cmds []tea.Cmd
	for _, e := range m.snap.Accounts {
		if !readable(e, now) {
			continue
		}
		if m.acctReading == nil {
			m.acctReading = map[string]bool{}
		}
		m.acctReading[e.Name] = true
		cmds = append(cmds, func() tea.Msg {
			sem <- struct{}{}
			defer func() { <-sem }()
			ctx, cancel := context.WithTimeout(ctx, quotaReadTimeout)
			defer cancel()
			// A failure is the source's to keep and the next snapshot's to
			// show, under the account: nothing to say here.
			_ = qr.ReadQuota(ctx, e.Name)
			return quotaReadMsg{account: e.Name, from: m}
		})
	}
	return tea.Batch(cmds...)
}

// quotaRead takes one read's return: the account is no longer being
// read in the view that asked, and this view refreshes to show its new
// reading or its failure.
func (m *Model) quotaRead(msg quotaReadMsg) tea.Cmd {
	if msg.from != nil {
		delete(msg.from.acctReading, msg.account)
	}
	return m.fetch()
}

// The help bar's hint to r, whole and as it shortens on a narrow pane.
const (
	readHint      = "r read quota again (one short call per account)"
	readHintShort = "r read quota again"
)

// readHelp is the help bar's r on the accounts page, while the source can
// read and an account has an allowance to read: whole when room columns
// hold it after the items before it, else short.
func (m *Model) readHelp(room int) []hk {
	if _, ok := m.src.(QuotaReader); !ok {
		return nil
	}
	for _, e := range m.snap.Accounts {
		if !accounts.Metered(e.Kind) {
			continue
		}
		if sepW+lipgloss.Width(readHint) <= room {
			return []hk{{key: "r", text: readHint}}
		}
		return []hk{{key: "r", text: readHintShort}}
	}
	return nil
}
