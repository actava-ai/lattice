package poolctl

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// Worker pods, assignments and the hub reads a campaign needs.

// StartWorkers starts worker pods for a campaign, of the pool's worker
// size, up to slots agents each and agentMiB expected of each,
// named <campaign>-w<n> from first on, and records them. It returns the
// boxes started and the first error.
func (c *Ctl) StartWorkers(ctx context.Context, bin, campaign string, first, n, slots, agentMiB int) ([]string, error) {
	specs := workerSpecs(c.Cfg, campaign, first, n, slots, agentMiB)
	stamp := c.cellStamp()
	started, err := c.startSpecs(ctx, bin, specs, func(s pool.Spec) Box { return Box{Slots: slots, Campaign: campaign, CellEnv: stamp} })
	names := make([]string, 0, len(started))
	for name := range started {
		names = append(names, name)
	}
	return names, err
}

// workerSpecs are n worker pods of cfg's worker size and worker_gpu.
func workerSpecs(cfg pool.Config, campaign string, first, n, slots, agentMiB int) []pool.Spec {
	specs := make([]pool.Spec, 0, n)
	for i := range n {
		specs = append(specs, pool.Spec{Pool: cfg.Name, Sandbox: fmt.Sprintf("%s-w%03d", campaign, first+i), Worker: true, Slots: slots,
			CPU: cfg.WorkerCPU, MemoryMiB: cfg.WorkerMemory, GPU: cfg.WorkerGPU, AgentMiB: agentMiB})
	}
	return specs
}

// Assign starts agents in worker box over an exec of `lattice pod start`;
// the pod picks them up on its next tick.
func (c *Ctl) Assign(ctx context.Context, id string, agents []pool.Agent) error {
	b, err := json.Marshal(agents)
	if err != nil {
		return fmt.Errorf("assign: %w", err)
	}
	var errb strings.Builder
	code, err := c.B.Exec(ctx, id, []string{"lattice", "pod", "start"}, pool.ExecOpts{Stdin: strings.NewReader(string(b)), Stderr: &errb})
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("assign to %s: exit %d: %s", id, code, strings.TrimSpace(errb.String()))
	}
	return nil
}

// Feed is scope's discoveries, newest first, read through the hub: the
// newest n, or every record when n <= 0. A read of every record fetches
// only what this Ctl has not seen (see feedCache).
func (c *Ctl) Feed(ctx context.Context, scope string, n int) ([]pool.Discovery, error) {
	if n <= 0 {
		return c.feeds.all(ctx, c, scope)
	}
	out, err := c.hubExecIn(ctx, nil, c.hubBin, "pod", "feed", scope, fmt.Sprint(n))
	if err != nil {
		return nil, err
	}
	return parseFeed(out)
}

func parseFeed(out []byte) ([]pool.Discovery, error) {
	var ds []pool.Discovery
	if err := json.Unmarshal(out, &ds); err != nil {
		return nil, fmt.Errorf("pool: parse feed: %w", err)
	}
	return ds, nil
}

// ReadFile is the first max bytes of a file on the volume, through the
// hub ("" when it does not exist).
func (c *Ctl) ReadFile(ctx context.Context, path string, maxBytes int) (string, error) {
	out, err := c.hubExec(ctx, "sh", "-c", `test -f "$0" && head -c "$1" "$0" || true`, path, fmt.Sprint(maxBytes))
	return string(out), err
}

// Running is the set of the pool's running sandbox ids.
func (c *Ctl) Running(ctx context.Context) (map[string]bool, error) {
	if c.listRunning != nil {
		return c.listRunning(ctx)
	}
	return c.B.Running(ctx)
}

// Ready is each pod that has written its file, with when it last did,
// from the last index: a box there runs `lattice pod` and takes assignments.
func (c *Ctl) Ready() map[string]time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return maps.Clone(c.ready)
}

// Mem is each pod's memory as it last reported it.
func (c *Ctl) Mem() map[string]pool.Mem {
	c.mu.Lock()
	defer c.mu.Unlock()
	return maps.Clone(c.mem)
}

// Live says whether box's sandbox was running at the last index.
func (c *Ctl) Live(box string) bool {
	reg, err := c.Registry()
	if err != nil {
		return true // unknown: don't declare work lost on a read error
	}
	b, ok := reg.Boxes[box]
	c.mu.Lock()
	defer c.mu.Unlock()
	return ok && c.running[b.ID]
}

// RemoveBoxes terminates the named boxes that still run and drops them
// from boxes.json.
func (c *Ctl) RemoveBoxes(ctx context.Context, names []string) (int, error) {
	reg, err := c.Registry()
	if err != nil {
		return 0, err
	}
	running, err := c.B.Running(ctx)
	if err != nil {
		return 0, err
	}
	var ids []string
	for _, name := range names {
		if b, ok := reg.Boxes[name]; ok && running[b.ID] {
			ids = append(ids, b.ID)
		}
	}
	n, err := c.terminate(ctx, ids)
	_, derr := c.dropBoxes(ctx, names)
	return n, errors.Join(err, derr)
}

