package gridview

import (
	"context"
	"fmt"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
)

// The campaign mockups as snapshots: (A) 9 research units feed
// a synthesis, finished; (B) a 500-unit assay screen after a prep unit,
// running; (C) 40 repos migrated, then a verify that did not run; (D) a
// 3-stage pipeline, running. Every number on screen comes from the cells,
// as the real source derives it, so no number contradicts another: the
// bands' counts, findings, spend and time, the findings list (a unit's
// ★N findings, its line its first), the progress or the outcome, and the
// Failed list.

// bandsAt is the time the fixtures were taken.
var bandsAt = time.Date(2026, 12, 9, 9, 58, 0, 0, time.Local)

// bandSrc is a campaign source with a report to read.
type bandSrc struct{ fakeSource }

func (b *bandSrc) Report(context.Context) (string, error) { return "# the report", nil }

// bandOf appends units to s as one band named name, one depth below the
// last, each unit made by mk. A flagged unit has a finding at least. The
// band's time runs from its first start to its last end, or now while a
// unit runs.
func bandOf(s *Snapshot, name string, n int, bond string, mk func(i int, c *Cell)) {
	b := Band{Name: name, From: len(s.Cells), N: n, Depth: len(s.Bands), Bond: bond}
	var first, last time.Time
	for i := range n {
		id := name
		if n > 1 {
			id = fmt.Sprintf("%s-%03d", name, i+1)
		}
		c := Cell{ID: id, State: Done, Unit: &UnitInfo{Group: name, Attempt: 1, Attempts: 3}}
		mk(i, &c)
		if c.State == Found {
			c.Unit.Findings = max(c.Unit.Findings, 1)
		}
		switch c.State {
		case Done, Found, Recovered, Hollow:
			b.Done++
		case Failed:
			b.Failed++
		}
		b.Findings += c.Unit.Findings
		b.Spent += c.Unit.Spent
		if u := c.Unit; u.Ran > 0 {
			end := u.Ended
			if end.IsZero() {
				end = bandsAt
			}
			if start := end.Add(-u.Ran); first.IsZero() || start.Before(first) {
				first = start
			}
			if end.After(last) {
				last = end
			}
		}
		s.Cells = append(s.Cells, c)
	}
	if !first.IsZero() {
		b.Ran = last.Sub(first)
	}
	s.Bands = append(s.Bands, b)
}

// needAll is every unit of band from: what a unit that needs it needs.
func needAll(s *Snapshot, from int) []string {
	b := s.Bands[from]
	ids := make([]string, 0, b.N)
	for _, c := range s.Cells[b.From : b.From+b.N] {
		ids = append(ids, c.ID)
	}
	return ids
}

// findingsOf fills the findings from the cells: a unit's ★N findings, the
// first its line (flagged when the unit is), the last of four or more
// withdrawn.
func findingsOf(s *Snapshot) {
	for _, c := range s.Cells {
		at := c.Unit.Ended
		if at.IsZero() {
			at = bandsAt
		}
		for k := range c.Unit.Findings {
			it := Item{ID: fmt.Sprintf("f-%s-%d", c.ID, k), Unit: c.ID, State: Done, At: at.Add(-time.Duration(k) * time.Minute), Text: c.Line}
			switch {
			case k == 0 && c.State == Found:
				it.State = Found
			case k > 0:
				it.Text = fmt.Sprintf("%s: supporting finding %d", c.ID, k)
			}
			if k > 2 && k == c.Unit.Findings-1 {
				it.Status, it.Why = "superseded", "superseded by a later finding"
			}
			s.Recent = append(s.Recent, it)
		}
	}
}

// count is how many cells are in one of states.
func count(s *Snapshot, states ...string) int {
	n := 0
	for _, c := range s.Cells {
		for _, st := range states {
			if c.State == st {
				n++
			}
		}
	}
	return n
}

// doneIn is how many units of band b ended done.
func doneIn(s *Snapshot, b int) int {
	n := 0
	for _, c := range s.Cells[s.Bands[b].From : s.Bands[b].From+s.Bands[b].N] {
		switch c.State {
		case Done, Found, Recovered, Hollow:
			n++
		}
	}
	return n
}

// capOf is each running fixture's cap on units at once.
var capOf = map[string]int{"Campaign kinase-screen": 64, "Campaign filings-10k": 32}

