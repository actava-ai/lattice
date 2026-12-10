package poolctl

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/pool"
)

// BinaryEnv names a linux/amd64 lattice binary to put on the volume, for a
// laptop that is not linux/amd64. Without it the binary is the one a release
// install puts in ~/.lattice/pools, or the one `make pool-binary` builds there.
const BinaryEnv = "LATTICE_POOL_BINARY"

// InstallLine installs the latest release, the sandbox binary included.
const InstallLine = "curl -fsSL https://raw.githubusercontent.com/actava-ai/lattice/main/install.sh | sh"

// BinaryHint says how the sandbox binary gets there, for a message that
// reports it missing.
const BinaryHint = "for a release install run `" + InstallLine + "` again, in a source checkout run `make pool-binary`, or set $" + BinaryEnv

// parallel is how many sandboxes are created at once.
const parallel = 16

// Ctl drives one pool from the laptop.
type Ctl struct {
	B   pool.Backend // the pool's sandboxes on its provider
	Cfg pool.Config
	Dir string // ~/.lattice/pools/<pool>
	// Notes say what the provider lowered in Cfg to fit its account's
	// limits; a command prints them.
	Notes []string

	mu      sync.Mutex
	hub     string                   // the hub sandbox's id, once Up found it
	bin     string                   // the binary's path on the volume, once uploaded
	hubBin  string                   // the hub's local copy of it
	last    map[string]string        // agent to box, from the last index
	ready   map[string]time.Time     // box to when its pod last wrote, from the last index
	mem     map[string]pool.Mem      // box to its memory, from the same index
	running map[string]bool          // sandbox ids running at the last index
	byBox   map[string][]pool.Status // the last index, by box
	cellEnv map[string]string        // fingerprints of the variables pods started now get
	missed  map[string]int           // worker box to the indexes in a row its sandbox was not running (prune.go)

	// Sandbox is where Check runs its checks; nil means the backend (B). A test
	// of this package or of a command above it sets it.
	Sandbox CheckSandbox

	feeds feedCache
	// hubIn runs argv in the hub with stdin; nil means B.Exec there. A test sets it.
	hubIn func(ctx context.Context, stdin io.Reader, argv ...string) ([]byte, error)
	// hubReload reloads the hub's volume; nil means B.RefreshHub. A test sets it.
	hubReload func(ctx context.Context) error
	// listRunning is the pool's running sandbox ids; nil means B.Running. A test sets it.
	listRunning func(ctx context.Context) (map[string]bool, error)
	// reindex reads the index again for a lookup that missed; nil means Index. A test sets it.
	reindex func(ctx context.Context) error
}

// New opens the pool on its provider; state lives under home/pools/<pool>.
func New(ctx context.Context, cfg pool.Config, home string) (*Ctl, error) {
	b, err := openBackend(ctx, cfg)
	if err != nil {
		return nil, err
	}
	c := &Ctl{B: b, Cfg: cfg, Dir: filepath.Join(home, "pools", cfg.Name)}
	if f, ok := b.(fitter); ok {
		c.Cfg, c.Notes = f.Fitted()
		for _, n := range c.Notes {
			logx.For("pool").Info("fitted to the provider's limits", "pool", cfg.Name, "note", n)
		}
	}
	return c, nil
}

// Close releases the provider's connection.
func (c *Ctl) Close() { c.B.Close() }

func (c *Ctl) registryPath() string { return filepath.Join(c.Dir, "boxes.json") }

// Registry is the pool's boxes.json.
func (c *Ctl) Registry() (Registry, error) { return loadRegistry(c.registryPath()) }

// LocalBinary is the linux/amd64 lattice binary to ship: $LATTICE_POOL_BINARY,
// this executable when it is one, or ~/.lattice/pools/lattice-linux-amd64.
func LocalBinary(home string) (string, error) {
	if p := os.Getenv(BinaryEnv); p != "" {
		return p, nil
	}
	if runtime.GOOS == "linux" && runtime.GOARCH == "amd64" {
		return os.Executable()
	}
	p := filepath.Join(home, "pools", "lattice-linux-amd64")
	if _, err := os.Stat(p); err != nil {
		return "", fmt.Errorf("no linux/amd64 lattice binary for the sandboxes: %s", BinaryHint)
	}
	return p, nil
}

