package pod

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/pool"
)

// flush writes this pod's file when something changed and MinWrite has
// passed, or when the heartbeat is due, or always when force is set; then
// it commits the volume.
func (p *Pod) flush(force bool) {
	now := p.Now()
	due := p.dirty && now.Sub(p.written) >= p.MinWrite
	if !force && !due && now.Sub(p.written) < p.Beat {
		return
	}
	p.seq++
	f := pool.PodFile{Seq: p.seq, Box: p.Spec.Sandbox, Pool: p.Spec.Pool, Updated: now, Slots: p.Spec.Slots, Mem: p.mem, Agents: make([]pool.Status, len(p.agents))}
	for i, tr := range p.agents {
		tr.st.Updated = now
		f.Agents[i] = tr.st
	}
	path := filepath.Join(p.Root, relRoot(pool.PodPaths(p.Spec.Sandbox)[p.seq%2]))
	if err := writeInPlace(path, f); err != nil {
		p.Log.Warn("write pod status", "err", err)
		return
	}
	if err := commitIf(p.Spec.Traits(), p.Root); err != nil {
		p.Log.Warn("commit volume", "err", err)
	}
	p.written, p.dirty = now, false
}

// readSpend takes the agent's spend so far from its spend file, which
// `lattice pod meter` keeps.
func (p *Pod) readSpend(tr *tracked) {
	b, err := os.ReadFile(filepath.Join(p.Local, "spend", tr.spec.Name))
	if err != nil {
		return // no spend file: the agent reports none
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64); err == nil && v != tr.st.SpendUSD {
		tr.st.SpendUSD, p.dirty = v, true
	}
}

// readQuota takes the newest reading of the agent's account's quota from
// the file `lattice pod meter` keeps beside its spend.
func (p *Pod) readQuota(tr *tracked) {
	b, err := os.ReadFile(QuotaFile(filepath.Join(p.Local, "spend", tr.spec.Name)))
	if err != nil {
		return // no quota file: the agent's tool reported none
	}
	var r accounts.Reading
	if json.Unmarshal(b, &r) != nil || r.At.IsZero() {
		return // half-written or not a reading: the next tick reads it again
	}
	if tr.st.Quota == nil || r.At.After(tr.st.Quota.At) {
		tr.st.Quota, p.dirty = &r, true
	}
}

// Assignment is one file in a worker pod's inbox.
type Assignment struct {
	Start []pool.Agent `json:"start"`
}

// Enqueue puts agents in a pod's inbox under local; the running pod starts
// them on its next tick. It is what `lattice pod start` does.
func Enqueue(local string, agents []pool.Agent, now time.Time) error {
	path := filepath.Join(local, "inbox", fmt.Sprintf("%019d.json", now.UnixNano()))
	return writeJSON(path, Assignment{Start: agents}, true) // local disk
}

func (p *Pod) drainInbox(ctx context.Context) {
	dir := filepath.Join(p.Local, "inbox")
	ents, err := os.ReadDir(dir)
	if err != nil {
		return // no inbox: nothing assigned
	}
	for _, e := range ents {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		b, err := os.ReadFile(path)
		var as Assignment
		if err == nil {
			err = json.Unmarshal(b, &as)
		}
		if err != nil {
			p.Log.Warn("bad assignment", "file", e.Name(), "err", err)
			continue
		}
		p.relayBeforeStart(ctx, as.Start) // a relay pod's units find what the laptop and other pods wrote
		for _, a := range as.Start {
			p.start(ctx, a)
		}
		if err := os.Remove(path); err != nil {
			p.Log.Warn("remove assignment", "file", e.Name(), "err", err)
		}
	}
}

// deliverAll pastes waiting mail into this pod's live agents, oldest
// first, and removes each file delivered. A message that does not parse
// is left in place and logged, never dropped silently.
func (p *Pod) deliverAll(ctx context.Context) {
	ents, err := os.ReadDir(filepath.Join(p.Root, "mail"))
	if err != nil {
		return // no mail dir yet: nobody has written
	}
	for _, e := range ents {
		tr, ok := p.byName[e.Name()]
		if !ok || tr.st.Finished() {
			continue
		}
		p.deliver(ctx, tr)
	}
}