// progressOf is a running campaign's progress, from its cells.
func progressOf(s *Snapshot) *Progress {
	return &Progress{Planned: len(s.Cells), Done: count(s, Done, Found, Recovered, Hollow), Failed: count(s, Failed),
		Skipped: count(s, Skipped), Running: count(s, Working, Waiting, Stalled, Background), Queued: count(s, Queued, Retrying)}
}

// endedOf sets an ended campaign's outcome and summary from its cells.
func endedOf(s *Snapshot, budget float64) {
	o := Outcome{N: len(s.Cells), Done: count(s, Done, Found, Recovered, Hollow), Hollow: count(s, Hollow), Skipped: count(s, Skipped),
		Findings: len(s.Recent), Budget: budget, At: bandsAt.Format("15:04")}
	o.Ended = o.Done + count(s, Failed)
	var first time.Time
	for _, c := range s.Cells {
		o.Spent += c.Unit.Spent
		if u := c.Unit; u.Ran > 0 && (first.IsZero() || u.Ended.Add(-u.Ran).Before(first)) {
			first = u.Ended.Add(-u.Ran)
		}
	}
	o.Ran = bandsAt.Sub(first)
	s.Outcome, s.Summary = &o, o.Text()
}

// failedBy groups the failed cells by their line, as the Failed list does.
func failedBy(s *Snapshot) {
	var order []string
	by := map[string][]string{}
	for _, c := range s.Cells {
		if c.State == Failed {
			if by[c.Line] == nil {
				order = append(order, c.Line)
			}
			by[c.Line] = append(by[c.Line], c.ID)
		}
	}
	for _, cause := range order {
		it := Item{Unit: by[cause][0], State: Failed, Text: cause, Units: by[cause]}
		if len(it.Units) == 1 {
			it.Text, it.Units = "failed after 3 attempts: "+cause, nil
		}
		s.Alerts = append(s.Alerts, it)
	}
}

var antResearch = []string{
	"price: 5d realised vol 41%; 30d range $109-$131",
	"options: implied move ±8.6% to the 12-18 expiry",
	"flows: dealer gamma turns negative below $114",
	"news: no scheduled catalyst before 12-18",
	"peers: beta 1.3 to the AI basket over 60 days",
	"sentiment: retail call/put 2.4, top decile of a year",
	"macro: CPI on 12-12 is the week's one event risk",
	"technicals: 50d average $118, support $112",
	"lockup: 303M shares unlock 12-15, the week's largest",
}

// antSnap is mockup A: ant-nextweek, finished.
func antSnap() Snapshot {
	s := Snapshot{Title: "Campaign ant-nextweek", Where: "pool science, 10 units on this machine", State: "finished", Taken: bandsAt,
		Report:   "ANT (Anthropic, PBC): next-week forecast, 2026-12-10 to 2026-12-18",
		Accounts: []accounts.Entry{{Status: accounts.Status{Name: "actava", Kind: accounts.Machine, State: accounts.StateOK}}},
		Findings: true, AlertsTitle: "Failed"}
	counts := []int{4, 3, 4, 2, 3, 4, 3, 3, 5}
	bandOf(&s, "research", 9, "", func(i int, c *Cell) {
		c.Line = antResearch[i]
		c.Unit.Findings, c.Unit.Spent = counts[i], 1.02+float64(i)*0.05
		c.Unit.Ran = time.Duration(190+i*12) * time.Second
		c.Unit.Ended = bandsAt.Add(-time.Duration(11-i) * time.Minute / 3)
		if i == 8 {
			c.State = Found
		}
	})
	bandOf(&s, "synthesis", 1, "synthesis needs all 9 research", func(_ int, c *Cell) {
		c.Line = "call 12-10..12-18: NEUTRAL, slight bearish, conf 40; base 50% $112-125, bull 22% $125-138, bear 28% $98-112"
		c.Unit.Findings, c.Unit.Spent, c.Unit.Ran, c.Unit.Ended = 1, 1.68, 70*time.Second, bandsAt
		c.Unit.Needs, c.Unit.NeedsText = needAll(&s, 0), "needs 9 research, all done"
		c.Unit.Wrote = "summary.md, forecast.md, evidence.md, ant_daily.csv"
	})
	findingsOf(&s)
	endedOf(&s, 40)
	return s
}

// The causes the assay screen's failed units share.
const (
	kekulize = "RDKit: Can't kekulize mol: unkekulized atoms"
	docking  = "exceeded unit_time_max 30m during docking"
)

