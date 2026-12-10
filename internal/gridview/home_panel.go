package gridview

// The selected campaign's record, under the map in every mode:
// a lab notebook's line for it. Its name, id, state, pool and n, with the
// units by state while it runs, or how long it ran. Then how many units
// succeeded with a 95% Wilson interval, labelled "succeeded" so it is
// never read as a result of the work itself, its findings, its spend a
// unit and of its budget. Then its newest flagged finding, else its
// report's headline; then its progress bar. Under 80 columns it is one
// line. It shows the first site before any move.

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/theme"
)

// Wilson is the 95% Wilson score interval of s successes in n trials
// (z = 1.96), as fractions; ok is false when n is 0.
func Wilson(s, n int) (lo, hi float64, ok bool) {
	if n <= 0 || s < 0 || s > n {
		return 0, 0, false
	}
	const z = 1.96
	p, nf := float64(s)/float64(n), float64(n)
	den := 1 + z*z/nf
	mid := (p + z*z/(2*nf)) / den
	half := z * math.Sqrt(p*(1-p)/nf+z*z/(4*nf*nf)) / den
	return max(mid-half, 0), min(mid+half, 1), true
}

// pct is a fraction in whole percent.
func pct(f float64) int { return int(math.Round(f * 100)) }

// panelRows is the rows the record takes: one under 80 columns, four on a
// tall pane (its bar the fourth), else three. It does not change with
// the cursor, so the map never shifts.
func (m *Model) panelRows() int {
	switch {
	case m.w < 80:
		return 1
	case m.h >= 28:
		return 4
	}
	return 3
}

// panelLines are the record's lines, panelRows of them.
func (m *Model) panelLines(p homePlan) []string {
	out := make([]string, m.panelRows())
	c, n, ok := m.homeCellAt(p, m.cursor)
	head := " " + fg(theme.Select).Render("▸") + " "
	bold := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(theme.Text))
	dim := fg(theme.Subtext0)
	switch {
	case !ok && m.siteQuery != "":
		out[0] = " " + dim.Render("no campaign matches \""+m.siteQuery+"\", Esc shows all")
	case !ok:
	case n > 1:
		lk := lookOf(c.State)
		out[0] = head + dim.Render(fmt.Sprintf("%d campaigns from %s, the most urgent ", n, c.label())) + fg(lk.Color()).Render(lk.Word) + dim.Render(", Enter zooms in")
	case c.Site == nil:
		out[0] = head + bold.Render(c.label()) + "  " + dim.Render(c.Line)
	case len(out) == 1:
		out[0] = head + bold.Render(c.label()) + "  " + dim.Render(joinNote(siteBrief(c.Site, m.clock())...))
	default:
		lines := siteRecord(c, m.clock())
		out[0] = head + bold.Render(c.label()) + "  " + dim.Render(lines[0])
		for i := 1; i < len(out) && i < len(lines); i++ {
			out[i] = "   " + dim.Render(lines[i])
		}
		if len(out) > 3 && c.Bar != nil {
			out[3] = "   " + progressBar(c.Bar, min(m.w-5, 48))
		}
	}
	for i, l := range out {
		out[i] = ansi.Truncate(l, max(m.w-1, 1), "…")
	}
	return out
}

// succeeded is the campaign's units that succeeded, said as its view says
// them (Succeeded): the home and the campaign say one campaign one way.
func succeeded(s *Site, short bool) string { return Succeeded(s.Done, s.Done+s.Failed, short) }

// Succeeded is how many of n ended units succeeded, as a campaign's
// summary and its bands say it: "succeeded 34/40 (85%, 95% CI
// 71–93%)", the percentage left out when all did; the interval only from
// five, "succeeded 3/4" below; with short the interval alone. "" for none.
func Succeeded(s, n int, short bool) string {
	lo, hi, ok := Wilson(s, n)
	switch {
	case !ok:
		return ""
	case n < 5:
		return fmt.Sprintf("succeeded %d/%d", s, n)
	case short:
		return fmt.Sprintf("succeeded %d/%d (%d–%d%%)", s, n, pct(lo), pct(hi))
	case s == n:
		return fmt.Sprintf("succeeded %d/%d (95%% CI %d–%d%%)", s, n, pct(lo), pct(hi))
	}
	return fmt.Sprintf("succeeded %d/%d (%d%%, 95%% CI %d–%d%%)", s, n, pct(float64(s)/float64(n)), pct(lo), pct(hi))
}

// ran is how long the campaign has run, or ran: "Δt 12m"; "" when its
// start is not known.
func ran(s *Site, now time.Time) string {
	if s.Started.IsZero() {
		return ""
	}
	end := now
	if !s.Running && !s.Ended.IsZero() {
		end = s.Ended
	}
	return "Δt " + span(end.Sub(s.Started))
}

// siteRecord is the record's lines after the name: what it is, how it
// went, and what it found.
func siteRecord(c Cell, now time.Time) []string {
	s := c.Site
	pool := s.Pool
	if pool == "" {
		pool = "this machine"
	}
	first := []string{cellWord(c), pool, "n = " + Count(s.Units)}
	if c.label() != c.ID {
		first = append([]string{c.ID}, first...)
	}
	second := []string{succeeded(s, false), stars(s)}
	// Spend a unit only once it ended: while it runs, spend counts
	// attempts still under way and retries that no unit has to show.
	if done := s.Done + s.Failed; !s.Running && done > 0 && s.Spent > 0 {
		second = append(second, Money(s.Spent/float64(done))+" a unit")
	}
	switch {
	case s.Budget > 0:
		second = append(second, Money(s.Spent)+" of "+Money(s.Budget))
	case s.Spent > 0:
		second = append(second, Money(s.Spent)+" spent")
	}
	if s.Running {
		for _, k := range []struct {
			n    int
			word string
		}{{s.Done, "done"}, {s.Working, "working"}, {s.Queued, "queued"}, {s.Failed, "failed"}} {
			if k.n > 0 {
				first = append(first, Count(k.n)+" "+k.word)
			}
		}
		second = append(second, ran(s, now))
	} else {
		first = append(first, ran(s, now))
	}
	third := s.Headline
	if s.Finding != "" {
		third = "★ " + s.Finding
	}
	return []string{joinNote(first...), joinNote(second...), oneLine(third)}
}

// siteBrief is the record on one line, for a narrow pane: how many
// succeeded, its findings and how long it ran.
func siteBrief(s *Site, now time.Time) []string {
	if out := succeeded(s, true); out != "" {
		return []string{out, stars(s), strings.TrimPrefix(ran(s, now), "Δt ")}
	}
	return []string{"n = " + Count(s.Units), stars(s), strings.TrimPrefix(ran(s, now), "Δt ")}
}

// stars is "★ 4", or "" when the findings are not known.
func stars(s *Site) string {
	if s.Findings < 0 {
		return ""
	}
	return "★ " + Count(s.Findings)
}

// oneLine is text with its runs of blanks, newlines too, made one space.
func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }
