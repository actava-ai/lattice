package lattice

import (
	"path/filepath"
	"sync"
	"time"

	"github.com/actava-ai/lattice/internal/board"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/spend"
	"github.com/actava-ai/lattice/internal/usage"
)

// The day ledger: the badge writer (the watcher while
// it is live, else the overview) reads every agent's spend at most
// once per RecycleEvery and adds the growth to the ledger that `lattice spend
// --today` shows. Reads go through the shared spend cache, so an unchanged
// session file costs one stat.
var usageTick struct {
	sync.Mutex
	last time.Time
	busy bool
}

// UsagePath is the day ledger.
func (f *Lattice) UsagePath() string { return filepath.Join(f.Home, "usage.json") }

// UsageConfig is the live [usage] config; a bad section logs and falls
// back to the defaults.
func (f *Lattice) UsageConfig() usage.Config {
	c, err := usage.Parse(f.livePrefs().UsageSection())
	if err != nil {
		logx.For("usage").Warn("config.toml; using the defaults", "err", err)
		return usage.DefaultConfig()
	}
	return c
}

// syncUsage starts a usage pass off the poll, at most once per
// RecycleEvery and never two at once.
func (f *Lattice) syncUsage(now time.Time) {
	usageTick.Lock()
	if usageTick.busy || now.Sub(usageTick.last) < RecycleEvery {
		usageTick.Unlock()
		return
	}
	usageTick.busy, usageTick.last = true, now
	usageTick.Unlock()
	go func() {
		defer func() {
			if r := recover(); r != nil {
				logx.For("usage").Error("usage pass panicked", "panic", r)
			}
			usageTick.Lock()
			usageTick.busy = false
			usageTick.Unlock()
		}()
		f.ObserveUsage(now, f.UsageConfig())
	}()
}

// ObserveUsage reads the spend of every agent on the board and of those
// closed today, adds what grew to the ledger, saves it and returns it.
func (f *Lattice) ObserveUsage(now time.Time, c usage.Config) *usage.Ledger {
	path := f.UsagePath()
	l := usage.Load(path)
	b := f.Store.Load()
	today := usage.Day(now)
	see := func(a *board.Agent) {
		key, kind := f.usageKey(a)
		if key == "" {
			return
		}
		sp, ok := f.SpendOf(a)
		if !ok {
			return
		}
		l.Observe(now, key, a.Profile, kind, sp, usage.Day(a.Created.In(now.Location())) == today, c)
	}
	for _, a := range b.Agents {
		see(a)
	}
	for _, cl := range b.ClosedRecords() {
		if usage.Day(cl.At.In(now.Location())) == today {
			a := cl.Agent
			see(&a)
		}
	}
	l.Prune(now)
	if err := l.Save(path); err != nil {
		logx.For("usage").Warn("save ledger", "err", err)
	}
	return l
}

// usageKey names an agent's session in the ledger, "" when it has none
// lattice can read.
func (f *Lattice) usageKey(a *board.Agent) (string, spend.Kind) {
	if _, k := spend.Source(f.Profiles[a.Profile], a.SessionID); k != "" {
		return a.Profile + "/" + a.SessionID, k
	}
	if a.ACP() {
		return a.Profile + "/acp/" + a.Name, spend.ACP
	}
	return "", ""
}
