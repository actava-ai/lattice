// Package modalx is lattice's one door to Modal: it
// creates, finds, runs commands in and stops a pool's sandboxes through the
// Modal Go SDK. It is the only package that imports the SDK
// (internal/companion's arch test holds that), so an SDK change is fixed
// here and nowhere else. Credentials are the SDK's own: MODAL_TOKEN_ID and
// MODAL_TOKEN_SECRET, or the active profile in ~/.modal.toml.
package modalx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing" // Testing alone: Open must know it runs in a test binary
	"time"

	modal "github.com/modal-labs/modal-client/go"

	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/pool"
)

// Tag keys on every pool sandbox, so `modal sandbox list` and lattice agree
// on what belongs to which pool.
const (
	TagPool = "lattice-pool"
	TagRole = "lattice-role" // "hub" or "pod"
	TagBox  = "lattice-box"
)

// tagKey is the key a pool's sandboxes carry: a pool still on the app it was
// made with before the rename (pool.LegacyApp) keeps the old prefix, so the
// sandboxes it already runs are still found.
func (p *Pool) tagKey(key string) string {
	if p.Cfg.App == pool.LegacyApp {
		return "fleet-" + strings.TrimPrefix(key, "lattice-")
	}
	return key
}

// Pool is an open connection to one pool's app, volume and image; it is
// the pool.Backend for Modal.
type Pool struct {
	Cfg pool.Config
	mc  *modal.Client
	app *modal.App
	vol *modal.Volume
	img *modal.Image
	sec []*modal.Secret
	// cellSec carries the user's accounts into pod sandboxes (SetCellEnv).
	cellSec *modal.Secret
	// hubs keeps the hub sandboxes Hub found, by id, so the many execs on
	// a hub do not look it up each time.
	hubs sync.Map
}

var _ pool.Backend = (*Pool)(nil)

// LiveTestEnv is the variable a test sets to 1 to reach Modal on purpose.
const LiveTestEnv = "LATTICE_TEST_MODAL"

// ErrUnderTest is Open's refusal in a test binary. Any pool name opens on
// Modal with defaults, creating its app and volume, under whatever sign-in
// the machine has: a test that got that far would act on the developer's
// own Modal account.
var ErrUnderTest = errors.New("modal: not opened from a test: it would use this machine's own Modal sign-in (set " + LiveTestEnv + "=1 for a test meant to reach Modal)")

// underTest is ErrUnderTest in a test binary that has not opted in.
func underTest() error {
	if testing.Testing() && os.Getenv(LiveTestEnv) != "1" {
		return ErrUnderTest
	}
	return nil
}

// Open connects to Modal and resolves the pool's app, volume and secrets,
// creating the app and the volume (v2) when they are missing. The image is
// built lazily by Modal on the first sandbox and cached after.
func Open(ctx context.Context, cfg pool.Config) (*Pool, error) {
	if err := underTest(); err != nil {
		return nil, err
	}
	// The SDK logs to stderr by default; in a TUI (the grid pane) its
	// warnings land on top of the view, so they go to lattice's log instead.
	mc, err := modal.NewClientWithOptions(&modal.ClientParams{Logger: logx.For("modal")})
	if err != nil {
		return nil, fmt.Errorf("modal: connect (sign in with `modal setup`): %w", err)
	}
	p := &Pool{Cfg: cfg, mc: mc}
	if p.app, err = mc.Apps.FromName(ctx, cfg.App, &modal.AppFromNameParams{CreateIfMissing: true}); err != nil {
		mc.Close()
		return nil, fmt.Errorf("modal: app %s: %w", cfg.App, err)
	}
	if p.vol, err = mc.Volumes.FromName(ctx, cfg.Volume, &modal.VolumeFromNameParams{CreateIfMissing: true, Version: 2}); err != nil {
		mc.Close()
		return nil, fmt.Errorf("modal: volume %s: %w", cfg.Volume, err)
	}
	for _, name := range cfg.Secrets {
		s, err := mc.Secrets.FromName(ctx, name, nil)
		if err != nil {
			mc.Close()
			return nil, fmt.Errorf("modal: secret %s: %w", name, err)
		}
		p.sec = append(p.sec, s)
	}
	p.img = mc.Images.FromRegistry(cfg.Image, nil).DockerfileCommands(cfg.ImageLines(), nil)
	return p, nil
}

