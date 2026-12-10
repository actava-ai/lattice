package gridview

// An ended campaign's outcome as the view says it:
// one line, like a lab notebook's,
// "n = 10 · succeeded 10/10 (95% CI 72–100%) · ★ 36 · $13.52 of $40.00 ·
// $1.35 a unit · Δt 6m · 09:58". A pane too narrow for it drops the end
// time, then the cost a unit, then the budget, then says the interval
// short; only a pane too narrow for that wraps it at its dots, never
// cutting it.

import (
	"fmt"
	"time"

	"github.com/charmbracelet/lipgloss"
)

// Outcome is an ended campaign's numbers.
type Outcome struct {
	// N is the units it planned; Done of Ended (done and failed) succeeded;
	// Hollow of the done left no result, and Skipped did not run.
	N, Done, Ended, Hollow, Skipped int
	Findings                        int
	Spent, Budget                   float64
	Ran                             time.Duration
	At                              string // when it ended: "09:58", "Nov 30 12:28"
}

// outcomeDrops is how much a narrow pane leaves out, least needed first.
const (
	keepAll = iota
	dropAt
	dropAUnit
	dropBudget
	shortCI
)

// parts are the outcome's groups, with what level leaves out left out.
func (o Outcome) parts(level int) []string {
	ok := Succeeded(o.Done, o.Ended, level >= shortCI)
	if o.Hollow > 0 {
		ok = joinComma(ok, fmt.Sprintf("%d without a result", o.Hollow))
	}
	if o.Skipped > 0 {
		ok = joinComma(ok, fmt.Sprintf("%d skipped", o.Skipped))
	}
	out := []string{"n = " + Count(o.N), ok}
	if o.Findings > 0 {
		out = append(out, "★ "+Count(o.Findings))
	}
	spend := Money(o.Spent)
	if o.Budget > 0 && level < dropBudget {
		spend += " of " + Money(o.Budget)
	}
	out = append(out, spend)
	if o.Done > 0 && o.Spent > 0 && level < dropAUnit {
		out = append(out, Money(o.Spent/float64(o.Done))+" a unit")
	}
	if o.Ran > 0 {
		out = append(out, "Δt "+span(o.Ran))
	}
	if level < dropAt {
		out = append(out, o.At)
	}
	return out
}

// Text is the outcome whole, on one line.
func (o Outcome) Text() string { return joinNote(o.parts(keepAll)...) }

// fit is the outcome in w columns: one line, giving up its least needed
// parts first; wrapped at its dots only when even that is too wide.
func (o Outcome) fit(w int) []string {
	for level := keepAll; level <= shortCI; level++ {
		if line := joinNote(o.parts(level)...); lipgloss.Width(line) <= w {
			return []string{line}
		}
	}
	return flow(o.parts(shortCI), segSep, w, wrapCommas)
}

func joinComma(a, b string) string {
	if a == "" {
		return b
	}
	return a + ", " + b
}
