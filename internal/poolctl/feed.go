package poolctl

import (
	"context"
	"io"
	"slices"
	"strings"
	"sync"

	"github.com/actava-ai/lattice/internal/pool"
)

// maxKnownBytes caps the id list sent to the hub; past it a full read
// replaces the cache (about 400,000 records).
var maxKnownBytes = 16 << 20 // a var so a test can lower it

// usageMarker is in the usage text a binary without --known prints.
const usageMarker = "usage (inside a pool sandbox"

// feedAll asks for "the newest N" with N this large: every binary accepts
// it, where an older hub binary rejects N = 0.
const feedAll = "1073741824"

// feedCache keeps the records a Ctl has read, per scope. Records are
// immutable and never deleted, so a cached record never goes stale, and
// sending the cached ids lets the hub return exactly the others, whatever
// order they arrived in.
type feedCache struct {
	mu      sync.Mutex // held across the hub read: one read at a time per Ctl
	byID    map[string]map[string]pool.Discovery
	noKnown bool // the hub's binary rejected --known: always read in full
}

// all is every record of scope, newest first (a copy the caller may keep).
func (fc *feedCache) all(ctx context.Context, c *Ctl, scope string) ([]pool.Discovery, error) {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	have := fc.byID[scope]
	full := []string{c.hubBin, "pod", "feed", scope, feedAll}
	var ds []pool.Discovery
	var err error
	incremental := false
	if len(have) > 0 && !fc.noKnown {
		ids := make([]string, 0, len(have))
		size := 0
		for id := range have {
			ids = append(ids, id)
			size += len(id) + 1
		}
		if size <= maxKnownBytes {
			slices.Sort(ids)
			ds, err = c.readFeed(ctx, strings.NewReader(strings.Join(ids, "\n")+"\n"), append(slices.Clone(full), "--known", "-")...)
			incremental = err == nil
			if knownErr := err; knownErr != nil {
				// Read in full this time. Stop sending --known only when the hub's
				// binary is too old to know it (it answers with the usage text), not
				// on a transient error.
				if ds, err = c.readFeed(ctx, nil, full...); err == nil {
					fc.noKnown = strings.Contains(knownErr.Error(), usageMarker)
				}
			}
		} else {
			ds, err = c.readFeed(ctx, nil, full...)
		}
	} else {
		ds, err = c.readFeed(ctx, nil, full...)
	}
	if err != nil {
		return nil, err
	}
	if !incremental {
		have = map[string]pool.Discovery{} // a full read refills the cache
	}
	for _, d := range ds {
		have[d.ID] = d
	}
	if fc.byID == nil {
		fc.byID = map[string]map[string]pool.Discovery{}
	}
	fc.byID[scope] = have
	return sortedNewestFirst(have), nil
}

func (c *Ctl) readFeed(ctx context.Context, stdin io.Reader, argv ...string) ([]pool.Discovery, error) {
	out, err := c.hubExecIn(ctx, stdin, argv...)
	if err != nil {
		return nil, err
	}
	return parseFeed(out)
}

func sortedNewestFirst(m map[string]pool.Discovery) []pool.Discovery {
	out := make([]pool.Discovery, 0, len(m))
	for _, d := range m {
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b pool.Discovery) int { return strings.Compare(b.ID, a.ID) })
	return out
}
