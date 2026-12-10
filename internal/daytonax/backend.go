package daytonax

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/pool"
)

// Label keys on every pool sandbox: the keys modalx tags with, so both
// providers' sandboxes read alike.
const (
	LabelPool = "lattice-pool"
	LabelRole = "lattice-role" // "hub", "pod" or "check"
	LabelBox  = "lattice-box"
)

// MaxSpec is the most a pod's environment may hold, its spec and the
// cells' variables together: it travels in the sandbox's create and in its
// pod's process, which Daytona caps.
const MaxSpec = 64 << 10

// hubCPU and hubMemory are the hub's size: Daytona's smallest sandbox,
// 0.5 cores and 1 GiB.
const (
	hubCPU    = 0.5
	hubMemory = 1024
)

// maxTokenTTL is the longest sandbox token Daytona mints by default.
const maxTokenTTL = 24 * time.Hour

// Pool is one pool's sandboxes on Daytona v2: its pool.Backend.
type Pool struct {
	Cfg   pool.Config // fitted to the account (Fit)
	c     *Client
	acct  Account
	notes []string

	prep     sync.Mutex
	prepared bool // the image is built and the volume is there

	mu      sync.Mutex
	cellEnv map[string]string // added to every pod started from now on
}

var _ pool.Backend = (*Pool)(nil)

// Open reads the key, checks it and the organization's limits, and fits
// cfg to them. The image and the volume are made on the first sandbox.
func Open(ctx context.Context, cfg pool.Config, home string) (*Pool, error) {
	key, _, err := Key(home)
	if err != nil {
		return nil, err
	}
	return open(ctx, NewClient(key), cfg)
}

func open(ctx context.Context, c *Client, cfg pool.Config) (*Pool, error) {
	var extra []string
	if len(cfg.Secrets) > 0 {
		extra = append(extra, ScopeSecrets)
	}
	a, err := c.check(ctx, extra...)
	if err != nil {
		return nil, fmt.Errorf("pool %s: %w", cfg.Name, err)
	}
	p := &Pool{c: c, acct: a}
	if p.Cfg, p.notes, err = Fit(cfg, a); err != nil {
		return nil, fmt.Errorf("pool %s: %w", cfg.Name, err)
	}
	return p, nil
}

// Fitted is the pool's config as fitted to the account, and a note for
// each value lowered.
func (p *Pool) Fitted() (pool.Config, []string) { return p.Cfg, p.notes }

// Close waits, briefly, for finished processes still being deleted.
func (p *Pool) Close() {
	if p.c != nil {
		p.c.Close()
	}
}

// Volume is a bucket volume's: no rename, append or mode change, and
// writes show to every sandbox on their own.
func (p *Pool) Volume() pool.VolumeTraits { return pool.VolumeTraits{} }

// Refresh does nothing: a bucket volume needs no reload.
func (p *Pool) Refresh(context.Context, string) error { return nil }

// RefreshHub does nothing, as Refresh.
func (p *Pool) RefreshHub(context.Context, string) error { return nil }

// SetCellEnv gives every pod started from now on env, in its environment
// at create: the values go to Daytona once per sandbox.
func (p *Pool) SetCellEnv(_ context.Context, env map[string]string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cellEnv = maps.Clone(env)
	return nil
}

// prepare builds the pool's image and makes its volume, once.
func (p *Pool) prepare(ctx context.Context) error {
	p.prep.Lock()
	defer p.prep.Unlock()
	if p.prepared {
		return nil
	}
	if err := p.c.ensureVolume(ctx, p.Cfg.Volume); err != nil {
		return fmt.Errorf("pool %s: %w", p.Cfg.Name, err)
	}
	if err := p.c.ensureImage(ctx, imageName(p.Cfg), dockerfile(p.Cfg), p.Cfg.Region); err != nil {
		return fmt.Errorf("pool %s: %w", p.Cfg.Name, err)
	}
	p.prepared = true
	return nil
}

// box is one sandbox to create.
type box struct {
	name, role string
	env        map[string]string
	cpu        float64 // cores, as the pool's config gives them
	mem        int     // MiB
	timeout    time.Duration
}

