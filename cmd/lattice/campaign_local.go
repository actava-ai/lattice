package main

// The laptop's box: a campaign's units also run here, as plain
// claude -p processes under the user's own login, supervised by the same
// pod code a sandbox runs, in this process. Its root stands in for the
// volume; each unit that ends here is uploaded to the volume before the
// campaign counts it done, so worker pods that combine units read it.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/pod"
	"github.com/actava-ai/lattice/internal/pool"
)

// localLane runs one campaign's local box.
type localLane struct {
	id, root, scratch string
	slots             int
	procs             *pod.Procs
	cancel            context.CancelFunc
	done              chan struct{}
	put               func(ctx context.Context, tgz []byte) error                // to the volume's root
	get               func(ctx context.Context, since time.Time) ([]byte, error) // the volume's changed files

	mu      sync.Mutex
	updated time.Time
	mem     pool.Mem
	synced  map[string]bool // agents whose unit is on the volume
	// The shared workspace: the units and agents that ran here,
	// whose files only this box writes, what of them is on the volume, and
	// when the volume's files were last pulled down.
	ownUnits, ownAgents map[string]bool
	pushed              map[string]fileSig
	pulled              time.Time
}

// localSlots is how many units the laptop may run at once: a count, or by
// memory up to the cores less two.
func localSlots(n int) int {
	if n == pool.LocalAuto {
		return max(1, runtime.NumCPU()-2)
	}
	return n
}

// localRoot is campaign id's local box: the laptop's stand-in for the
// volume.
func localRoot(id string) string { return filepath.Join(logx.Home(), "local", id) }

// localScreen is a local unit's output file, which stands in for its
// screen.
func localScreen(id, agent string) string {
	return filepath.Join(localRoot(id), ".pod", "screens", agent+".out")
}

// tailLines is the last n lines of s.
func tailLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	return strings.Join(lines[max(0, len(lines)-n):], "\n")
}

// startLocal starts campaign id's local box under home, slots units at
// most, each expected to need agentMiB, keeping reserveMiB for the user.
func startLocal(ctx context.Context, home, id string, slots, agentMiB, reserveMiB int, vol volumeIO, acctEnv map[string]string) (*localLane, error) {
	root := campaign.LocalRoot(home, id) // under a home tests choose
	l := &localLane{id: id, root: root, scratch: filepath.Join(root, ".pod"), slots: slots, put: vol.put, get: vol.get, synced: map[string]bool{}, done: make(chan struct{}),
		ownUnits: map[string]bool{}, ownAgents: map[string]bool{}, pushed: map[string]fileSig{}}
	l.procs = &pod.Procs{Dir: filepath.Join(l.scratch, "screens"), Drop: []string{"CLAUDECODE"}, Extra: acctEnv}
	p := &pod.Pod{
		Spec: pool.Spec{Pool: "local", Sandbox: campaign.LocalBox, Worker: true, Slots: slots, AgentMiB: agentMiB},
		Root: root, Local: l.scratch, Tmux: l.procs, ReserveMiB: reserveMiB,
		Log: slog.Default().With("component", "pod", "box", "local"),
	}
	if err := os.MkdirAll(l.scratch, 0o700); err != nil {
		return nil, fmt.Errorf("local box: %w", err)
	}
	ctx, l.cancel = context.WithCancel(ctx)
	go func() {
		defer close(l.done)
		_ = p.Run(ctx) // ends with ctx
	}()
	return l, nil
}

// stop ends the box and every unit still running in it.
func (l *localLane) stop() {
	l.cancel()
	<-l.done
	ps, _ := l.procs.List(context.Background())
	for name, st := range ps {
		if !st.Dead {
			l.procs.Kill(context.Background(), name)
		}
	}
}

func (l *localLane) alive() bool {
	select {
	case <-l.done:
		return false
	default:
		return true
	}
}

// index is the box's statuses from its pod file; a unit that ended well
// is uploaded first, and shows as done only once it is on the volume.
func (l *localLane) index(ctx context.Context) []pool.Status {
	r, err := pod.Index(l.root)
	if err != nil || len(r.Pods) == 0 {
		return nil
	}
	l.mu.Lock()
	l.updated, l.mem = r.Pods[0].Updated, r.Pods[0].Mem
	l.mu.Unlock()
	out := make([]pool.Status, 0, len(r.Agents))
	for _, st := range r.Agents {
		if st.State == pool.Done && !l.synced[st.Name] {
			if err := l.upload(ctx, st.Unit); err != nil {
				first, _, _ := strings.Cut(err.Error(), "\n")
				fmt.Fprintf(os.Stderr, "lattice campaign: upload local unit %s (trying again next round): %s\n", st.Unit, first)
				st.State = pool.Working // not done until the volume has it; tried again next round
				st.Exit = nil
			} else {
				l.synced[st.Name] = true
			}
		}
		out = append(out, st)
	}
	return out
}

// upload puts what changed in a unit's directory, and this box's
// findings, on the volume.
func (l *localLane) upload(ctx context.Context, unit string) error {
	return l.push(ctx, []string{unit})
}

type fileSig struct {
	size int64
	mod  time.Time
}

