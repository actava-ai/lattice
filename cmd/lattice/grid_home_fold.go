package main

import (
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/findings"
	"github.com/actava-ai/lattice/internal/pool"
)

// homeFold is one campaign's log folded, with what the home reads beside
// it, kept until its log, its kept feed or its results change:
// the report comes home after the log's last line. With e on,
// hundreds of campaigns are on the home, and a refresh re-reads only the
// logs that changed since the last.
type homeFold struct {
	logMod  time.Time
	logSize int64
	feedMod time.Time
	resMod  time.Time // the newer of the results dir and its REPORT.md
	spec    campaign.Spec
	st      *campaign.State
	started time.Time // its log's first event
	// findings is how many open findings an ended campaign kept, -1 for
	// one that runs (its findings are on its hub); finding the newest
	// flagged one, else the newest; headline its report's.
	findings          int
	finding, headline string
}

// foldCache holds each campaign's last fold, by id.
type foldCache struct {
	mu    sync.Mutex
	folds map[string]homeFold
	reads int // folds read from disk, for the tests
}

// fold is campaign id's fold: the cached one while its log and feed are
// as they were, else read again. ok is false when it cannot be read.
func (fc *foldCache) fold(home, id string) (homeFold, bool) {
	dir := campaign.Dir(home, id)
	var key homeFold
	if fi, err := os.Stat(filepath.Join(dir, "state.jsonl")); err == nil {
		key.logMod, key.logSize = fi.ModTime(), fi.Size()
	}
	if fi, err := os.Stat(filepath.Join(dir, campaign.FeedFile)); err == nil {
		key.feedMod = fi.ModTime()
	}
	res := campaign.ResultsDir(home, id)
	for _, p := range []string{res, filepath.Join(res, campaign.ReportFile)} {
		if fi, err := os.Stat(p); err == nil && fi.ModTime().After(key.resMod) {
			key.resMod = fi.ModTime()
		}
	}
	fc.mu.Lock()
	old, hit := fc.folds[id]
	fc.mu.Unlock()
	if hit && old.logMod.Equal(key.logMod) && old.logSize == key.logSize && old.feedMod.Equal(key.feedMod) && old.resMod.Equal(key.resMod) {
		return old, true
	}
	f, ok := readFold(home, id, key)
	if !ok {
		return homeFold{}, false
	}
	fc.mu.Lock()
	if fc.folds == nil {
		fc.folds = map[string]homeFold{}
	}
	fc.folds[id] = f
	fc.reads++
	fc.mu.Unlock()
	return f, true
}

// readFold reads campaign id's spec and log, and for an ended one its kept
// findings and its report's headline.
func readFold(home, id string, f homeFold) (homeFold, bool) {
	spec, log, err := campaign.Load(home, id)
	if err != nil {
		return f, false
	}
	evs, err := log.Read()
	if err != nil {
		return f, false
	}
	f.spec, f.st, f.findings = spec, campaign.Replay(spec, evs), -1
	if len(evs) > 0 {
		f.started = evs[0].At
	}
	if campaign.Finished(f.st) {
		f.findings, f.finding = keptFindings(f.st, campaign.KeptFeed(home, id))
		f.headline = campaign.Headline(campaign.ResultsDir(home, id))
	}
	return f, true
}

// keptFindings counts an ended campaign's open findings and picks the one
// its record shows: the newest flagged high, else the newest.
func keptFindings(st *campaign.State, feed []pool.Discovery) (int, string) {
	n, best := 0, findings.Finding{}
	for _, f := range campaign.FoldFeed(st, feed) {
		if f.Status != findings.Open {
			continue
		}
		n++
		high, bestHigh := f.Importance == pool.High, best.Importance == pool.High
		if best.Headline == "" || high && !bestHigh || high == bestHigh && f.At.After(best.At) {
			best = f
		}
	}
	return n, best.Headline
}
