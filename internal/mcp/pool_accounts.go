package mcp

import (
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/campaign"
)

// poolAccounts is the lines `lattice accounts ls` prints: each
// account's state and how much of its quota is used, from what was last
// read. It reads files only: it makes no call under an account and signs
// nothing in, and what a tool said has been through accounts.Said, so no
// secret is in the reply.
func poolAccounts(s *Server, _ args) (string, error) {
	now := time.Now()
	es, err := campaign.Accounts(s.F.Home, campaign.AccountUsage(s.F.Home), now)
	if err != nil {
		return "", err
	}
	return strings.Join(accounts.ListLines(es, now), "\n"), nil
}