// HubStarted is when the hub Up found or started began, on a provider
// that says (pool.Aged); ok false otherwise.
func (c *Ctl) HubStarted() (time.Time, bool) {
	a, ok := c.B.(pool.Aged)
	c.mu.Lock()
	hub := c.hub
	c.mu.Unlock()
	if !ok || hub == "" {
		return time.Time{}, false
	}
	return a.Started(hub)
}

// Up starts the hub when none runs and puts the binary at local on the
// volume (once per content hash; a copy there of another size or hash, a
// write that died partway, is written again). It returns the binary's
// volume path.
func (c *Ctl) Up(ctx context.Context, local string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.bin != "" {
		return c.bin, nil
	}
	hub, err := c.B.Hub(ctx)
	if err != nil {
		return "", err
	}
	c.hub = hub
	c.extendLeases(ctx, Registry{}, nil) // a pool command holds the hub from here
	sum, size, err := fileHash(local)
	if err != nil {
		return "", err
	}
	bin := pool.Bin(sum)
	vol := c.B.Volume()
	err = c.binThere(ctx, bin, size, sum)
	if err != nil && c.reloadHub(ctx) == nil { // a hub just started can miss it: look again once
		err = c.binThere(ctx, bin, size, sum)
	}
	if err != nil {
		if err := c.putBinary(ctx, local, bin, size, sum); err != nil {
			return "", err
		}
	}
	// The hub runs a local copy: a binary running from the volume holds a
	// file open there, and the hub could not reload the volume meanwhile.
	local = "/usr/local/bin/lattice-" + sum
	if _, err := c.hubExec(ctx, "sh", "-c", hubCopyScript(vol), bin, local); err != nil {
		return "", err
	}
	c.bin, c.hubBin = bin, local
	return bin, nil
}

// putBinary copies local to bin on the volume. Each process writes its own
// temporary file: the MCP server and a campaign it starts both run Up at
// once, and two writers of one path had the hub refuse the second
// ("permission denied", seen live 2026-12-01). The write is retried while
// the hub's view of the volume is reloaded (hubRetry); if another process
// installed bin meanwhile, that copy is kept. A volume that cannot rename
// gets the binary straight under its final name, after removing
// a copy the check found not whole (never on a check that failed to run):
// a pod copies it to local disk and sets the mode there.
func (c *Ctl) putBinary(ctx context.Context, local, bin string, size int64, sum string) error {
	vol := c.B.Volume()
	tmp := fmt.Sprintf("%s.tmp-%d", bin, os.Getpid())
	return c.hubRetry(ctx, func() error {
		err := c.binThere(ctx, bin, size, sum)
		switch {
		case err == nil:
			return nil
		case !exitedWith(err, 1) && !exitedWith(err, binNotWhole):
			return fmt.Errorf("look for the lattice binary: %w", err) // not heard from: nothing is removed
		}
		if !vol.Rename {
			if exitedWith(err, binNotWhole) {
				if _, err := c.hubExec(ctx, "rm", "-f", bin); err != nil {
					return fmt.Errorf("remove a partial lattice binary: %w", err)
				}
			}
			if err := c.B.Put(ctx, c.hub, local, bin); err != nil {
				return fmt.Errorf("put lattice binary: %w", err)
			}
			return nil
		}
		if err := c.B.Put(ctx, c.hub, local, tmp); err != nil {
			return fmt.Errorf("put lattice binary: %w", err)
		}
		if _, err := c.hubExec(ctx, "sh", "-c", `chmod 755 "$0" && mv "$0" "$1" && sync /lattice`, tmp, bin); err != nil {
			return fmt.Errorf("install lattice binary: %w", err)
		}
		return nil
	})
}

// binThere is nil when the binary on the volume at bin is whole: there
// (executable where modes hold), size bytes long, its sha256 starting with
// sum.
func (c *Ctl) binThere(ctx context.Context, bin string, size int64, sum string) error {
	_, err := c.hubExec(ctx, "sh", "-c", binCheckScript(c.B.Volume()), bin, strconv.FormatInt(size, 10), sum)
	return err
}