// rel is a volume path relative to its root.
func rel(p string) string { return strings.TrimPrefix(p, pool.Root+"/") }

// push puts on the volume the files of units (this box's) and this box's
// findings that changed since they were last pushed. Files pulled down
// from the volume are never pushed back: each path has one writer.
func (l *localLane) push(ctx context.Context, units []string) error {
	var files []string
	sigs := map[string]fileSig{}
	look := func(path string, info fs.FileInfo) {
		r, _ := filepath.Rel(l.root, path)
		s := fileSig{info.Size(), info.ModTime()}
		if l.pushed[r] != s {
			files, sigs[r] = append(files, r), s
		}
	}
	for _, u := range units {
		if !l.ownUnits[u] {
			continue
		}
		_ = filepath.WalkDir(filepath.Join(l.root, rel(pool.UnitDir(l.id, u))), func(path string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				if info, err := d.Info(); err == nil {
					look(path, info)
				}
			}
			return nil
		})
	}
	feed, _ := os.ReadDir(filepath.Join(l.root, rel(pool.FeedDir(l.id))))
	for _, e := range feed {
		_, agent, _ := strings.Cut(strings.TrimSuffix(e.Name(), ".json"), "-")
		if info, err := e.Info(); err == nil && l.ownAgents[agent] {
			look(filepath.Join(l.root, rel(pool.FeedDir(l.id)), e.Name()), info)
		}
	}
	if len(files) == 0 {
		return nil
	}
	tgz, err := tgzFiles(l.root, files)
	if err != nil {
		return err
	}
	if err := l.put(ctx, tgz); err != nil {
		return err
	}
	maps.Copy(l.pushed, sigs)
	return nil
}

// pull brings down the campaign's files on the volume that changed since
// the last pull (a little before it: clocks differ), other boxes' units
// and findings: this box's own are never overwritten.
func (l *localLane) pull(ctx context.Context) error {
	since := l.pulled
	if !since.IsZero() {
		since = since.Add(-pullOverlap)
	}
	start := time.Now()
	tgz, err := l.get(ctx, since)
	if err != nil || tgz == nil {
		if err == nil {
			l.pulled = start
		}
		return err
	}
	if err := untarInto(l.root, tgz, l.isOwn); err != nil {
		return err
	}
	l.pulled = start
	return nil
}

// pullOverlap is how far back each pull reaches past the last one.
const pullOverlap = 10 * time.Second

// isOwn says whether a path under the root is this box's to write.
func (l *localLane) isOwn(name string) bool {
	units := rel(filepath.ToSlash(filepath.Dir(pool.UnitDir(l.id, "x")))) + "/"
	if u, ok := strings.CutPrefix(name, units); ok {
		name, _, _ := strings.Cut(u, "/")
		return l.ownUnits[name]
	}
	if f, ok := strings.CutPrefix(name, rel(pool.FeedDir(l.id))+"/"); ok {
		_, agent, _ := strings.Cut(strings.TrimSuffix(f, ".json"), "-")
		return l.ownAgents[agent] || agent == laptopAgent // the laptop's change records: one writer
	}
	return true // outside the campaign: not the pull's to write
}

// assign hands agents to the box's pod, each working in its own directory
// under the box's root.
func (l *localLane) assign(agents []pool.Agent) error {
	for _, a := range agents {
		l.ownUnits[a.Unit], l.ownAgents[a.Name] = true, true
	}
	for i := range agents {
		agents[i].Dir = filepath.Join(l.root, "work", agents[i].Name)
		if err := os.MkdirAll(agents[i].Dir, 0o700); err != nil {
			return fmt.Errorf("local box: %w", err)
		}
	}
	return pod.Enqueue(l.scratch, agents, time.Now())
}

// volumeIO is how the local box reaches the volume: through the hub.
type volumeIO struct {
	put func(ctx context.Context, tgz []byte) error
	get func(ctx context.Context, since time.Time) ([]byte, error)
}

// tgzTree is the files under each of root's rels, as a gzipped tar with
// paths relative to root; a rel that does not exist is left out.
func tgzTree(root string, rels ...string) ([]byte, error) {
	var files []string
	for _, r := range rels {
		_ = filepath.WalkDir(filepath.Join(root, r), func(path string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				name, _ := filepath.Rel(root, path)
				files = append(files, name)
			}
			return nil
		})
	}
	return tgzFiles(root, files)
}

// tgzFiles is files (relative to root) as a gzipped tar; a file that
// vanished is left out.
func tgzFiles(root string, files []string) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, name := range files {
		path := filepath.Join(root, name)
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		hdr := &tar.Header{Name: filepath.ToSlash(name), Mode: 0o644, Size: int64(len(b)), ModTime: info.ModTime()}
		if err := tw.WriteHeader(hdr); err != nil {
			return nil, fmt.Errorf("pack: %w", err)
		}
		if _, err := tw.Write(b); err != nil {
			return nil, fmt.Errorf("pack: %w", err)
		}
	}
	if err := tw.Close(); err != nil {
		return nil, fmt.Errorf("pack: %w", err)
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("pack: %w", err)
	}
	return buf.Bytes(), nil
}