// dropBoxes takes the named boxes out of boxes.json and their pod files
// off the volume. It returns the boxes this call took out: one that another
// process had already dropped is not among them, so whatever follows a
// drop (a report, prune.go) happens once a box on this machine.
func (c *Ctl) dropBoxes(ctx context.Context, names []string) (map[string]Box, error) {
	c.forgetPods(ctx, names)
	gone := map[string]Box{}
	err := c.updateRegistry(ctx, func(reg Registry) {
		for _, name := range names {
			if b, ok := reg.Boxes[name]; ok {
				gone[name] = b
				delete(reg.Boxes, name)
			}
		}
	})
	if err != nil {
		return nil, err
	}
	return gone, nil
}

// forgetPods deletes the pod files of boxes that are gone, so the hub's
// index reads only what still runs. Best effort: a file left behind is
// filtered out of the index by boxes.json anyway.
func (c *Ctl) forgetPods(ctx context.Context, boxes []string) {
	if c.hub == "" || len(boxes) == 0 {
		return
	}
	for chunk := range slices.Chunk(boxes, 500) {
		var paths []string
		for _, b := range chunk {
			ps := pool.PodPaths(b)
			paths = append(paths, ps[0], ps[1])
		}
		_, _ = c.hubExec(ctx, append([]string{"rm", "-f"}, paths...)...) // best effort, as above
	}
	if c.B.Volume().NeedsRefresh {
		_, _ = c.hubExec(ctx, "sync", pool.Root) // commit the deletes; best effort, as above
	}
}

// ReloadBox refreshes a sandbox's view of the volume, retrying for a few
// seconds while a file there is open (a reload is refused meanwhile). A
// volume that needs no refresh has nothing to do.
func (c *Ctl) ReloadBox(ctx context.Context, id string) error {
	if !c.B.Volume().NeedsRefresh {
		return nil
	}
	var err error
	for range 5 {
		if err = c.B.Refresh(ctx, id); err == nil || !strings.Contains(err.Error(), "open files") {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return err
}

// terminate stops sandboxes by id, parallel at a time; 99 one after the
// other took 2.5 min (S3).
func (c *Ctl) terminate(ctx context.Context, ids []string) (int, error) {
	var (
		mu   sync.Mutex
		n    int
		errs []error
		wg   sync.WaitGroup
		sem  = make(chan struct{}, parallel)
	)
	for _, id := range ids {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			err := c.B.Terminate(ctx, id)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
				return
			}
			n++
		})
	}
	wg.Wait()
	return n, errors.Join(errs...)
}

// collectMaxFile is the largest unit file Collect brings home: results are
// text; a bigger file (a model, a dataset) stays on the volume.
const (
	collectMaxFile  = "256k"
	collectMaxBytes = 256 << 10
)

// Collect is a gzipped tar of campaign's unit directories on the volume
// (every file under collectMaxFile, paths relative to units/), read through
// the hub after a reload so it holds what the last pods wrote. Nil when the
// campaign wrote nothing.
func (c *Ctl) Collect(ctx context.Context, campaign string) ([]byte, error) {
	dir := path.Dir(pool.UnitDir(campaign, "x"))
	var out []byte
	missing := false
	err := c.hubRetry(ctx, func() error {
		// base64: the exec stream is text; the tar is not. A missing
		// directory exits 3: a hub mid-reload can miss it, so it is tried
		// again before it counts as no results (accmix, 2026-11-30: a
		// silent "none" brought 0 files home from 21 done units).
		var err error
		argv := []string{"sh", "-c", collectScript, dir, collectMaxFile}
		if bin := c.packBin(); bin != "" {
			argv = []string{"sh", "-c", collectPackScript, dir, strconv.Itoa(collectMaxBytes), bin}
		}
		out, err = c.hubExec(ctx, argv...)
		missing = err != nil && strings.Contains(err.Error(), "exited 3")
		return err
	})
	if missing {
		return nil, nil // not there after every try: the campaign wrote nothing
	}
	if err != nil {
		return nil, fmt.Errorf("collect %s: %w", campaign, err)
	}
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, nil
	}
	b, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(string(out)), ""))
	if err != nil {
		return nil, fmt.Errorf("collect %s: decode: %w", campaign, err)
	}
	return b, nil
}

// PutTree unpacks tgz, a gzipped tar, into dir on the volume through the
// hub and commits it: the laptop's units' output, so worker pods that
// combine it can read it.
func (c *Ctl) PutTree(ctx context.Context, tgz []byte, dir string) error {
	return c.putTree(ctx, tgz, dir, "")
}

// PutTreeNew is PutTree that leaves files already on the volume alone: for
// records that are never edited, so putting them again (a restarted runner
// has forgotten what it put) is a no-op. A pod that reads a record while
// it is half written skips it (pod.Feed ignores unparsable files) until its
// next read. `--skip-old-files` needs GNU tar: the default Debian hub image
// has it; a busybox or alpine or custom image would fail.
func (c *Ctl) PutTreeNew(ctx context.Context, tgz []byte, dir string) error {
	return c.putTree(ctx, tgz, dir, "--skip-old-files")
}