// body is what a create asks Daytona for: the config's cores (as on
// Modal) in Daytona's steps of half a core, rounded up, sizes and lifetime
// within the organization's maxima, and a lifetime always set (Daytona's
// default deletes a sandbox after five minutes).
func (p *Pool) body(b box) createBody {
	cores := max(math.Ceil(b.cpu*2)/2, 0.5)
	if p.acct.MaxCores > 0 {
		cores = min(cores, p.acct.MaxCores)
	}
	mem := b.mem
	if p.acct.MaxMemoryMiB > 0 {
		mem = min(mem, p.acct.MaxMemoryMiB)
	}
	timeout := p.lifetime(b.timeout)
	return createBody{
		Image: imageName(p.Cfg), CPU: cores, MemoryMiB: mem, Env: b.env,
		Labels:    map[string]string{LabelPool: p.Cfg.Name, LabelRole: b.role, LabelBox: b.name},
		Volumes:   []volumeMount{{Volume: p.Cfg.Volume, MountPath: pool.Root}},
		Secrets:   secretRefs(p.Cfg.Secrets),
		Lifecycle: lifecycle{TimeoutSeconds: int(timeout.Seconds()), OnTimeout: "delete"},
		RegionID:  p.Cfg.Region, IdempotencyKey: newKey(),
	}
}

// lifetime is how long a sandbox asked to live d lives: d, within the
// organization's longest.
func (p *Pool) lifetime(d time.Duration) time.Duration {
	if p.acct.MaxTimeout > 0 {
		return min(d, p.acct.MaxTimeout)
	}
	return d
}

func newKey() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // crypto/rand.Read does not fail
	return hex.EncodeToString(b)
}

// createTries is how many sandboxes a create makes at most: one that
// fails or is lost before it runs (Daytona failed 1 of 50 concurrent
// creates so, with no reason given) is deleted and made once more.
const createTries = 2

// create starts sandbox b and waits until it runs: its id.
func (p *Pool) create(ctx context.Context, b box) (string, error) {
	if err := p.prepare(ctx); err != nil {
		return "", err
	}
	for try := 1; ; try++ {
		id, status, err := p.createOnce(ctx, b)
		if err == nil || try >= createTries || ctx.Err() != nil || !slices.Contains(retryStatuses, status) {
			return id, err
		}
		logx.For("daytona").Warn("a new sandbox failed before it ran; making another", "pool", p.Cfg.Name, "box", b.name, "err", err)
	}
}

// retryStatuses are the states a new sandbox may end in before it runs
// that another sandbox may not: Daytona's side failed, not the request.
var retryStatuses = []string{"failed", "lost"}

// createOnce makes one sandbox for b (a fresh idempotency key each time)
// and waits until it runs: its id, or the state it ended in and why. One
// that never ran is deleted.
func (p *Pool) createOnce(ctx context.Context, b box) (string, string, error) {
	sb, err := p.c.createSandbox(ctx, p.body(b))
	if err != nil {
		return "", "", fmt.Errorf("pool %s: create sandbox %s: %w", p.Cfg.Name, b.name, err)
	}
	got, err := p.c.waitRunning(ctx, sb.ID)
	if err != nil {
		return "", got.Status, p.discard(ctx, sb.ID, fmt.Errorf("pool %s: %w", p.Cfg.Name, err))
	}
	return sb.ID, "", nil
}

// discard deletes sandbox id, made but not usable, so it does not run on
// unrecorded until its lifetime ends: the caller gets no id to stop. It
// returns cause, with the delete's failure when there is one.
func (p *Pool) discard(ctx context.Context, id string, cause error) error {
	if err := p.c.deleteSandbox(context.WithoutCancel(ctx), id); err != nil {
		return errors.Join(cause, err)
	}
	return cause
}

// Hub returns the pool's hub sandbox, starting one when none runs. It is
// found by its labels; one listed running is used as it is, else one
// starting is waited for.
func (p *Pool) Hub(ctx context.Context) (string, error) {
	hubs, err := p.c.search(ctx, map[string]string{LabelPool: p.Cfg.Name, LabelRole: "hub"}, aliveStatuses)
	if err != nil {
		return "", fmt.Errorf("pool %s: %w", p.Cfg.Name, err)
	}
	for _, h := range hubs {
		if h.Status == "running" { // as listed: no read of it again
			return h.ID, nil
		}
	}
	for _, h := range hubs {
		if _, err := p.c.waitRunning(ctx, h.ID); err == nil {
			return h.ID, nil
		}
	}
	return p.create(ctx, box{name: pool.HubBox, role: "hub", cpu: hubCPU, mem: hubMemory, timeout: pool.MaxTimeout})
}