// untarInto writes tgz's regular files under root, except those skip
// names; a name that would leave root is refused.
func untarInto(root string, tgz []byte, skip func(name string) bool) error {
	zr, err := gzip.NewReader(bytes.NewReader(tgz))
	if err != nil {
		return fmt.Errorf("unpack: %w", err)
	}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("unpack: %w", err)
		}
		name := path.Clean(strings.TrimPrefix(h.Name, "./"))
		if h.Typeflag != tar.TypeReg || path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") || skip(name) {
			continue
		}
		dst := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return fmt.Errorf("unpack: %w", err)
		}
		b, err := io.ReadAll(io.LimitReader(tr, 64<<20))
		if err != nil {
			return fmt.Errorf("unpack %s: %w", name, err)
		}
		if err := os.WriteFile(dst, b, 0o644); err != nil {
			return fmt.Errorf("unpack: %w", err)
		}
		_ = os.Chtimes(dst, h.ModTime, h.ModTime)
	}
}

// lanePool is the runner's pool across the laptop and Modal: the local
// box beside the remote worker pods.
type lanePool struct {
	remote *campaignPool
	local  *localLane
}

func (p *lanePool) Index(ctx context.Context) ([]pool.Status, error) {
	sts, err := p.remote.Index(ctx)
	if err != nil {
		return nil, err
	}
	return append(sts, p.local.index(ctx)...), nil
}

// IndexFresh is Index with the worker pods read anew (the laptop's box is
// read from its own files each time).
func (p *lanePool) IndexFresh(ctx context.Context) ([]pool.Status, error) {
	sts, err := p.remote.IndexFresh(ctx)
	if err != nil {
		return nil, err
	}
	return append(sts, p.local.index(ctx)...), nil
}

func (p *lanePool) Ready() map[string]time.Time {
	out := p.remote.Ready()
	p.local.mu.Lock()
	defer p.local.mu.Unlock()
	if !p.local.updated.IsZero() {
		out[campaign.LocalBox] = p.local.updated
	}
	return out
}

func (p *lanePool) Live(box string) bool {
	if box == campaign.LocalBox {
		return p.local.alive()
	}
	return p.remote.Live(box)
}

func (p *lanePool) Workers() map[string]int {
	out := p.remote.Workers()
	out[campaign.LocalBox] = p.local.slots
	return out
}

func (p *lanePool) Mem() map[string]pool.Mem {
	out := maps.Clone(p.remote.Mem())
	if out == nil {
		out = map[string]pool.Mem{}
	}
	p.local.mu.Lock()
	defer p.local.mu.Unlock()
	out[campaign.LocalBox] = p.local.mem
	return out
}

func (p *lanePool) StartWorkers(ctx context.Context, first, n, slots, agentMiB int) ([]string, error) {
	return p.remote.StartWorkers(ctx, first, n, slots, agentMiB)
}

func (p *lanePool) Assign(ctx context.Context, box string, agents []pool.Agent, reload bool) error {
	if box == campaign.LocalBox {
		if reload { // a unit that builds on others: their files first
			if err := p.local.pull(ctx); err != nil {
				return fmt.Errorf("local box: pull its inputs: %w", err)
			}
		}
		return p.local.assign(agents)
	}
	return p.remote.Assign(ctx, box, agents, reload)
}

// RemoveBoxes stops remote pods; the local box ends with the campaign.
func (p *lanePool) RemoveBoxes(ctx context.Context, boxes []string) (int, error) {
	boxes = slices.DeleteFunc(slices.Clone(boxes), func(b string) bool { return b == campaign.LocalBox })
	return p.remote.RemoveBoxes(ctx, boxes)
}

func (p *lanePool) RouteMail(ctx context.Context) error { return p.remote.RouteMail(ctx) }

// Publish is the remote pool's: the units file and the laptop's change
// records are the same for a campaign with or without a local box. The
// units file also goes under the local box's root, where its units read it
// (PullTree fetches only the runs' units and feeds, not this file).
func (p *lanePool) Publish(ctx context.Context, units []byte, records bool) error {
	err := p.remote.Publish(ctx, units, records)
	if lerr := p.local.writeUnits(units); lerr != nil {
		err = errors.Join(err, lerr)
	}
	return err
}

// writeUnits leaves the units file under the local root, atomically, when
// its bytes changed.
func (l *localLane) writeUnits(units []byte) error {
	path := filepath.Join(l.root, rel(pool.UnitsFile(l.id)))
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, units) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("local units file: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".units-*")
	if err != nil {
		return fmt.Errorf("local units file: %w", err)
	}
	_, werr := tmp.Write(units)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("local units file: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("local units file: %w", err)
	}
	return nil
}

// Sync is a round of the shared workspace across both kinds of box: the
// busy pods see the volume afresh, then the laptop's changes go up and the
// volume's come down.
func (p *lanePool) Sync(ctx context.Context, boxes []string) error {
	err := p.remote.Sync(ctx, boxes)
	units := slices.Collect(maps.Keys(p.local.ownUnits))
	return errors.Join(err, p.local.push(ctx, units), p.local.pull(ctx))
}
