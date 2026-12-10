// Package findings folds a scope's feed records into findings with a status:
// records are only appended, status is computed from them.
package findings

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// Statuses of a finding.
const (
	Open       = "open"
	Superseded = "superseded"
	Retracted  = "retracted"
	Dismissed  = "dismissed"
)

// Kinds of a finding. An empty Discovery.Kind means KindResult.
const (
	KindResult  = "result"
	KindBlocker = "blocker"
)

// Change actions.
const (
	actRetract = "retract"
	actReplace = "replace"
	actDismiss = "dismiss"
	actRestore = "restore"
)

// latticeAgent is the agent name of records the laptop writes (dismiss).
const latticeAgent = "lattice"

// Unit is what the campaign's state knows of a unit: its latest attempt
// started, and whether its state is done.
type Unit struct {
	Latest int
	Done   bool
}

// Finding is a record that carries a headline, with its computed status.
// ID is always set (from the record, else its feed file name): the full id,
// which stays internal. Short is the id people and agents see (ShortIDs);
// Replaces and ReplacedBy are short ids too. A change record that History
// returns has no Short.
type Finding struct {
	pool.Discovery
	Short      string
	Status     string
	Why        string
	By         string
	Changed    time.Time
	Replaces   string
	ReplacedBy string
}

// Attempt is the attempt number a record's agent name carries
// (<campaign>-<unit>-<attempt>), or 0 when it does not.
func Attempt(d pool.Discovery) int {
	if d.Campaign == "" || d.Unit == "" {
		return 0
	}
	rest, ok := strings.CutPrefix(d.Agent, d.Campaign+"-"+d.Unit+"-")
	if !ok {
		return 0
	}
	n, err := strconv.Atoi(rest)
	if err != nil || n < 1 {
		return 0
	}
	return n
}

func idOf(d pool.Discovery) string {
	if d.ID != "" {
		return d.ID
	}
	return strings.TrimSuffix(pool.FeedName(d.Agent, d.At), ".json")
}

// Fold computes every finding's status from the records alone. Open findings
// come first (high importance, then newest), then the rest newest first.
// Change records are not findings; a replace record is both.
func Fold(recs []pool.Discovery, units map[string]Unit) []Finding {
	byID := map[string]*Finding{}
	short := ShortIDs(recs)
	var out []*Finding
	for _, d := range recs {
		if isChange(d) {
			continue
		}
		d.ID = idOf(d)
		f := &Finding{Discovery: d, Short: short[d.ID], Status: Open}
		byID[d.ID] = f
		out = append(out, f)
	}
	applyChanges(recs, byID, short)
	for _, f := range out {
		if f.Status == Open && f.Changed.IsZero() {
			supersedeByAttempt(f, units)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return before(out[i], out[j]) })
	res := make([]Finding, len(out))
	for i, f := range out {
		res[i] = *f
	}
	return res
}

// restored is the findings whose latest dismiss or restore is a restore:
// every dismiss of theirs is void, and the other changes decide.
func restored(recs []pool.Discovery, byID map[string]*Finding) map[string]bool {
	latest := map[string]pool.Discovery{}
	for _, c := range recs {
		t, ok := byID[c.Target]
		if (c.Action != actDismiss && c.Action != actRestore) || !ok || !valid(c, t) {
			continue
		}
		if p, seen := latest[c.Target]; !seen || !c.At.Before(p.At) {
			latest[c.Target] = c
		}
	}
	out := map[string]bool{}
	for id, c := range latest {
		out[id] = c.Action == actRestore
	}
	return out
}

// applyChanges lets the latest valid change record decide each finding.
func applyChanges(recs []pool.Discovery, byID map[string]*Finding, short map[string]string) {
	undone := restored(recs, byID)
	for _, c := range recs {
		t, ok := byID[c.Target]
		if c.Action == "" || c.Action == actRestore || !ok || !valid(c, t) {
			continue
		}
		if c.Action == actDismiss && undone[t.ID] {
			continue
		}
		cid := idOf(c)
		if c.Action == actReplace {
			byID[cid].Replaces = short[t.ID]
		}
		if !t.Changed.IsZero() && c.At.Before(t.Changed) {
			continue
		}
		t.Changed, t.By = c.At, c.Agent
		switch c.Action {
		case actRetract:
			t.Status, t.Why, t.ReplacedBy = Retracted, c.Reason, ""
		case actDismiss:
			t.Status, t.Why, t.ReplacedBy = Dismissed, c.Reason, ""
		case actReplace:
			t.Status, t.Why, t.ReplacedBy = Superseded, "replaced by "+short[cid], short[cid]
		}
	}
}

// valid says whether a change record may act on its target: only the unit
// (a pool's: the agent) that wrote a finding changes it, and only the laptop
// dismisses and restores.
func valid(c pool.Discovery, t *Finding) bool {
	switch c.Action {
	case actRetract, actReplace:
		return who(c) != "" && who(c) == t.Who()
	case actDismiss, actRestore:
		return c.Agent == latticeAgent
	}
	return false
}

// supersedeByAttempt supersedes a result once a later attempt of its unit has
// started, and a blocker once the attempt that filed it, or a later one, has
// ended done: the unit got past it.
func supersedeByAttempt(f *Finding, units map[string]Unit) {
	n := Attempt(f.Discovery)
	u, ok := units[f.Unit]
	if n == 0 || !ok {
		return
	}
	if f.Kind == KindBlocker {
		if u.Done && u.Latest >= n {
			f.Status, f.Why = Superseded, "its unit ended done"
		}
		return
	}
	if u.Latest > n {
		f.Status, f.Why = Superseded, fmt.Sprintf("superseded by attempt %d", u.Latest)
	}
}

func before(a, b *Finding) bool {
	ao, bo := a.Status == Open, b.Status == Open
	if ao != bo {
		return ao
	}
	if ao && (a.Importance == pool.High) != (b.Importance == pool.High) {
		return a.Importance == pool.High
	}
	return a.At.After(b.At)
}

// ID is the id of a record: its file name minus ".json".
func ID(d pool.Discovery) string { return idOf(d) }
