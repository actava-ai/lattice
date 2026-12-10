package campaign

import (
	"github.com/actava-ai/lattice/internal/findings"
	"github.com/actava-ai/lattice/internal/pool"
)

// FoldUnits is what the fold needs of each unit: its latest attempt and
// whether it ended done.
func FoldUnits(st *State) map[string]findings.Unit {
	units := make(map[string]findings.Unit, len(st.Units))
	for id, us := range st.Units {
		units[id] = findings.Unit{Latest: us.Attempts, Done: us.State == Done}
	}
	return units
}

// FoldFeed is the campaign's findings as every view shows them: folded,
// an agent's repeat of a finding listed once.
func FoldFeed(st *State, feed []pool.Discovery) []findings.Finding {
	var out []findings.Finding
	seen := map[[2]string]bool{}
	for _, f := range findings.Fold(feed, FoldUnits(st)) { // open ones first, so a repeat never hides one
		if k := [2]string{f.Who(), f.Headline}; !seen[k] {
			seen[k] = true
			out = append(out, f)
		}
	}
	return out
}
