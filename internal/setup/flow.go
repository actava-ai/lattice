package setup

import (
	"context"
	"slices"
)

// answers are the run's answers; config.toml changes only at the review.
type answers struct {
	agents     []string // the commands ticked; nil: not asked
	profile    string   // [defaults] profile
	perm       string   // permAsk, permEdits or permAuto
	campaigns  string   // later, new, keep or change ("any" for lattice setup accounts)
	provider   string   // pool.ProviderModal, ProviderDaytona or ProviderE2B, for new or change
	plan       string   // E2B: pool.E2BHobby or pool.E2BPro
	providerOK bool     // the provider's credentials and the sandbox binary are there
	limit      int      // Daytona: the organization's sandboxes at once; 0 not read
	pool       string
	max        int
	local      string // auto or off
	added      []string
}

// newPool says a pool is to be written: its provider is ready and a pool
// was asked for.
func (a answers) newPool() bool {
	return a.providerOK && (a.campaigns == "new" || a.campaigns == "change")
}

// questions is the run's screens in order; only,
// when set, keeps those ids, for lattice setup <step>.
func (r *runner) questions(only []string) []question {
	all := []question{
		{id: "checks", section: "Checks", action: true, ask: askChecks},
		{id: "agents", label: "Coding agents", section: "Agents", when: (*runner).asksAgents, ask: askAgents},
		{id: "profile", label: "Default agent", section: "Agents", when: (*runner).asksProfile, ask: askProfile},
		{id: "permissions", label: "Permissions", section: "Permissions", ask: askPermissions},
		{id: "campaigns", label: "Campaigns", section: "Campaigns", when: func(r *runner) bool { return r.full }, ask: askCampaigns},
		{id: "plan", label: "E2B plan", section: "Campaigns", when: (*runner).asksPlan, ask: askE2BPlan},
		{id: "provider", section: "Campaigns", action: true, when: func(r *runner) bool {
			return r.ans.campaigns == "new" || r.ans.campaigns == "change"
		}, ask: askProvider},
		{id: "pool", label: "Pool name", section: "Campaigns", when: func(r *runner) bool {
			return r.ans.newPool() && r.ans.campaigns != "change" // a changed pool keeps its name
		}, ask: askPoolName},
		{id: "max", label: "Sandboxes at once", section: "Campaigns", when: func(r *runner) bool { return r.ans.newPool() }, ask: askPoolMax},
		{id: "local", label: "Units on this machine", section: "Campaigns", when: func(r *runner) bool { return r.ans.newPool() }, ask: askPoolLocal},
		{id: "accounts", section: "Accounts", action: true, when: (*runner).asksAccounts, ask: askAccounts},
	}
	if only == nil {
		return all
	}
	return slices.DeleteFunc(all, func(q question) bool { return !slices.Contains(only, q.id) })
}

// asksAccounts: full setup, and a pool there or on its way; lattice setup
// accounts asks regardless.
func (r *runner) asksAccounts() bool {
	return r.full && (r.ans.campaigns == "any" || r.ans.campaigns == "keep" || r.ans.newPool())
}

// redo asks one answered question again from the review, then any
// question its new answer brings in that was not asked yet.
func (r *runner) redo(ctx context.Context, qs []question, id string) error {
	i := slices.IndexFunc(qs, func(q question) bool { return q.id == id })
	if i < 0 {
		return nil
	}
	r.walled = false
	if err := qs[i].ask(ctx, r, true); err != nil {
		return err
	}
	return r.walk(ctx, qs, i+1, func(q question) bool { return !slices.Contains(r.asked, q.id) })
}
