package campaign

// A wave's digest: when every unit of a wave has ended, the
// owner gets one report of a few lines on it. A wave is a group of the
// file (a [unit.x] section) when any group has more than one unit, else a
// layer of needs: the units that need nothing, then those that need only
// them, and so on.

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/findings"
	"github.com/actava-ai/lattice/internal/pool"
)

// waves are a campaign's waves in file order, and each one's units.
type waves struct {
	order []string
	units map[string][]string
}

// wavesOf splits a campaign into its waves: by group, or by needs layer
// ("1", "2", …) when every group is one unit.
func wavesOf(s Spec) waves {
	byGroup := slices.ContainsFunc(s.Units, func(u Unit) bool { return u.Group != "" && u.Group != u.ID })
	w := waves{units: map[string][]string{}}
	layer := make(map[string]int, len(s.Units))
	for _, u := range s.Units { // in dependency order: a need's layer is known
		name := u.Group
		if !byGroup || name == "" {
			for _, n := range u.Needs {
				layer[u.ID] = max(layer[u.ID], layer[n]+1)
			}
			name = strconv.Itoa(layer[u.ID] + 1)
		}
		if _, ok := w.units[name]; !ok {
			w.order = append(w.order, name)
		}
		w.units[name] = append(w.units[name], u.ID)
	}
	return w
}

// waveEnded says every unit of ids has ended: done, failed or skipped.
func waveEnded(st *State, ids []string) bool {
	return !slices.ContainsFunc(ids, func(id string) bool {
		s := st.Units[id].State
		return s == Pending || s == Running
	})
}

// reportWaves sends one report for the waves that ended since the last
// step. The last wave's end is the campaign's, which its own report says.
func (r *Runner) reportWaves(ctx context.Context, now time.Time) {
	if Finished(r.st) {
		return
	}
	var ended []string
	for _, name := range r.w.waves.order {
		if !r.w.told[name] && waveEnded(r.st, r.w.waves.units[name]) {
			r.w.told[name] = true
			ended = append(ended, name)
		}
	}
	if len(ended) == 0 {
		return
	}
	var feed []pool.Discovery
	if r.Findings != nil {
		var err error
		if feed, err = r.Findings(ctx); err != nil {
			fmt.Fprintln(r.Out, "lattice campaign: read findings for a wave's digest:", err)
		}
	}
	var lines []string
	for _, name := range ended {
		lines = append(lines, r.digest(name, feed, now)...)
	}
	r.tell(reportProgress, lines)
}

// digest is a wave's end in 3 or 4 lines: its units by how they ended,
// the spend, its findings with their importance, and why units failed.
func (r *Runner) digest(name string, feed []pool.Discovery, now time.Time) []string {
	ids := r.w.waves.units[name]
	n := map[string]int{}
	spend := 0.0
	var failed []UnitState
	hollow := 0
	for _, id := range ids {
		us := r.st.Units[id]
		n[us.State]++
		if us.State == Done && us.NoAnswer {
			hollow++
		}
		spend += us.SpendUSD
		if us.State == Failed {
			failed = append(failed, us)
		}
	}
	all := Counts(r.st)
	lines := []string{
		waveCounts(name, n[Done], n[Failed], hollow, n[Skipped]),
		fmt.Sprintf("spend: $%.2f this wave, $%.2f in all; the campaign has %d running and %d queued", spend, r.st.SpentUSD, all[Running], all[Pending]),
		waveFindings(r.st, feed, ids),
	}
	if len(failed) > 0 {
		lines = append(lines, "failed: "+topCauses(failed, r.w.ids, now))
	}
	return lines
}

// waveFindings is the line on the open findings of the wave's units:
// how many, how many flagged high, and the first headlines, high first.
func waveFindings(st *State, feed []pool.Discovery, ids []string) string {
	in := make(map[string]bool, len(ids))
	for _, id := range ids {
		in[id] = true
	}
	var open []findings.Finding
	for _, f := range FoldFeed(st, feed) {
		if f.Status == findings.Open && in[f.Unit] {
			open = append(open, f)
		}
	}
	if len(open) == 0 {
		return "findings: none"
	}
	high := func(f findings.Finding) bool { return f.Importance == pool.High }
	slices.SortStableFunc(open, func(a, b findings.Finding) int {
		switch {
		case high(a) == high(b):
			return 0
		case high(a):
			return -1
		}
		return 1
	})
	nHigh := len(slices.DeleteFunc(slices.Clone(open), func(f findings.Finding) bool { return !high(f) }))
	var heads []string
	for _, f := range open[:min(2, len(open))] {
		h := clipText(f.Headline, 80)
		if high(f) {
			h = "★ " + h
		}
		heads = append(heads, h)
	}
	return fmt.Sprintf("findings: %d (%d high): %s", len(open), nHigh, strings.Join(heads, "; "))
}

// waveCounts is a digest's first line: how the wave's units ended, in
// words a person reads without the campaign file. Units that ended done
// without a result, and skipped ones, are named only when there are any.
func waveCounts(name string, done, failed, hollow, skipped int) string {
	s := fmt.Sprintf("wave %s ended: %d done", name, done)
	if hollow > 0 {
		s += fmt.Sprintf(" (%d without a result)", hollow)
	}
	s += fmt.Sprintf(", %d failed", failed)
	switch {
	case skipped == 1:
		s += ", 1 skipped because a unit it depends on failed"
	case skipped > 1:
		s += fmt.Sprintf(", %d skipped because a unit they depend on failed", skipped)
	}
	return s
}
