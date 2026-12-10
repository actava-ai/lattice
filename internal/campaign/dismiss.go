package campaign

// Dismiss takes a finding off a running campaign's board: one
// verb for a finding judged wrong and for a blocker that has been fixed.
// Restore (restore.go) puts one back.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/findings"
	"github.com/actava-ai/lattice/internal/pod"
	"github.com/actava-ai/lattice/internal/pool"
)

// Dismiss writes a record of agent lattice that dismisses finding ref (a
// short or a full id) of campaign id, into the campaign's local box, whence
// the runner's next sync carries it to the volume. Only a running campaign
// (paused is still running: Summarize says "running" and Paused) has agents
// to reach; an ended one is the user's own data, and the refusal says where
// it is. feed reads the campaign's records, to resolve ref and to tell an
// unknown id from a change record. The text returned says when agents will
// see it.
func Dismiss(ctx context.Context, home, id, ref, reason string, feed func(context.Context) ([]pool.Discovery, error), now time.Time) (string, error) {
	reason = strings.TrimSpace(reason)
	if ref == "" || reason == "" {
		return "", errors.New("dismiss: a finding id and a reason are required")
	}
	c, err := openChange(ctx, home, id, ref, "dismiss", feed)
	if err != nil {
		return "", err
	}
	// The dashboard lists a repeat (same unit, same headline) once, so a
	// dismiss takes every open copy: none hidden steps into its place.
	rep := repeats(c.ds, c.st, c.target, c.full, findings.Open)
	for i, tid := range append([]string{c.full}, rep...) {
		if err := c.write("dismiss", tid, reason, now.Add(time.Duration(i))); err != nil { // a distinct file name each
			return "", err
		}
	}
	return c.reply("dismissed", len(rep), "it leaves the board within a minute"), nil
}

// change is a campaign's finding about to be changed by a record of agent
// lattice: the running campaign, the finding's records and its ids.
type change struct {
	home, id, root string
	spec           Spec
	st             *State
	ds             []pool.Discovery
	full, short    string
	target         pool.Discovery
}

// openChange checks that campaign id is running and resolves ref against
// its records; verb prefixes the errors.
func openChange(ctx context.Context, home, id, ref, verb string, feed func(context.Context) ([]pool.Discovery, error)) (change, error) {
	spec, st, err := Current(home, id)
	if err != nil {
		return change{}, err
	}
	if Summarize(spec, st).State != "running" {
		return change{}, fmt.Errorf("campaign %s has ended; its data is in %s/", id, tilde(Dir(home, id)))
	}
	c := change{home: home, id: id, root: LocalRoot(home, id), spec: spec, st: st}
	if c.target, c.ds, c.full, err = findRecord(ctx, c.root, id, ref, verb, feed); err != nil {
		return change{}, err
	}
	if c.target.Action != "" && c.target.Action != "replace" {
		return change{}, fmt.Errorf("%s: %s is a change record, not a finding", verb, ref)
	}
	c.short = findings.ShortIDs(c.ds)[c.full]
	return c, nil
}

// write appends one change record of agent lattice aimed at target.
func (c change) write(action, target, reason string, at time.Time) error {
	d := pool.Discovery{Agent: "lattice", Campaign: c.id, Pool: c.spec.Pool, Action: action, Target: target, Reason: reason, At: at.UTC()}
	_, err := pod.Discover(c.root, d)
	return err
}

// reply says what was done to the finding (and to repeats of it) and when
// agents see it, or, with no runner, that they see it once the campaign
// resumes.
func (c change) reply(done string, repeats int, when string) string {
	what := done + " " + c.short
	if repeats > 0 {
		what += fmt.Sprintf(" (and %d repeats)", repeats)
	}
	if Unattended(c.home, c.id, c.st) { // the record waits in the box; a runner publishes it once it resumes
		return fmt.Sprintf("%s; no runner drives campaign %s, so its agents see it once it resumes (lattice campaign resume %s)", what, c.id, c.id)
	}
	return what + "; " + when
}

// repeats is the ids of the other findings in status that say what target
// says: the same unit (or agent) and headline.
func repeats(ds []pool.Discovery, st *State, target pool.Discovery, targetID, status string) []string {
	var ids []string
	for _, f := range findings.Fold(ds, FoldUnits(st)) {
		if f.Status == status && f.ID != targetID && f.Headline == target.Headline && f.Who() == (findings.Finding{Discovery: target}).Who() {
			ids = append(ids, f.ID)
		}
	}
	return ids
}

// findRecord is the record ref (a short or a full id) names, with its full
// id and the records it was found among: the campaign's feed with the
// laptop's own box added, since a dismiss or restore written here waits in
// the box for the runner's next sync, and a local unit's record may not be on
// the volume yet. A short id is tried on the feed alone first, so it means
// what the dashboard, which shows the feed, showed.
func findRecord(ctx context.Context, root, id, ref, verb string, feed func(context.Context) ([]pool.Discovery, error)) (pool.Discovery, []pool.Discovery, string, error) {
	hub, err := feed(ctx)
	if err != nil {
		return pool.Discovery{}, nil, "", fmt.Errorf("%s: read the findings: %w", verb, err)
	}
	ds := hub
	if own, ferr := pod.Feed(root, id, 0); ferr == nil {
		ds = withNew(hub, own)
	}
	full, err := findings.Resolve(hub, ref)
	if err != nil {
		full, err = findings.Resolve(ds, ref)
	}
	if err != nil {
		return pool.Discovery{}, ds, "", fmt.Errorf("%s: %w", verb, err)
	}
	for _, d := range ds {
		if findings.ID(d) == full {
			return d, ds, full, nil
		}
	}
	return pool.Discovery{}, ds, "", fmt.Errorf("%s: no finding %s", verb, ref)
}

// withNew is ds and the records of more that ds lacks, by id.
func withNew(ds, more []pool.Discovery) []pool.Discovery {
	have := make(map[string]bool, len(ds))
	for _, d := range ds {
		have[findings.ID(d)] = true
	}
	out := slices.Clone(ds)
	for _, d := range more {
		if !have[findings.ID(d)] {
			out = append(out, d)
		}
	}
	return out
}

// tilde writes a path under the user's home as ~/...
func tilde(path string) string {
	if h, err := os.UserHomeDir(); err == nil && strings.HasPrefix(path, h+"/") {
		return "~" + strings.TrimPrefix(path, h)
	}
	return path
}
