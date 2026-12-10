package findings

import (
	"slices"

	"github.com/actava-ai/lattice/internal/pool"
)

// What a unit may see of its peers' findings. Mirrors the
// campaign's peers values; an empty or unknown value is independent.
const (
	peersRead      = "read"
	peersFinished  = "finished"
	peersHeadlines = "headlines"
)

// Visible says whether the unit self, whose peers setting is peers, sees f on
// the board, and whether it sees it in full (with its evidence path and, for
// a withdrawn one, why). A blocker and a unit's own findings are always
// shown in full; an independent unit sees nothing else.
func Visible(f Finding, peers, self string, units map[string]Unit) (show, full bool) {
	if f.Kind == KindBlocker || (self != "" && f.Who() == self) {
		return true, true
	}
	switch peers {
	case peersRead:
		return true, true
	case peersHeadlines:
		return true, false
	case peersFinished:
		d := units[f.Unit].Done // a running peer's results do not show at all
		return d, d
	}
	return false, false
}

// History is the chain of replacements the finding id belongs to, and every change
// record aimed at one of them that is valid (an ignored retract never
// shows), oldest first. A change record comes back as a Finding with no
// headline and no Short, and the status it gave its target ("restored" for
// a restore). A replace record is both a link and a change; it appears once,
// as a link. id is a short or a full id; empty when it is no finding.
func History(recs []pool.Discovery, units map[string]Unit, id string) []Finding {
	fs := Fold(recs, units)
	byID := map[string]*Finding{}
	byShort := map[string]string{}
	for i := range fs {
		byID[fs[i].ID] = &fs[i]
		byShort[fs[i].Short] = fs[i].ID
	}
	if full, ok := byShort[id]; ok {
		id = full
	}
	if byID[id] == nil {
		return nil
	}
	chain := map[string]bool{}
	var walk func(string)
	walk = func(x string) {
		if chain[x] {
			return
		}
		chain[x] = true
		if p := byShort[byID[x].Replaces]; p != "" {
			walk(p)
		}
		for i := range fs {
			if fs[i].Replaces != "" && byShort[fs[i].Replaces] == x {
				walk(fs[i].ID)
			}
		}
	}
	walk(id)
	var out []Finding
	for _, f := range fs {
		if chain[f.ID] {
			out = append(out, f)
		}
	}
	for _, c := range recs {
		t := byID[c.Target]
		if c.Action == "" || c.Action == actReplace || t == nil || !chain[t.ID] || !valid(c, t) {
			continue
		}
		c.ID = idOf(c)
		st := Retracted
		switch c.Action {
		case actDismiss:
			st = Dismissed
		case actRestore:
			st = "restored"
		}
		out = append(out, Finding{Discovery: c, Status: st, Why: c.Reason})
	}
	slices.SortStableFunc(out, func(a, b Finding) int { return a.At.Compare(b.At) })
	return out
}
