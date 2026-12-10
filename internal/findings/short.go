package findings

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/actava-ai/lattice/internal/pool"
)

// ShortIDs maps the full id of every finding record to its short id,
// "<who>/<n>": who is Finding.Who() and n the 1-based ordinal of that
// who's findings in full-id order (R32). Change records (retract, dismiss,
// restore) have none; a replace record is a finding and has one. Full ids
// stay what records store and target; people and agents see short ones.
func ShortIDs(recs []pool.Discovery) map[string]string {
	type rec struct{ id, who string }
	var fs []rec
	for _, d := range recs {
		if isChange(d) {
			continue
		}
		fs = append(fs, rec{idOf(d), who(d)})
	}
	slices.SortStableFunc(fs, func(a, b rec) int { return strings.Compare(a.id, b.id) })
	n := map[string]int{}
	out := make(map[string]string, len(fs))
	for _, f := range fs {
		n[f.who]++
		out[f.id] = f.who + "/" + strconv.Itoa(n[f.who])
	}
	return out
}

// isChange says d is a change record that is not itself a finding.
func isChange(d pool.Discovery) bool { return d.Action != "" && d.Action != actReplace }

// Resolve is the full id of the record s names: s is a short id of a
// finding in recs or a full id of a record in recs. An id it does not
// know, however written, is an error naming it.
func Resolve(recs []pool.Discovery, s string) (string, error) {
	s = strings.TrimSpace(s)
	for _, d := range recs {
		if idOf(d) == s {
			return s, nil
		}
	}
	for full, short := range ShortIDs(recs) {
		if short == s {
			return full, nil
		}
	}
	return "", fmt.Errorf("no finding %s", s)
}