// Close releases the SDK's connections.
func (p *Pool) Close() { p.mc.Close() }

// SetCellEnv gives every pod sandbox started from now on these variables,
// as an ephemeral Secret that lives with the sandbox: the user's accounts,
// so its cells can run under any of them. The values go to Modal
// once per sandbox; lattice keeps no named Secret for them.
func (p *Pool) SetCellEnv(ctx context.Context, env map[string]string) error {
	if len(env) == 0 {
		p.cellSec = nil
		return nil
	}
	s, err := p.mc.Secrets.FromMap(ctx, env, nil)
	if err != nil {
		return fmt.Errorf("modal: account secret: %w", err)
	}
	p.cellSec = s
	return nil
}

// size is what a sandbox gets: cores, MiB and a GPU in Modal's form
// ("H100:2"; empty for none).
type size struct {
	cpu float64
	mem int
	gpu string
}

// hubSize is the hub's: small, and never a GPU.
var hubSize = size{cpu: 0.25, mem: 512}

func (p *Pool) create(ctx context.Context, box, role string, cmd []string, env map[string]string, sz size, timeout time.Duration) (*modal.Sandbox, error) {
	sb, err := p.mc.Sandboxes.Create(ctx, p.app, p.img, p.params(box, role, cmd, env, sz, timeout))
	if err != nil {
		return nil, fmt.Errorf("modal: create sandbox %s: %w", box, err)
	}
	return sb, nil
}

// params is what create asks Modal for.
func (p *Pool) params(box, role string, cmd []string, env map[string]string, sz size, timeout time.Duration) *modal.SandboxCreateParams {
	secrets := p.sec
	if role == "pod" && p.cellSec != nil {
		secrets = append(slices.Clone(p.sec), p.cellSec)
	}
	params := &modal.SandboxCreateParams{
		Command: cmd, Env: env, CPU: sz.cpu, MemoryMiB: sz.mem, GPU: sz.gpu, Timeout: timeout,
		Volumes: map[string]*modal.Volume{pool.Root: p.vol}, Secrets: secrets,
		Tags: map[string]string{p.tagKey(TagPool): p.Cfg.Name, p.tagKey(TagRole): role, p.tagKey(TagBox): box},
	}
	if p.Cfg.Region != "" {
		params.Regions = []string{p.Cfg.Region}
	}
	return params
}

// Hub returns the pool's hub sandbox's id, starting one when none runs. The
// hub mounts the volume and is the laptop's way to read and write it: the
// SDK has no file calls on a Volume, only on a running sandbox. It is
// found by its tags, not a Modal name: a name stays taken for a while
// after its sandbox ends.
func (p *Pool) Hub(ctx context.Context) (string, error) {
	ids, err := p.list(ctx, map[string]string{p.tagKey(TagPool): p.Cfg.Name, p.tagKey(TagRole): "hub"})
	if err != nil {
		return "", err
	}
	for id := range ids {
		sb, err := p.mc.Sandboxes.FromID(ctx, id, nil)
		if err != nil {
			continue
		}
		if code, err := sb.Poll(ctx, nil); err == nil && code == nil { // still running, not shutting down
			p.hubs.Store(sb.SandboxID, sb)
			return sb.SandboxID, nil
		}
	}
	sb, err := p.create(ctx, pool.HubBox, "hub", []string{"sleep", "infinity"}, nil, hubSize, pool.MaxTimeout)
	if err != nil {
		return "", err
	}
	p.hubs.Store(sb.SandboxID, sb)
	return sb.SandboxID, nil
}

