package campaign

import "fmt"

// Summary is a campaign in a few numbers: what its view's cards and the
// status line show.
type Summary struct {
	State     string  `json:"state"`             // running, finished, stopped, budget, "stopped: <why>" (TimeUp)
	Paused    bool    `json:"paused,omitempty"`  // running, but no new attempts start
	Ceiling   int     `json:"ceiling,omitempty"` // attempts running at once at most
	Planned   int     `json:"planned"`
	Done      int     `json:"done"`
	Running   int     `json:"running"`
	Pending   int     `json:"pending"`
	Failed    int     `json:"failed"`
	Skipped   int     `json:"skipped"`
	Recovered int     `json:"recovered"` // done after at least one failed attempt
	Retrying  int     `json:"retrying"`  // pending again after a failed attempt
	SpentUSD  float64 `json:"spent_usd"`
	BudgetUSD float64 `json:"budget_usd,omitempty"`
}

// Summarize folds a campaign's state into its summary.
func Summarize(s Spec, st *State) Summary {
	sum := Summary{Planned: len(s.Units), SpentUSD: st.SpentUSD, BudgetUSD: s.Budget, Ceiling: st.Ceiling}
	for _, us := range st.Units {
		switch us.State {
		case Done:
			sum.Done++
			if us.Recovered() {
				sum.Recovered++
			}
		case Running:
			sum.Running++
		case Pending:
			sum.Pending++
			if us.Fails > 0 {
				sum.Retrying++
			}
		case Failed:
			sum.Failed++
		case Skipped:
			sum.Skipped++
		}
	}
	sum.Paused = st.Paused && !st.Stopped && !Finished(st)
	switch {
	case st.Stopped:
		sum.State = "stopped"
	case !Finished(st):
		sum.State = "running"
	case st.BudgetStop:
		sum.State = "budget"
	case st.TimeUp != "":
		sum.State = "stopped: " + st.TimeUp
	default:
		sum.State = "finished"
	}
	return sum
}

// Line is the summary on one line.
func (s Summary) Line() string {
	spend := fmt.Sprintf("$%.2f", s.SpentUSD)
	if s.BudgetUSD > 0 {
		spend += fmt.Sprintf(" of $%.2f", s.BudgetUSD)
	}
	// Paused qualifies the state rather than replacing it: a paused campaign
	// whose runner has gone must still say so first.
	state := s.State
	switch {
	case s.Paused && state == "running":
		state = "paused"
	case s.Paused:
		state += " (paused)"
	}
	if s.Ceiling > 0 && s.State == "running" {
		state += fmt.Sprintf(" · at most %d at once", s.Ceiling)
	}
	return fmt.Sprintf("%s · %d/%d done · %d running · %d pending · %d recovered · %d failed · %d skipped · %s",
		state, s.Done, s.Planned, s.Running, s.Pending, s.Recovered, s.Failed, s.Skipped, spend)
}
