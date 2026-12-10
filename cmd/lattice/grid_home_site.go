package main

import (
	"fmt"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/gridview"
)

// homeSite is campaign c as the home's tile and record show it.
func homeSite(c homeCampaign) *gridview.Site {
	sum := c.sum
	site := &gridview.Site{Name: c.fold.spec.Name, Pool: c.fold.spec.Pool, Units: sum.Planned, Done: sum.Done, Working: sum.Running,
		Queued: sum.Pending, Failed: sum.Failed, Findings: c.fold.findings, Spent: sum.SpentUSD, Budget: sum.BudgetUSD,
		Started: c.fold.started, Running: live(sum), Finding: c.fold.finding, Headline: c.fold.headline, Earlier: c.earlier}
	if c.fold.st == nil { // a campaign built by hand, in a test: nothing is known of its findings
		site.Findings = -1
	}
	if !site.Running {
		site.Ended = c.at
	}
	return site
}

// live says a campaign has not ended: it runs, or its runner stopped with
// units left, which a resume picks up.
func live(sum campaign.Summary) bool {
	return sum.State == "running" || sum.State == campaign.RunnerStopped
}

// splitEarlier parts cs, in order, into this session's campaigns and the
// earlier ones.
func splitEarlier(cs []homeCampaign) (session, earlier []homeCampaign) {
	for _, c := range cs {
		if c.earlier {
			earlier = append(earlier, c)
		} else {
			session = append(session, c)
		}
	}
	return session, earlier
}

// ShowEarlier is e on the home: the cells hold the earlier campaigns too.
func (s *homeSource) ShowEarlier(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.earlier = on
}

// homeOf is what the home says beside its cells: since when, its facts,
// and the campaigns from before this session.
func (s *homeSource) homeOf(cs, earlier []homeCampaign, now time.Time) *gridview.Home {
	s.mu.Lock()
	shown := s.earlier && len(earlier) > 0
	s.mu.Unlock()
	h := &gridview.Home{Facts: homeTitleFacts(cs), Earlier: len(earlier), EarlierShown: shown}
	if !s.since.IsZero() {
		h.Since = "since " + s.since.Format("15:04")
	}
	if len(earlier) > 0 { // campaigns sorts the newest first
		last := earlier[0]
		name := last.fold.spec.Name
		if name == "" {
			name = last.id
		}
		h.Last = name + " " + last.sum.State + " " + whenWords(last.at, now)
	}
	return h
}

// homeTitleFacts are the header's facts after the title, each left out
// when it would be zero: how many campaigns, n units in all, their
// findings (only when every campaign's are known: a running one keeps
// them on its hub) and the spend.
func homeTitleFacts(cs []homeCampaign) []string {
	if len(cs) == 0 {
		return nil
	}
	units, found, known, spent := 0, 0, true, 0.0
	for _, c := range cs {
		units += c.sum.Planned
		spent += c.sum.SpentUSD
		known = known && c.fold.st != nil && c.fold.findings >= 0
		found += max(c.fold.findings, 0)
	}
	facts := []string{counted(len(cs), "campaign")}
	if units > 0 {
		facts = append(facts, "n = "+counted(units, "unit"))
	}
	if known && found > 0 {
		facts = append(facts, "★ "+gridview.Count(found))
	}
	if spent > 0 {
		facts = append(facts, homeSpend(campaign.Summary{SpentUSD: spent}, false))
	}
	return facts
}

// whenWords is when t was, from now: "today 17:40", "yesterday 17:40",
// "Dec 3 17:40", or "2025-12-03" in another year.
func whenWords(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	day := func(x time.Time) time.Time { return time.Date(x.Year(), x.Month(), x.Day(), 0, 0, 0, 0, x.Location()) }
	switch days := int(day(now).Sub(day(t)).Hours() / 24); {
	case days == 0:
		return "today " + t.Format("15:04")
	case days == 1:
		return "yesterday " + t.Format("15:04")
	case t.Year() == now.Year():
		return t.Format("Jan 2 15:04")
	}
	return fmt.Sprint(t.Format("2006-01-02"))
}