// fileHash is the first 12 hex digits of path's sha256, and its size.
func fileHash(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, fmt.Errorf("open lattice binary: %w", err)
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, fmt.Errorf("hash lattice binary: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil))[:12], n, nil
}

// Spawn starts the agents, per to a sandbox, at most parallel creates at
// a time, and records the boxes started. It returns them and the first
// error, if any.
func (c *Ctl) Spawn(ctx context.Context, bin, box string, agents []pool.Agent, per int) (map[string]Box, error) {
	return c.startSpecs(ctx, bin, spawnSpecs(c.Cfg, box, agents, per), func(s pool.Spec) Box {
		names := make([]string, len(s.Agents))
		for i, a := range s.Agents {
			names[i] = a.Name
		}
		return Box{Agents: names}
	})
}

// startSpecs creates one sandbox per spec, at most parallel at a time,
// and records each started box (made by box) in boxes.json.
func (c *Ctl) startSpecs(ctx context.Context, bin string, specs []pool.Spec, box func(pool.Spec) Box) (map[string]Box, error) {
	reg, err := c.Registry()
	if err != nil {
		return nil, err
	}
	for _, s := range specs {
		if _, taken := reg.Boxes[s.Sandbox]; taken {
			return nil, fmt.Errorf("pool %s: box %s is already in boxes.json (lattice pool rm it first)", c.Cfg.Name, s.Sandbox)
		}
	}
	vol := c.B.Volume()
	var (
		mu       sync.Mutex
		started  = map[string]Box{}
		firstErr error
		sem      = make(chan struct{}, parallel)
		wg       sync.WaitGroup
	)
	for _, s := range specs {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			if vol != pool.FullVolume {
				s.Volume = &vol
			}
			spec, _ := json.Marshal(s) // a Spec of strings and ints always encodes
			id, err := c.B.StartPod(ctx, s.Sandbox, pool.PodStart{Bin: bin, Spec: spec, CPU: s.CPU, MemoryMiB: s.MemoryMiB, GPU: s.GPU})
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				firstErr = cmpErr(firstErr, err)
				return
			}
			b := box(s)
			b.ID, b.Created = id, time.Now().UTC()
			started[s.Sandbox] = b
		})
	}
	wg.Wait()
	if err := c.recordStarted(ctx, started); err != nil {
		return started, errors.Join(firstErr, err)
	}
	return started, firstErr
}

// recordStarted adds the boxes just started to boxes.json as it is now:
// creating them took a while, and a box another process dropped meanwhile
// stays dropped. It goes on when ctx has ended (a Ctrl-C while the file is
// held by another process): a sandbox that runs and is in no boxes.json
// bills until Modal's own limit, and nothing of lattice would stop it.
func (c *Ctl) recordStarted(ctx context.Context, started map[string]Box) error {
	return c.updateRegistry(context.WithoutCancel(ctx), func(reg Registry) { maps.Copy(reg.Boxes, started) })
}

func cmpErr(first, err error) error {
	if first != nil {
		return first
	}
	return err
}

// spawnSpecs packs agents into cfg's ordinary sandboxes, which get the
// pool's size and its gpu.
func spawnSpecs(cfg pool.Config, box string, agents []pool.Agent, per int) []pool.Spec {
	specs := Pack(box, agents, per)
	for i := range specs {
		specs[i].Pool, specs[i].GPU = cfg.Name, cfg.GPU
	}
	return specs
}

// Pack groups agents into sandbox specs of at most per agents each: one
// box named after its agent when per is 1, else <box>-b001, <box>-b002 ….
func Pack(box string, agents []pool.Agent, per int) []pool.Spec {
	per = max(per, 1)
	var out []pool.Spec
	for chunk := range slices.Chunk(agents, per) {
		name := chunk[0].Name
		if per > 1 {
			name = fmt.Sprintf("%s-b%03d", box, len(out)+1)
		}
		out = append(out, pool.Spec{Sandbox: name, Agents: chunk})
	}
	return out
}
