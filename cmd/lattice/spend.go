package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/spend"
	"github.com/actava-ai/lattice/internal/termui"
	ubar "github.com/actava-ai/lattice/internal/usage"
)

// cmdSpend prints what each agent has cost and the lattice-wide total, read
// from the agents' own session files. No model is called.
func cmdSpend(f *lattice.Lattice, args []string) error {
	fs := cmdFlags("spend")
	asJSON := fs.Bool("json", false, "machine-readable output")
	today := fs.Bool("today", false, "per-profile usage today and the Copilot month (raw units)")
	since := fs.String("since", "", "per-profile usage since a duration (24h, 7d) or a date (2006-01-02), whole days, at most 40")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *today || *since != "" {
		now := time.Now()
		from := now
		if *since != "" {
			t, err := parseSince(*since, now)
			if err != nil {
				return err
			}
			from = t
		}
		c := f.UsageConfig()
		return writeUsage(os.Stdout, c, f.ObserveUsage(now, c), from, now, *asJSON)
	}
	rows, total := f.SpendAll()
	return writeSpend(os.Stdout, rows, total, *asJSON)
}

func writeSpend(out io.Writer, rows []lattice.AgentSpend, total spend.Spend, asJSON bool) error {
	if asJSON {
		e := json.NewEncoder(out)
		e.SetIndent("", "  ")
		return e.Encode(struct {
			Agents []lattice.AgentSpend `json:"agents"`
			Total  spend.Spend          `json:"total"`
			Note   string               `json:"note"`
		}{rows, total, lattice.SpendNote})
	}
	o := termui.New(out)
	if len(rows) == 0 {
		msg := "no agents\n"
		if o.Rich {
			msg = "No agents yet. Start one: " + o.Accent("lattice spawn <name> claude .") + "\n"
		}
		_, err := io.WriteString(out, msg)
		return err
	}
	if o.Rich {
		return writeSpendRich(out, o, rows, total)
	}
	w := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tPROFILE\tCALLS\tTOKENS\tSPEND")
	for _, r := range rows {
		if !r.Known {
			fmt.Fprintf(w, "%s\t%s\t-\t-\tno usage recorded\n", r.Name, r.Profile)
			continue
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.Name, r.Profile, calls(r.Calls), spend.Tokens(r.Total()), r.Short())
	}
	fmt.Fprintf(w, "TOTAL\t\t%s\t%s\t%s\n", calls(total.Calls), spend.Tokens(total.Total()), total.Short())
	if err := w.Flush(); err != nil {
		return err
	}
	_, err := fmt.Fprintf(out, "\n%s\n", lattice.SpendNote)
	return err
}

// writeSpendRich is the spend table on a terminal: numbers to the right,
// the total in bold, the note dim.
func writeSpendRich(out io.Writer, o *termui.Out, rows []lattice.AgentSpend, total spend.Spend) error {
	t := termui.Table{Cols: []termui.Column{{Head: "name"}, {Head: "profile"}, {Head: "calls", Right: true},
		{Head: "tokens", Right: true}, {Head: "spend", Right: true}}}
	for _, r := range rows {
		if !r.Known {
			t.Rows = append(t.Rows, []string{r.Name, r.Profile, "-", "-", o.Dim("none recorded")})
			continue
		}
		t.Rows = append(t.Rows, []string{r.Name, r.Profile, calls(r.Calls), spend.Tokens(r.Total()), r.Short()})
	}
	t.Rows = append(t.Rows, []string{o.Bold("total"), "", calls(total.Calls), spend.Tokens(total.Total()), o.Bold(total.Short())})
	if _, err := io.WriteString(out, o.Render(t)); err != nil {
		return fmt.Errorf("spend: %w", err)
	}
	_, err := fmt.Fprintln(out, "\n"+o.Dim(lattice.SpendNote))
	return err
}

// writeUsage is the `--today` and `--since` view:
// the day ledger's tallies per profile from from's day through
// today, with raw credits and tokens.
func writeUsage(out io.Writer, c ubar.Config, l *ubar.Ledger, from, now time.Time, asJSON bool) error {
	tallies := l.Since(from)
	monthAIC := l.MonthAIC(now)
	period := "TODAY"
	if day := ubar.Day(from); day != ubar.Day(now) {
		period = "SINCE " + day
	}
	if asJSON {
		e := json.NewEncoder(out)
		e.SetIndent("", "  ")
		return e.Encode(struct {
			Day             string                `json:"day"`
			Since           string                `json:"since"`
			Profiles        map[string]ubar.Tally `json:"profiles"`
			CopilotMonthAIC float64               `json:"copilot_month_aic"`
			CopilotAllow    float64               `json:"copilot_month_allowance"`
		}{ubar.Day(now), ubar.Day(from), tallies, monthAIC, c.CopilotMonthAIC})
	}
	names := make([]string, 0, len(tallies))
	for n := range tallies {
		names = append(names, n)
	}
	sort.Strings(names)
	w := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	fmt.Fprintf(w, "PROFILE\tAIC\tTOKENS\tEST. $ %s\n", period)
	for _, n := range names {
		t := tallies[n]
		aic, cost := "-", ubar.USD(t.USD)
		if t.Kind == spend.Copilot {
			aic = spend.Credits(t.AIC)
		}
		if t.Unpriced {
			cost = "no price for the model"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", n, aic, spend.Tokens(t.Tokens), cost)
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if len(names) == 0 {
		fmt.Fprintln(out, "nothing spent "+strings.ToLower(period))
	}
	if pct, over, ok := c.CopilotPct(monthAIC); ok {
		line := fmt.Sprintf("\nCopilot this month: %s of %s AIC (%d%%)", spend.Credits(monthAIC), spend.Credits(c.CopilotMonthAIC), pct)
		if over > 0 {
			line += ", " + ubar.USD(over) + " over the allowance"
		}
		fmt.Fprintln(out, line)
	}
	_, err := fmt.Fprintln(out, "\nlattice agents only, counted from when lattice first saw each session; $ is list price, not your bill")
	return err
}

// calls renders a call count, or "-" for a tool that keeps a running total
// without one.
func calls(n int) string {
	if n == 0 {
		return "-"
	}
	return strconv.Itoa(n)
}

// parseSince reads 24h, 3d or a date.
func parseSince(s string, now time.Time) (time.Time, error) {
	if n, ok := strings.CutSuffix(s, "d"); ok {
		var d int
		if _, err := fmt.Sscanf(n, "%d", &d); err == nil && d > 0 {
			return now.AddDate(0, 0, -d), nil
		}
	}
	if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return now.Add(-d), nil
	}
	if t, err := time.ParseInLocation("2006-01-02", s, time.Local); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("--since %q: want a duration (24h, 3d) or a date (2006-01-02)", s)
}