// assaySnap is mockup B: a 500-unit screen, running.
func assaySnap() Snapshot {
	s := Snapshot{Title: "Campaign kinase-screen", Where: "pool science, 8 worker pods", State: "running", Taken: bandsAt, Now: true,
		Findings: true, AlertsTitle: "Failed"}
	bandOf(&s, "prep", 1, "", func(_ int, c *Cell) {
		c.Line, c.Unit.Ran, c.Unit.Ended = "library.sdf: 500 compounds, 0 unparsable, 12 salts stripped", 2*time.Minute, bandsAt.Add(-70*time.Minute)
	})
	bandOf(&s, "assay", 500, "every assay needs prep", func(i int, c *Cell) {
		c.Unit.Needs, c.Unit.NeedsText = []string{"prep"}, "needs prep"
		c.Unit.Spent, c.Unit.Ran, c.Unit.Ended = 0.12, 3*time.Minute, bandsAt.Add(-time.Duration(500-i)*time.Second*8)
		switch {
		case i%37 == 5:
			c.State, c.Line, c.Unit.Attempt = Failed, kekulize, 3
			if i/37 >= 10 {
				c.Line = docking
			}
		case i%61 == 2:
			c.State, c.Line = Found, fmt.Sprintf("IC50 %d nM vs CDK9, 40x selective over CDK2", 10+i/10)
		case i%71 == 3:
			c.State, c.Line, c.Unit.Attempt, c.Unit.Ended = Retrying, "retrying: the pod was lost", 2, time.Time{}
		case i >= 370 && i < 395:
			c.State, c.Line, c.Ran, c.Limit, c.Live, c.Agent = Working, "pose 3 of 5, ΔG -9.1 kcal/mol so far", "6m", "30m", true, c.ID+"-a"
			c.Unit.Ran, c.Unit.Ended = 6*time.Minute, time.Time{}
		case i == 395:
			c.State, c.Line, c.Unit.Ended = Waiting, "asks: use fallback protonation? [y/n]", time.Time{}
		case i > 395:
			c.State, c.Line, c.Unit.Attempt, c.Unit.Spent, c.Unit.Ran, c.Unit.Ended = Queued, "waiting for a slot", 0, 0, 0, time.Time{}
		default:
			c.Line = fmt.Sprintf("IC50 > %d µM, inactive at the top dose", 1+i%9)
			c.Unit.Findings = i % 2
		}
	})
	bandOf(&s, "rank", 1, "rank needs all 500 assay", func(_ int, c *Cell) {
		c.State, c.Unit.Attempt = Queued, 0
		c.Unit.Needs = needAll(&s, 1)
		left := len(c.Unit.Needs) - doneIn(&s, 1)
		c.Line = fmt.Sprintf("needs %d of %d units", left, len(c.Unit.Needs))
		c.Unit.NeedsText = fmt.Sprintf("needs 500 assay, %d done", len(c.Unit.Needs)-left)
	})
	findingsOf(&s)
	failedBy(&s)
	s.Progress = progressOf(&s)
	s.StateNote = fmt.Sprintf("%d at once (cap %d)", s.Progress.Running, capOf[s.Title])
	return s
}

var repos = []string{"auth-service", "billing-api", "cart", "cdn-purge", "checkout-web", "search-indexer", "catalog", "cms-admin", "config-svc", "docs-site",
	"edge-proxy", "events", "feature-flags", "gateway", "geo-lookup", "graphql-bff", "identity", "inventory", "invoice-pdf", "ledger",
	"mailer", "media-resize", "metrics-agent", "notify", "orders", "payments-core", "pricing", "profile", "ratings", "recommender",
	"reports", "scheduler", "session", "shipping", "sso-bridge", "tax-engine", "uploads", "user-prefs", "web-admin", "webhooks"}

// migrateFindings are the migrate units' findings, by index.
var migrateFindings = map[int]string{
	1:  "billing-api pins x/crypto v0.17 (CVE-2024-45337); bump it first",
	21: "media-resize: a race in pool.go shows only with go 1.23 timers",
	30: "reports: x/exp/slices dropped, 14 call sites moved to slices",
	39: "webhooks: upgraded, 212 tests pass, binary 3% smaller",
}

