package gridview

import (
	"context"
	"fmt"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
)

// homeAt is when the home fixtures are drawn.
var homeAt = time.Date(2026, 12, 9, 0, 40, 0, 0, time.UTC)

// siteCell is a campaign cell of the home: running when it has units
// working or queued, else ended at homeAt less ten minutes.
func siteCell(id, name, pool string, units, done, working, queued, failed, findings int, spent float64) Cell {
	s := &Site{Name: name, Pool: pool, Units: units, Done: done, Working: working, Queued: queued, Failed: failed, Findings: findings,
		Spent: spent, Started: homeAt.Add(-22 * time.Minute), Running: working+queued > 0}
	c := Cell{ID: id, Site: s, State: Working, Word: "running",
		Bar: &Progress{Planned: units, Done: done, Failed: failed, Running: working, Queued: queued}}
	switch {
	case s.Running:
		c.Alert = failed > 0
	case failed > 0:
		c.State, c.Word = Recovered, "finished, with failures"
	default:
		c.State, c.Word = Done, "finished"
	}
	if !s.Running {
		s.Ended = homeAt.Add(-10 * time.Minute)
	}
	c.Line = fmt.Sprintf("%d/%d done", done, units)
	return c
}

// threeSites is mockup 2: a failing sweep and a finished one on science,
// a hypothesis test whose runner stopped, on lab.
func threeSites() []Cell {
	lr := siteCell("c1211", "lr-sweep", "science", 40, 9, 12, 17, 2, 1, 7.0)
	lr.Site.Budget, lr.Site.Finding = 50, "lr 3e-4 diverges after step 800 on 2 of 3 seeds"
	mp := siteCell("c1208", "melting-pts", "science", 47, 47, 0, 0, 0, 4, 63)
	mp.Site.Headline = "Melting points agree with NIST within 2 K"
	dh := siteCell("c1213", "drift-hyp", "lab", 12, 3, 0, 0, 0, -1, 1.2)
	dh.State, dh.Word = Waiting, "runner stopped"
	return []Cell{lr, mp, dh}
}

// manySites is n campaigns, the first two failing and one stopped, the
// rest finished; the even ones on science.
func manySites(n int) []Cell {
	var out []Cell
	names := []string{"tox-panel", "sp500-10k", "go-126", "assay-b", "dimer-scan", "ref-check", "dft-batch", "cite-audit"}
	for i := range n {
		pool := "lab"
		if i%2 == 0 {
			pool = "science"
		}
		name := fmt.Sprintf("%s-%d", names[i%len(names)], i)
		var c Cell
		switch {
		case i < 2:
			c = siteCell(fmt.Sprintf("c%d", 1300-i), name, pool, 40, 10, 8, 16, 6, -1, 12)
		case i == 2:
			c = siteCell(fmt.Sprintf("c%d", 1300-i), name, pool, 12, 3, 0, 0, 0, -1, 1.2)
			c.State, c.Word = Waiting, "runner stopped"
		case i < 9:
			c = siteCell(fmt.Sprintf("c%d", 1300-i), name, pool, 50, 20, 10, 20, 0, -1, 30)
		default:
			c = siteCell(fmt.Sprintf("c%d", 1300-i), name, pool, 47, 45, 0, 0, 2-i%3/2*2, 4, 88)
		}
		out = append(out, c)
	}
	return out
}

// homeSnap is a home over cells, with the accounts line: its facts count
// the campaigns only, and its state is the most urgent of the cells, as
// the grid's home source makes them.
func homeSnap(cells []Cell) Snapshot {
	n, units, spent := 0, 0, 0.0
	var errs, waiting, working int
	for _, c := range cells {
		switch {
		case c.Alert || c.State == Failed:
			errs++
		case c.State == Waiting:
			waiting++
		case c.State == Working:
			working++
		}
		if c.Site != nil && !c.Site.Earlier {
			n++
			units += c.Site.Units
			spent += c.Site.Spent
		}
	}
	s := Snapshot{Title: "This session", Noun: "campaign", Taken: homeAt, Cells: cells,
		AlertsTitle: "Stopped or failing", RecentTitle: "Ended this session",
		Accounts: []accounts.Entry{subMe}, Home: &Home{Since: "since 00:18"}}
	s.State, s.Count = Pulse(errs, waiting, 0, working)
	if n > 0 {
		s.Home.Facts = []string{counted(n, "campaign"), "n = " + counted(units, "unit"), Money(spent)}
	}
	return s
}

// inGrid makes m the grid's dashboard, whose q asks how to leave.
func inGrid(m *Model) *Model {
	m.onQuit = func(context.Context) error { return nil }
	return m
}

// earlierSrc is a home source that adds earlier campaigns on e.
type earlierSrc struct {
	fakeSource
	session, earlier []Cell
	on               bool
}

func (e *earlierSrc) ShowEarlier(on bool) { e.on = on }

func (e *earlierSrc) Snapshot(context.Context) (Snapshot, error) {
	s := homeSnap(e.session)
	s.Home.Earlier, s.Home.EarlierShown, s.Home.Last = len(e.earlier), e.on, "lr-sweep finished yesterday 17:40"
	if e.on {
		s.Cells = append(s.Cells, e.earlier...)
	}
	return s, nil
}

func (e *earlierSrc) Open(context.Context, string) (Source, func(), error) {
	return &fakeSource{}, func() {}, nil
}

func (e *earlierSrc) Follow() string { return "" }

// earlierOf is cells marked as from before this session.
func earlierOf(cells []Cell) []Cell {
	for i := range cells {
		cells[i].Site.Earlier = true
		cells[i].ID = "e" + cells[i].ID
	}
	return cells
}