// sandbox is sandbox id: a hub Hub found, else looked up.
func (p *Pool) sandbox(ctx context.Context, id string) (*modal.Sandbox, error) {
	if sb, ok := p.hubs.Load(id); ok {
		return sb.(*modal.Sandbox), nil
	}
	sb, err := p.mc.Sandboxes.FromID(ctx, id, nil)
	if err != nil {
		return nil, fmt.Errorf("modal: find sandbox %s: %w", id, err)
	}
	return sb, nil
}

// Volume is a Modal Volume's: it renames, appends and changes modes, and
// a sandbox sees others' commits only after a reload.
func (p *Pool) Volume() pool.VolumeTraits { return pool.FullVolume }

// StartPod starts a sandbox that runs `lattice pod run` on s.Spec, with the
// lattice binary already on the volume at s.Bin, s.CPU cores and
// s.MemoryMiB MiB in size (0: the pool's), with s.GPU as its GPU (empty:
// none; the spec says which of the pool's gpu and worker_gpu applies).
func (p *Pool) StartPod(ctx context.Context, box string, s pool.PodStart) (string, error) {
	cpu, mem := s.CPU, s.MemoryMiB
	if cpu <= 0 {
		cpu = p.Cfg.CPU
	}
	if mem <= 0 {
		mem = p.Cfg.Memory
	}
	// Copy, don't link: a binary running from the volume holds a file open
	// on it, and a sandbox with open files there cannot reload the volume.
	cmd := []string{"/bin/sh", "-c", `cp "$0" /usr/local/bin/lattice && exec /usr/local/bin/lattice pod run`, s.Bin}
	sb, err := p.create(ctx, box, "pod", cmd, map[string]string{pool.SpecEnv: string(s.Spec)}, size{cpu: cpu, mem: mem, gpu: s.GPU}, p.Cfg.Timeout)
	if err != nil {
		return "", err
	}
	return sb.SandboxID, nil
}

// StartCheck starts a sandbox shaped as a campaign's worker pod (the
// pool's image, worker size and worker_gpu, else its gpu) that runs
// nothing, for checks to exec in; the caller terminates it.
func (p *Pool) StartCheck(ctx context.Context) (string, error) {
	gpu := p.Cfg.WorkerGPU
	if gpu == "" {
		gpu = p.Cfg.GPU
	}
	sz := size{cpu: p.Cfg.WorkerCPU, mem: p.Cfg.WorkerMemory, gpu: gpu}
	sb, err := p.create(ctx, pool.CheckBox, "check", []string{"sleep", "infinity"}, nil, sz, 30*time.Minute)
	if err != nil {
		return "", err
	}
	return sb.SandboxID, nil
}

// Idle returns the pool's hub sandboxes and whether any other sandbox of
// the pool still runs. A sandbox terminated a moment ago can still be
// listed, so each non-hub one is polled before it counts as running.
func (p *Pool) Idle(ctx context.Context) (hubs []string, busy bool, err error) {
	all, err := p.Running(ctx)
	if err != nil {
		return nil, false, err
	}
	hub, err := p.list(ctx, map[string]string{p.tagKey(TagPool): p.Cfg.Name, p.tagKey(TagRole): "hub"})
	if err != nil {
		return nil, false, err
	}
	for id := range all {
		if hub[id] {
			hubs = append(hubs, id)
			continue
		}
		sb, err := p.mc.Sandboxes.FromID(ctx, id, nil)
		if err != nil {
			continue // gone between the list and now
		}
		if code, perr := sb.Poll(ctx, nil); stillRunning(code, perr) {
			return hubs, true, nil
		}
	}
	return hubs, false, nil
}