// podCommand is what starts a pod: the binary copied from the volume to
// local disk and made executable there (a bucket volume keeps no modes),
// then `lattice pod run`, and after it, however it ended, `lattice pod
// end`, which deletes the sandbox through its end hook. pod run does not
// get the hook's variables, so the agents it starts never see the token.
// A copy that fails leaves no `lattice` to run pod end with: the command
// then exits 1 with a line on stderr saying so, and the sandbox ends at
// its lifetime or when the laptop deletes it (Up checks the binary on the
// volume is whole before any pod starts, so this is rare).
func podCommand(bin string) string {
	const local = "/usr/local/bin/lattice"
	return "{ cp " + shellQuote(bin) + " " + local + " && chmod 755 " + local + "; } || " +
		"{ echo 'lattice: cannot copy the lattice binary to this sandbox; it ends at its lifetime' >&2; exit 1; }; " +
		"env -u " + pool.PodEndURLEnv + " -u " + pool.PodEndTokenEnv + " " + local + " pod run; exec " + local + " pod end"
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// envSize is what env takes in a request: each name and value with its
// quotes, colon and comma, as JSON writes them, give or take escapes.
func envSize(env map[string]string) int {
	n := 0
	for k, v := range env {
		n += len(k) + len(v) + 6
	}
	return n
}

// StartPod starts a sandbox for s: a create takes no command, so an exec
// as root starts `lattice pod run` detached, with the spec and the cells'
// variables in its environment (and in the sandbox's, from the create).
// The pod's process also gets the end hook: a token that may only delete
// this sandbox, for as long as it may live, so a pod that ends, crashes
// or is killed for memory takes its sandbox with it instead of leaving it
// to its lifetime.
func (p *Pool) StartPod(ctx context.Context, name string, s pool.PodStart) (string, error) {
	cpu, mem := s.CPU, s.MemoryMiB
	if cpu <= 0 {
		cpu = p.Cfg.CPU
	}
	if mem <= 0 {
		mem = p.Cfg.Memory
	}
	p.mu.Lock()
	env := maps.Clone(p.cellEnv)
	p.mu.Unlock()
	if env == nil {
		env = map[string]string{}
	}
	env[pool.SpecEnv] = string(s.Spec)
	if n := envSize(env); n > MaxSpec {
		return "", fmt.Errorf("pool %s: box %s: its spec and the cells' variables are %d KiB, more than the %d KiB a Daytona sandbox's environment holds: put fewer agents in one sandbox", p.Cfg.Name, name, n>>10, MaxSpec>>10)
	}
	id, err := p.create(ctx, box{name: name, role: "pod", env: env, cpu: cpu, mem: mem, timeout: p.Cfg.Timeout})
	if err != nil {
		return "", err
	}
	penv := maps.Clone(env)
	endURL, tok, err := p.c.endHook(ctx, id, p.lifetime(p.Cfg.Timeout))
	if err != nil {
		return "", p.discard(ctx, id, fmt.Errorf("pool %s: %s: %w", p.Cfg.Name, name, err))
	}
	if tok != "" {
		penv[pool.PodEndURLEnv], penv[pool.PodEndTokenEnv] = endURL, tok
	}
	if _, err := p.c.startProcess(ctx, id, processReq{Kind: "exec", ShellCommand: podCommand(s.Bin), Env: penv, User: "root", Stdin: "closed"}, 0, ""); err != nil {
		return "", p.discard(ctx, id, fmt.Errorf("pool %s: start the pod in %s: %w", p.Cfg.Name, name, err))
	}
	return id, nil
}

// StartCheck starts a sandbox of a worker pod's size that runs nothing,
// for checks to exec in; the caller terminates it.
func (p *Pool) StartCheck(ctx context.Context) (string, error) {
	return p.create(ctx, box{name: pool.CheckBox, role: "check", cpu: p.Cfg.WorkerCPU, mem: p.Cfg.WorkerMemory, timeout: 30 * time.Minute})
}

// Running is the set of the pool's sandboxes that run or are starting.
func (p *Pool) Running(ctx context.Context) (map[string]bool, error) {
	all, err := p.c.search(ctx, map[string]string{LabelPool: p.Cfg.Name}, aliveStatuses)
	if err != nil {
		return nil, fmt.Errorf("pool %s: %w", p.Cfg.Name, err)
	}
	out := make(map[string]bool, len(all))
	for _, sb := range all {
		out[sb.ID] = true
	}
	return out, nil
}

// Idle is the pool's hubs and whether any other of its sandboxes runs.
func (p *Pool) Idle(ctx context.Context) (hubs []string, busy bool, err error) {
	all, err := p.c.search(ctx, map[string]string{LabelPool: p.Cfg.Name}, aliveStatuses)
	if err != nil {
		return nil, false, fmt.Errorf("pool %s: %w", p.Cfg.Name, err)
	}
	for _, sb := range all {
		if sb.Labels[LabelRole] == "hub" {
			hubs = append(hubs, sb.ID)
		} else {
			busy = true
		}
	}
	return hubs, busy, nil
}

// Terminate deletes sandbox id.
func (p *Pool) Terminate(ctx context.Context, id string) error { return p.c.deleteSandbox(ctx, id) }

// Exec runs argv in sandbox id; with o.PTY, on a terminal joined over
// the toolbox's WebSocket.
func (p *Pool) Exec(ctx context.Context, id string, argv []string, o pool.ExecOpts) (int, error) {
	return p.c.exec(ctx, id, argv, o)
}

// Put copies a local file to path in sandbox id through an exec's stdin:
// Daytona's file API is slow for bulk.
func (p *Pool) Put(ctx context.Context, id, local, path string) error {
	f, err := os.Open(local)
	if err != nil {
		return fmt.Errorf("put %s: %w", local, err)
	}
	defer f.Close()
	var errb bytes.Buffer
	code, err := p.c.exec(ctx, id, []string{"sh", "-c", `mkdir -p "$(dirname "$0")" && cat > "$0"`, path}, pool.ExecOpts{Stdin: f, Stderr: &errb})
	if err != nil {
		return fmt.Errorf("put %s to %s: %w", local, path, err)
	}
	if code != 0 {
		return fmt.Errorf("put %s to %s: exited %d: %s", local, path, code, strings.TrimSpace(errb.String()))
	}
	return nil
}

// Get copies path in sandbox id to a local file through an exec's stdout,
// read as base64 so the bytes come home unchanged; the copy must hold as
// many bytes as `wc -c` counted first, else it is refused.
func (p *Pool) Get(ctx context.Context, id, path, local string) error {
	var sizeOut, errb bytes.Buffer
	code, err := p.c.exec(ctx, id, []string{"sh", "-c", `wc -c < "$0"`, path}, pool.ExecOpts{Stdout: &sizeOut, Stderr: &errb})
	if err != nil {
		return fmt.Errorf("get %s: %w", path, err)
	}
	if code != 0 {
		return fmt.Errorf("get %s: exited %d: %s", path, code, strings.TrimSpace(errb.String()))
	}
	want, err := strconv.ParseInt(strings.TrimSpace(sizeOut.String()), 10, 64)
	if err != nil {
		return fmt.Errorf("get %s: its size %q: %w", path, strings.TrimSpace(sizeOut.String()), err)
	}
	f, err := os.CreateTemp(filepath.Dir(local), ".daytona-get-*")
	if err != nil {
		return fmt.Errorf("get %s: %w", path, err)
	}
	defer os.Remove(f.Name()) // gone once renamed; else the partial copy
	cw := &countWriter{w: f}
	code, err = p.c.run(ctx, id, []string{"cat", path}, pool.ExecOpts{Stdout: cw, Stderr: &errb}, encBase64)
	if cerr := f.Close(); err == nil && cerr != nil {
		err = cerr
	}
	switch {
	case err != nil:
		return fmt.Errorf("get %s to %s: %w", path, local, err)
	case code != 0:
		return fmt.Errorf("get %s: exited %d: %s", path, code, strings.TrimSpace(errb.String()))
	case cw.n != want:
		return fmt.Errorf("get %s: %d bytes came of %d", path, cw.n, want)
	}
	if err := os.Rename(f.Name(), local); err != nil {
		return fmt.Errorf("get %s to %s: %w", path, local, err)
	}
	return nil
}

// countWriter counts what it passes on.
type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(b []byte) (int, error) {
	n, err := c.w.Write(b)
	c.n += int64(n)
	return n, err
}