func (p *Pod) deliver(ctx context.Context, tr *tracked) {
	dir := filepath.Join(p.Root, relRoot(pool.MailDir(tr.spec.Name)))
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	names := make([]string, 0, len(ents))
	for _, e := range ents {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	for _, n := range names {
		path := filepath.Join(dir, n)
		var m pool.Msg
		b, err := os.ReadFile(path)
		if err == nil {
			err = json.Unmarshal(b, &m)
		}
		if err != nil {
			p.Log.Warn("bad mail", "agent", tr.spec.Name, "file", n, "err", err)
			continue
		}
		if err := p.Tmux.Paste(ctx, tr.spec.Name, fmt.Sprintf("[mail from %s] %s", m.From, m.Text)); err != nil {
			p.Log.Warn("deliver mail", "agent", tr.spec.Name, "err", err)
			return // keep it for the next tick
		}
		if err := os.Remove(path); err != nil {
			p.Log.Warn("remove delivered mail", "file", n, "err", err)
		}
		p.dirty = true
	}
}

// Send writes one message to agent to under root and commits the volume.
// Anyone in a pool sandbox can call it: `lattice pod mail <to> <text>`.
// What the volume allows comes from $LATTICE_POOL_VOLUME (envTraits).
func Send(root, from, to, text string, now time.Time) (string, error) {
	if !pool.ValidName(to) {
		return "", fmt.Errorf("mail: bad agent name %q", to)
	}
	vol := envTraits()
	path := filepath.Join(root, relRoot(pool.MailDir(to)), pool.MsgName(from, now))
	if err := writeJSON(path, pool.Msg{From: from, To: to, Text: text, At: now}, vol.Rename); err != nil {
		return "", err
	}
	if vol.Chmod {
		_ = os.Chmod(filepath.Dir(path), 0o1777) // fails only when another user made the inbox, who opened it already
	}
	return path, commitIf(vol, root)
}

// Discover records one finding in the feed of its campaign (or its pool,
// outside a campaign) and commits the volume: `lattice pod discover`.
func Discover(root string, d pool.Discovery) (string, error) {
	withdraws := d.Action == "retract" || d.Action == "dismiss" || d.Action == "restore"
	if !withdraws && strings.TrimSpace(d.Headline) == "" { // a retract, dismiss or restore carries Target and Reason instead
		return "", errors.New("discover: empty headline")
	}
	if d.Importance != pool.High {
		d.Importance = "normal"
	}
	scope := d.Campaign
	if scope == "" {
		scope = d.Pool
	}
	if !pool.ValidName(scope) {
		return "", fmt.Errorf("discover: no campaign or pool to file it under (%q)", scope)
	}
	vol := envTraits()
	path := filepath.Join(root, relRoot(pool.FeedDir(scope)), pool.FeedName(d.Agent, d.At))
	if err := writeJSON(path, d, vol.Rename); err != nil {
		return "", err
	}
	if vol.Chmod {
		_ = os.Chmod(filepath.Dir(path), 0o1777) // as for mail: the first writer opens the dir to the others
	}
	return path, commitIf(vol, root)
}

// Record returns the record with the given id (its file name minus ".json")
// from scope's feed: os.ErrNotExist (wrapped) when there is none.
func Record(root, scope, id string) (pool.Discovery, error) {
	var d pool.Discovery
	if !pool.ValidName(scope) || id == "" || id != filepath.Base(id) {
		return d, fmt.Errorf("record %q: %w", id, os.ErrNotExist)
	}
	b, err := os.ReadFile(filepath.Join(root, relRoot(pool.FeedDir(scope)), id+".json"))
	if err != nil {
		return d, fmt.Errorf("record %s: %w", id, err)
	}
	if err := json.Unmarshal(b, &d); err != nil {
		return d, fmt.Errorf("record %s: %w", id, err)
	}
	d.ID = id
	return d, nil
}

// Feed returns scope's discoveries, newest first: at most limit, or every
// record when limit <= 0. Each carries its file name (minus ".json") as ID.
func Feed(root, scope string, limit int) ([]pool.Discovery, error) {
	return FeedUnknown(root, scope, limit, nil)
}

// FeedUnknown is Feed without the records whose id is in known. It is exact
// whatever order records arrived in: it filters by id, not by position.
// Files are read GatherParallel at a time (a cold read takes about 220 ms),
// a batch at a time from the newest, so a limit stops reading early.
func FeedUnknown(root, scope string, limit int, known map[string]bool) ([]pool.Discovery, error) {
	return readFeed(root, scope, limit, func(id string) bool { return !known[id] })
}

// FeedWhere is every record of scope whose id (its file name minus ".json")
// keep accepts, newest first. The directory is listed once and only the
// accepted files are read, so a caller that wants its own unit's records does
// not pay for every unit's (cold volume reads cost about 220 ms a file).
func FeedWhere(root, scope string, keep func(id string) bool) ([]pool.Discovery, error) {
	return readFeed(root, scope, 0, keep)
}

// AgentOfID is the agent part of a record id (`%019d-<agent>`), or "".
func AgentOfID(id string) string {
	if len(id) <= 20 || id[19] != '-' {
		return ""
	}
	return id[20:]
}

func readFeed(root, scope string, limit int, keep func(id string) bool) ([]pool.Discovery, error) {
	dir := filepath.Join(root, relRoot(pool.FeedDir(scope)))
	ents, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []pool.Discovery{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("feed: %w", err)
	}
	var names []string // newest first
	for _, e := range slices.Backward(ents) {
		// Only record files: a sibling's half-published `<id>.json.tmp` is not one.
		if id, ok := strings.CutSuffix(e.Name(), ".json"); ok && !e.IsDir() && keep(id) {
			names = append(names, e.Name())
		}
	}
	out := []pool.Discovery{}
	for len(names) > 0 && (limit <= 0 || len(out) < limit) {
		batch := names[:min(len(names), GatherParallel)]
		names = names[len(batch):]
		for _, d := range readFeedBatch(dir, batch) {
			if limit > 0 && len(out) >= limit {
				break
			}
			out = append(out, d)
		}
	}
	return out, nil
}

// readFeedBatch reads and parses files in parallel, returning the parsable
// ones in the order of names.
func readFeedBatch(dir string, names []string) []pool.Discovery {
	got := make([]pool.Discovery, len(names))
	ok := make([]bool, len(names))
	var wg sync.WaitGroup
	for i, n := range names {
		wg.Go(func() {
			var d pool.Discovery
			if b, err := os.ReadFile(filepath.Join(dir, n)); err == nil && json.Unmarshal(b, &d) == nil {
				d.ID = strings.TrimSuffix(n, ".json")
				got[i], ok[i] = d, true
			}
		})
	}
	wg.Wait()
	out := make([]pool.Discovery, 0, len(names))
	for i := range got {
		if ok[i] {
			out = append(out, got[i])
		}
	}
	return out
}

// IndexReply is what `lattice pod index` prints: every pod that has written
// its file, and every agent in them.
type IndexReply struct {
	Pods   []PodInfo     `json:"pods"`
	Agents []pool.Status `json:"agents"`
}

// PodInfo is one pod's header.
type PodInfo struct {
	Box     string    `json:"box"`
	Updated time.Time `json:"updated"`
	Slots   int       `json:"slots,omitempty"`
	Mem     pool.Mem  `json:"mem,omitzero"`
}

// Index reads every pod file under root: what the hub returns to the
// laptop in one exec, however many agents there are.
func Index(root string) (IndexReply, error) {
	r := IndexReply{Pods: []PodInfo{}, Agents: []pool.Status{}}
	dir := filepath.Join(root, "pods")
	ents, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return r, fmt.Errorf("index: %w", err)
	}
	var names []string
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	// Read GatherParallel at a time: a cold small file on a bucket volume
	// takes about 60 ms one by one, so 100 pods' files took 6 s in turn.
	files := make([]pool.PodFile, len(names))
	eachParallel(len(names), GatherParallel, func(i int) {
		var f pool.PodFile
		b, err := os.ReadFile(filepath.Join(dir, names[i]))
		if err != nil || json.Unmarshal(b, &f) != nil {
			return // torn or half-written: the pod's other file has it
		}
		files[i] = f
	})
	newest := map[string]pool.PodFile{}
	for _, f := range files {
		if f.Box == "" {
			continue
		}
		if old, ok := newest[f.Box]; !ok || f.Seq > old.Seq {
			newest[f.Box] = f
		}
	}
	for _, box := range slices.Sorted(maps.Keys(newest)) {
		f := newest[box]
		r.Pods = append(r.Pods, PodInfo{Box: f.Box, Updated: f.Updated, Slots: f.Slots, Mem: f.Mem})
		r.Agents = append(r.Agents, f.Agents...)
	}
	return r, nil
}