// stillRunning reads a sandbox's poll: no exit code means it runs, and a
// poll that failed counts as running too, so an idle check errs on keeping
// the hub up.
func stillRunning(code *int, err error) bool { return err != nil || code == nil }

// Running is the set of this pool's sandbox ids that are still running,
// from one paginated list call however many there are.
func (p *Pool) Running(ctx context.Context) (map[string]bool, error) {
	return p.list(ctx, map[string]string{p.tagKey(TagPool): p.Cfg.Name})
}

func (p *Pool) list(ctx context.Context, tags map[string]string) (map[string]bool, error) {
	seq, err := p.mc.Sandboxes.List(ctx, &modal.SandboxListParams{AppID: p.app.AppID, Tags: tags})
	if err != nil {
		return nil, fmt.Errorf("modal: list sandboxes: %w", err)
	}
	out := map[string]bool{}
	for sb, err := range seq {
		if err != nil {
			return nil, fmt.Errorf("modal: list sandboxes: %w", err)
		}
		out[sb.SandboxID] = true
	}
	return out, nil
}

// Terminate stops one sandbox by id. One that has already ended is not an
// error.
func (p *Pool) Terminate(ctx context.Context, id string) error {
	sb, err := p.sandbox(ctx, id)
	if err != nil {
		return err
	}
	if _, err := sb.Terminate(ctx, nil); err != nil {
		return fmt.Errorf("modal: terminate %s: %w", id, err)
	}
	p.hubs.Delete(id)
	return nil
}

// Refresh makes a sandbox see what other sandboxes committed to the volume
// since it last looked (a mounted Volume v2 is not refreshed on its own).
func (p *Pool) Refresh(ctx context.Context, id string) error {
	sb, err := p.sandbox(ctx, id)
	if err != nil {
		return err
	}
	if err := sb.ReloadVolumes(ctx, nil); err != nil {
		return fmt.Errorf("modal: reload volume in %s: %w", id, err)
	}
	return nil
}

// Exec runs argv in sandbox id. With a PTY, stdout carries stderr too.
// It returns the command's exit code.
func (p *Pool) Exec(ctx context.Context, id string, argv []string, o pool.ExecOpts) (int, error) {
	sb, err := p.sandbox(ctx, id)
	if err != nil {
		return -1, err
	}
	return run(ctx, sb, argv, o)
}

// Put copies a local file to path in sandbox id (the hub: onto the volume)
// and commits it.
func (p *Pool) Put(ctx context.Context, id, local, path string) error {
	sb, err := p.sandbox(ctx, id)
	if err != nil {
		return err
	}
	if err := sb.Filesystem.CopyFromLocal(ctx, local, path, nil); err != nil {
		return fmt.Errorf("hub: copy %s to %s: %w", local, path, err)
	}
	var errb strings.Builder
	code, err := run(ctx, sb, []string{"sync", pool.Root}, pool.ExecOpts{Stderr: &errb})
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("hub: sync exited %d: %s", code, errb.String())
	}
	return nil
}

// Get copies path in sandbox id to a local file.
func (p *Pool) Get(ctx context.Context, id, path, local string) error {
	sb, err := p.sandbox(ctx, id)
	if err != nil {
		return err
	}
	if err := sb.Filesystem.CopyToLocal(ctx, path, local, nil); err != nil {
		return fmt.Errorf("hub: copy %s to %s: %w", path, local, err)
	}
	return nil
}

// RefreshHub refreshes the hub's view of the volume before a read: one
// reload of a hub at a time in this process, a refusal while a file there
// is open tried again (reload.go).
func (p *Pool) RefreshHub(ctx context.Context, hub string) error {
	sb, err := p.sandbox(ctx, hub)
	if err != nil {
		return err
	}
	err = gatedReload(ctx, hub, func(ctx context.Context) error { return sb.ReloadVolumes(ctx, nil) })
	if err != nil {
		return fmt.Errorf("hub: reload volume: %w", err)
	}
	return nil
}