// migrateSnap is mockup C: 40 repos, then verify, which did not run.
func migrateSnap() Snapshot {
	s := Snapshot{Title: "Campaign go-1.23", Where: "pool eng", State: "finished", Taken: bandsAt, Findings: true, AlertsTitle: "Failed",
		NoReport: "no report: verify, the unit that combines the others, did not run"}
	causes := map[int]string{
		5: "tests fail after the upgrade: generated code changed", 13: "tests fail after the upgrade: generated code changed", 19: "tests fail after the upgrade: generated code changed",
		26: "go.mod: a module requires go >= 1.24", 33: "go.mod: a module requires go >= 1.24", 38: "exceeded unit_time_max 45m during go mod tidy",
	}
	bandOf(&s, "migrate", 40, "", func(i int, c *Cell) {
		c.Unit.Item, c.Unit.Spent, c.Unit.Ran = repos[i], 1.2, 9*time.Minute
		c.Line = repos[i] + ": upgraded, tests pass"
		c.Unit.Ended = bandsAt.Add(-time.Duration(40-i) * time.Minute)
		if f, ok := migrateFindings[i]; ok {
			c.Line, c.Unit.Findings = f, 1
		}
		switch {
		case causes[i] != "":
			c.State, c.Line, c.Unit.Attempt = Failed, causes[i], 3
		case i == 1 || i == 21 || i == 30:
			c.State = Found
		case i == 8 || i == 24:
			c.State = Recovered
		}
	})
	bandOf(&s, "verify", 1, "verify needs all 40 migrate", func(_ int, c *Cell) {
		c.State, c.Word, c.Line, c.Unit.Attempt = Queued, "not run", "not run: 6 of its 40 needs failed, and on_fail is stop", 0
		c.Unit.Needs, c.Unit.NeedsText = needAll(&s, 0), "needs 40 migrate, 6 failed"
	})
	findingsOf(&s)
	failedBy(&s)
	endedOf(&s, 80)
	return s
}

// pipelineSnap is mockup D: fetch 200, analyse 200, rank 1, running.
func pipelineSnap() Snapshot {
	s := Snapshot{Title: "Campaign filings-10k", Where: "pool science, 4 worker pods", State: "running", Taken: bandsAt, Now: true,
		Findings: true, AlertsTitle: "Failed"}
	bandOf(&s, "fetch", 200, "", func(i int, c *Cell) {
		c.Line, c.Unit.Ran, c.Unit.Ended = "fetched the 10-K", 10*time.Second, bandsAt.Add(-38*time.Minute+time.Duration(i)*time.Second)
		if i%60 == 17 {
			c.State = Recovered
		}
	})
	bandOf(&s, "analyse", 200, "every analyse needs all 200 fetch", func(i int, c *Cell) {
		c.Unit.Needs, c.Unit.NeedsText = needAll(&s, 0), "needs 200 fetch, all done"
		c.Unit.Spent, c.Unit.Ran, c.Unit.Ended = 0.18, 3*time.Minute, bandsAt.Add(-time.Duration(122-i)*10*time.Second)
		switch {
		case i >= 122:
			c.State, c.Line, c.Unit.Attempt, c.Unit.Spent, c.Unit.Ran, c.Unit.Ended = Queued, "waiting for a slot", 0, 0, 0, time.Time{}
		case i%7 == 3:
			c.State, c.Line, c.Ran, c.Limit, c.Live, c.Agent = Working, "reading Item 1A risk factors: 38 of 61 paragraphs scored", "4m", "15m", true, c.ID+"-a"
			c.Unit.Ran, c.Unit.Ended = 4*time.Minute, time.Time{}
		case i == 29 || i == 33:
			c.State, c.Line = Failed, "the 10-K came back empty"
		case i == 20:
			c.State, c.Line = Found, "risk factors doubled since last year"
		default:
			c.Line = "scored 61 paragraphs"
		}
	})
	bandOf(&s, "rank", 1, "rank needs all 200 analyse", func(_ int, c *Cell) {
		c.State, c.Unit.Attempt = Queued, 0
		c.Unit.Needs = needAll(&s, 1)
		done := doneIn(&s, 1)
		c.Line = fmt.Sprintf("needs %d of 200 units", 200-done)
		c.Unit.NeedsText = fmt.Sprintf("needs 200 analyse, %d done", done)
	})
	findingsOf(&s)
	failedBy(&s)
	s.Progress = progressOf(&s)
	s.StateNote = fmt.Sprintf("%d at once (cap %d)", s.Progress.Running, capOf[s.Title])
	return s
}