// Pending lists the agents that have unread mail under root, so the laptop
// knows which sandboxes to reload (a sandbox does not see another's
// writes until its volume is reloaded).
func Pending(root string) ([]string, error) {
	ents, err := os.ReadDir(filepath.Join(root, "mail"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("pending mail: %w", err)
	}
	var dirs []string
	for _, e := range ents {
		if e.IsDir() {
			dirs = append(dirs, e.Name())
		}
	}
	has := make([]bool, len(dirs))
	eachParallel(len(dirs), GatherParallel, func(i int) {
		msgs, _ := os.ReadDir(filepath.Join(root, "mail", dirs[i])) // unreadable inbox: nothing to reload for
		has[i] = slices.ContainsFunc(msgs, func(m os.DirEntry) bool { return strings.HasSuffix(m.Name(), ".json") })
	})
	var out []string
	for i, d := range dirs {
		if has[i] {
			out = append(out, d)
		}
	}
	return out, nil
}

// commit makes this sandbox's writes visible to the others: an fsync of
// the volume's root commits a Modal Volume v2 at once (measured 0.4 s;
// without it the volume commits on its own within about 5 s).
func commit(root string) error {
	f, err := os.Open(root)
	if err != nil {
		return fmt.Errorf("open volume root: %w", err)
	}
	defer f.Close()
	if err := f.Sync(); err != nil {
		return fmt.Errorf("sync volume root: %w", err)
	}
	return nil
}

// writeInPlace overwrites path with v, no rename: a pod's two alternating
// files make a torn write harmless.
func writeInPlace(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("make dir for %s: %w", path, err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// writeJSON writes v to path through a temporary file and a rename, so a
// reader never sees half a record. Without rename (a bucket volume, which
// refuses it) it is written straight to path: each record is a new file,
// and a bucket publishes a file whole when it is closed.
// renameFile is os.Rename; a test swaps it for one a bucket would give.
var renameFile = os.Rename

func writeJSON(path string, v any, rename bool) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("make dir for %s: %w", path, err)
	}
	if !rename {
		if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
			return fmt.Errorf("write %s: %w", path, err)
		}
		return nil
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", tmp, err)
	}
	if err := renameFile(tmp, path); err != nil {
		// A volume that cannot rename (a bucket) refuses it even when the
		// caller did not know: a command run by hand has no
		// LATTICE_POOL_VOLUME. Each of these files is new, so write it whole
		// under its final name, as the no-rename path does.
		_ = os.Remove(tmp) // best effort: the final write below is what counts
		if werr := os.WriteFile(path, append(b, '\n'), 0o644); werr != nil {
			return fmt.Errorf("rename %s: %w; then write it in place: %w", tmp, err, werr)
		}
	}
	return nil
}

// eachParallel runs f(0..n-1) with at most k running at once.
func eachParallel(n, k int, f func(i int)) {
	sem := make(chan struct{}, max(k, 1))
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			f(i)
		}()
	}
	wg.Wait()
}