// putTree unpacks tgz into dir with tar's extra option (may be empty).
func (c *Ctl) putTree(ctx context.Context, tgz []byte, dir, opt string) error {
	if c.hub == "" {
		return errors.New("pool: PutTree before Up")
	}
	script := putTreeScript(c.B.Volume())
	err := c.hubRetry(ctx, func() error {
		_, err := c.hubExecIn(ctx, bytes.NewReader(tgz), "sh", "-c", script, dir, opt)
		return err
	})
	if err != nil {
		return fmt.Errorf("put %s: %w", dir, err)
	}
	return nil
}

// PutAtomic writes data to path on the volume through the hub and commits
// it: under a temporary name first, then renamed, so a pod that reads it
// never sees half a file; written whole in place on a volume that cannot
// rename, whose readers retry a torn read (putAtomicScript).
func (c *Ctl) PutAtomic(ctx context.Context, data []byte, path string) error {
	if c.hub == "" {
		return errors.New("pool: PutAtomic before Up")
	}
	script := putAtomicScript(c.B.Volume())
	err := c.hubRetry(ctx, func() error {
		_, err := c.hubExecIn(ctx, bytes.NewReader(data), "sh", "-c", script, path)
		return err
	})
	if err != nil {
		return fmt.Errorf("put %s: %w", path, err)
	}
	return nil
}

// hubTries is how many times a hub operation runs before its error counts.
const hubTries = 4

// hubRetry runs f, refreshing the hub's view of the volume before each
// try: right after it starts, and while another process (the dashboard)
// reloads it, the hub's commands can miss files that are there and have
// writes refused ("Cannot mkdir: Operation not permitted", seen live).
func (c *Ctl) hubRetry(ctx context.Context, f func() error) error {
	var err error
	for i := range hubTries {
		reload := c.reloadHub
		if i > 0 {
			reload = c.forceReloadHub // after a miss, a fresh view, however recent the last
		}
		if err = reload(ctx); err == nil {
			if err = f(); err == nil {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(i+1) * time.Second):
		}
	}
	return err
}

// Refresh reloads the volume in each box's sandbox, so its running cells
// see what other boxes wrote. A box with a file open on the
// volume refuses; it is left for the next round. It returns how many were
// refreshed: none on a volume that needs no refresh.
func (c *Ctl) Refresh(ctx context.Context, boxes []string) (int, error) {
	if !c.B.Volume().NeedsRefresh {
		return 0, nil
	}
	reg, err := c.Registry()
	if err != nil {
		return 0, err
	}
	var (
		mu  sync.Mutex
		n   int
		wg  sync.WaitGroup
		sem = make(chan struct{}, parallel)
	)
	for _, box := range boxes {
		b, ok := reg.Boxes[box]
		if !ok {
			continue
		}
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			if c.B.Refresh(ctx, b.ID) == nil { // open files: next round
				mu.Lock()
				n++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return n, nil
}

// pullMaxFile is the biggest file the laptop pulls down: what a peer reads.
const (
	pullMaxFile  = "1024k"
	pullMaxBytes = 1024 << 10
)

// PullTree is campaign's unit files and findings on the volume changed
// since (all of them when since is zero), as a gzipped tar with paths
// under the volume's root, for the laptop's mirror; nil when
// none changed.
func (c *Ctl) PullTree(ctx context.Context, campaign string, since time.Time) ([]byte, error) {
	units := strings.TrimPrefix(path.Dir(pool.UnitDir(campaign, "x")), pool.Root+"/")
	feed := strings.TrimPrefix(pool.FeedDir(campaign), pool.Root+"/")
	newer := ""
	if !since.IsZero() {
		newer = fmt.Sprintf("-newermt @%d", since.Unix())
	}
	argv := []string{"sh", "-c", pullScript(newer), units, feed}
	if bin := c.packBin(); bin != "" {
		argv = []string{"sh", "-c", pullPackScript(since), units, feed, bin}
	}
	var out []byte
	err := c.hubRetry(ctx, func() error {
		var err error
		out, err = c.hubExec(ctx, argv...)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("pull %s: %w", campaign, err)
	}
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, nil
	}
	b, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(string(out)), ""))
	if err != nil {
		return nil, fmt.Errorf("pull %s: decode: %w", campaign, err)
	}
	return b, nil
}

// HasDir says whether dir exists on the hub's copy of /lattice.
func (c *Ctl) HasDir(ctx context.Context, dir string) (bool, error) {
	if c.hub == "" {
		return false, errors.New("pool: HasDir before Up")
	}
	out, err := c.hubExec(ctx, "sh", "-c", `if [ -d "$0" ]; then echo yes; else echo no; fi`, dir)
	if err != nil {
		return false, fmt.Errorf("look for %s: %w", dir, err)
	}
	return strings.TrimSpace(string(out)) == "yes", nil
}
