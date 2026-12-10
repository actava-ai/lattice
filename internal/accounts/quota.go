package accounts

// How much of each account's allowance is used: one record per
// account in quota.json beside the registry, written by whoever reads one
// (a campaign's runner from its units' pods, `lattice accounts test`, the
// grid's accounts page) and read by `lattice accounts ls`, the grid and
// the MCP tool. It holds shares, times and lattice's words, never a secret.

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/actava-ai/lattice/internal/sysx"
)

// ThisMachine names the Claude login of this machine, which stands in the
// accounts' place while none is signed in; Machine is its kind.
const (
	ThisMachine = "this machine"
	Machine     = "machine"
)

// The windows lattice names itself; any other keeps the name its reader
// gave it.
const (
	FiveHour = "5-hour"
	Week     = "week"
)

// Rejected is the Status of a window whose tool refuses calls.
const Rejected = "rejected"

// Window is one allowance of an account: how much of it is used and when
// it starts afresh.
type Window struct {
	Name   string    `json:"name"`
	Used   float64   `json:"used"` // the share used, 0 to 1
	Resets time.Time `json:"resets,omitzero"`
	Status string    `json:"status,omitempty"` // as the tool said it: allowed, allowed_warning, rejected
	At     time.Time `json:"at,omitzero"`      // when it was read
}

// UsedUp says the window has nothing left: its tool refuses calls, or its
// share is 100% as a whole percentage, so nothing ever reads "100% used".
func (w Window) UsedUp() bool {
	return w.Status == Rejected || math.Round(max(w.Used, 0)*100) >= 100
}

// Passed says the window's reset time is behind now: what it held says
// nothing about the window that began then.
func (w Window) Passed(now time.Time) bool { return !w.Resets.IsZero() && !w.Resets.After(now) }

// Reading is what one call said of an account: its windows (none when
// the tool reported no quota), its plan when the tool names one, when it
// was read and from what ("a check", "a unit of campaign c1").
type Reading struct {
	Windows []Window  `json:"windows,omitempty"`
	Plan    string    `json:"plan,omitempty"`
	At      time.Time `json:"at,omitzero"`
	From    string    `json:"from,omitempty"`
}

// Quota is one account's record: its newest reading, and the last read
// that failed since, in the tool's words (through Said).
type Quota struct {
	Reading
	FailedAt time.Time `json:"failed_at,omitzero"`
	Failed   string    `json:"failed,omitempty"`
}

// Read says the account's quota was read at least once.
func (q *Quota) Read() bool { return q != nil && !q.At.IsZero() }

// Tightest is the window with the largest share used among those whose
// reset time is still ahead; false when there is none.
func (q *Quota) Tightest(now time.Time) (Window, bool) {
	var best Window
	found := false
	if q == nil {
		return best, false
	}
	for _, w := range q.Windows {
		if w.Passed(now) {
			continue
		}
		if !found || w.Level() > best.Level() {
			best, found = w, true
		}
	}
	return best, found
}

// Level is the window's used share from 0 to 1, for a bar or a
// comparison: a refused one is full whatever number came with it.
func (w Window) Level() float64 {
	if w.UsedUp() {
		return 1
	}
	return max(w.Used, 0)
}

// merge is q after reading r. A reading replaces an older one; a window
// the new reading does not name keeps its old value only while its own
// reset time is ahead of the new reading. A reading older than the record
// changes nothing.
func (q Quota) merge(r Reading) Quota {
	if r.At.Before(q.At) {
		return q
	}
	out := Quota{Reading: Reading{Plan: cmp.Or(r.Plan, q.Plan), At: r.At, From: r.From}}
	named := map[string]bool{}
	for _, w := range r.Windows {
		if w.At.IsZero() {
			w.At = r.At
		}
		named[w.Name] = true
		out.Windows = append(out.Windows, w)
	}
	for _, w := range q.Windows {
		if !named[w.Name] && w.Resets.After(r.At) {
			out.Windows = append(out.Windows, w)
		}
	}
	sortWindows(out.Windows)
	return out
}

// sortWindows orders ws shortest window first: 5-hour, week, then the
// rest by name.
func sortWindows(ws []Window) {
	rank := func(w Window) int {
		switch w.Name {
		case FiveHour:
			return 0
		case Week:
			return 1
		}
		return 2
	}
	slices.SortStableFunc(ws, func(a, b Window) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a.Name, b.Name))
	})
}

func quotaPath(home string) string { return filepath.Join(dir(home), "quota.json") }

// LoadQuota is every account's record, by name; none is not an error.
// Nor is a file that does not parse (cut short, edited by hand): it holds
// readings, which the next call makes again, so it counts as none, is
// logged once, and the next write replaces it. The accounts' state never
// waits on it.
func LoadQuota(home string) (map[string]Quota, error) {
	b, err := os.ReadFile(quotaPath(home))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]Quota{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("accounts: %w", err)
	}
	out := map[string]Quota{}
	if err := json.Unmarshal(b, &out); err != nil {
		quotaUnreadable(quotaPath(home), err)
		return map[string]Quota{}, nil
	}
	return out, nil
}

var quotaWarned sync.Once

// quotaUnreadable logs, once a process, that the quota file was left out.
func quotaUnreadable(path string, err error) {
	quotaWarned.Do(func() {
		slog.Warn("the accounts' quota file cannot be read: showing no readings until the next one replaces it", "component", "accounts", "file", path, "err", err)
	})
}

// updateQuota changes the records under quota.lock and writes them whole:
// campaigns, a check and the grid write at once, and none loses another's
// reading.
func updateQuota(home string, change func(map[string]Quota)) error {
	if err := os.MkdirAll(dir(home), 0o700); err != nil {
		return fmt.Errorf("accounts: %w", err)
	}
	lf, err := os.OpenFile(filepath.Join(dir(home), "quota.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("accounts: %w", err)
	}
	defer lf.Close()
	if err := sysx.Flock(lf, sysx.LockEx); err != nil {
		return fmt.Errorf("accounts: lock quota: %w", err)
	}
	defer sysx.Unlock(lf)
	all, err := LoadQuota(home)
	if err != nil {
		return err
	}
	change(all)
	b, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return fmt.Errorf("accounts: %w", err)
	}
	return writeFile(quotaPath(home), b)
}

// SaveReading keeps r as account name's reading (merge), and forgets a
// failed read before it.
func SaveReading(home, name string, r Reading) error {
	return updateQuota(home, func(all map[string]Quota) {
		all[name] = all[name].merge(r)
	})
}

// SaveReadFailure notes that a read of account name failed at, with what
// its tool said (through Said). The reading it had stays.
func SaveReadFailure(home, name, said string, at time.Time) error {
	return updateQuota(home, func(all map[string]Quota) {
		q := all[name]
		q.FailedAt, q.Failed = at, Said(said)
		all[name] = q
	})
}

// dropQuota forgets account name's record: it is removed, or signed in
// again, perhaps as another account.
func dropQuota(home, name string) error {
	all, err := LoadQuota(home)
	if err != nil {
		return err
	}
	if _, ok := all[name]; !ok {
		return nil
	}
	return updateQuota(home, func(all map[string]Quota) { delete(all, name) })
}
