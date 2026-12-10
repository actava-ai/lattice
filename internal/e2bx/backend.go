package e2bx

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"sync"
	"time"

	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/pool"
)

// MaxEnv is the most a pod's environment may hold, its spec and the
// cells' variables together: lattice keeps it to the cap Daytona has, as
// E2B states none.
const MaxEnv = 64 << 10

// Lease is how long a pool sandbox lives past the laptop's last use of it:
// a create sets it and Extend renews it. No sandbox may hold the user's
// key, so none can end itself; a lease ends those the laptop forgot.
const Lease = 30 * time.Minute

// The hub's size: 1 vCPU and 1 GiB, the template's own.
const (
	hubCPU    = tmplCPU
	hubMemory = tmplMemoryMiB
)

// Binary is the linux/amd64 lattice binary the laptop puts in a new hub,
// whose store is not up yet to serve it.
type Binary func() (string, error)

// Pool is one pool's sandboxes on E2B: its pool.Backend.
type Pool struct {
	Cfg   pool.Config // fitted to the plan (Fit)
	c     *Client
	plan  Plan
	notes []string
	dir   string // ~/.lattice/pools/<pool>: the hub's state
	bin   Binary

	prep     sync.Mutex
	template string // the template's id, once built
	fixed    bool   // the template is fixed-size: creates ask no size

	hubMu  sync.Mutex // one hub start at a time
	hubNow hubState   // the hub this process found or started, for the pods it starts

	mu      sync.Mutex
	cellEnv map[string]string // added to every pod started from now on
	boxes   map[string]*box   // what this process knows of each sandbox, by id
}

// box is what a sandbox's calls need: envd's token and domain, the hub's
// traffic token, and its lease.
type box struct {
	token, domain, traffic string
	role                   string
	started                time.Time
	ends                   time.Time // when its lease ends, as last set or listed
}

var (
	_ pool.Backend = (*Pool)(nil)
	_ pool.Leaser  = (*Pool)(nil)
	_ pool.Aged    = (*Pool)(nil)
)

// Open reads the key, checks it, and fits cfg to its plan. The template
// is built on the first sandbox; bin is the binary a new hub gets.
func Open(ctx context.Context, cfg pool.Config, home string, bin Binary) (*Pool, error) {
	key, _, err := Key(home)
	if err != nil {
		return nil, err
	}
	return open(ctx, NewClient(key), cfg, filepath.Join(home, "pools", cfg.Name), bin)
}

func open(ctx context.Context, c *Client, cfg pool.Config, dir string, bin Binary) (*Pool, error) {
	p := &Pool{c: c, dir: dir, bin: bin, boxes: map[string]*box{}}
	var err error
	if p.Cfg, p.notes, err = Fit(cfg); err != nil {
		return nil, fmt.Errorf("pool %s: %w", cfg.Name, err)
	}
	p.plan, _ = PlanOf(p.Cfg) // Fit has refused a config without one
	if err := c.check(ctx); err != nil {
		return nil, fmt.Errorf("pool %s: %w", cfg.Name, err)
	}
	return p, nil
}

// Fitted is the pool's config as fitted to the plan, and a note for each
// value lowered.
func (p *Pool) Fitted() (pool.Config, []string) { return p.Cfg, p.notes }

// Close does nothing: no call outlives its caller.
func (p *Pool) Close() {}

// Volume is the relay's: each sandbox's /lattice is its own disk, shared
// through the hub's store.
func (p *Pool) Volume() pool.VolumeTraits { return pool.RelayVolume }

// RefreshHub does nothing: the hub's copy is the authority.
func (p *Pool) RefreshHub(context.Context, string) error { return nil }

// SetCellEnv gives every pod started from now on env.
func (p *Pool) SetCellEnv(_ context.Context, env map[string]string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cellEnv = maps.Clone(env)
	return nil
}

// prepare builds the pool's template, once: a resizable one, or for a
// team E2B does not let resize, a fixed one at the pods' size, which the
// hub then has too. It returns the template's id and whether it is fixed.
func (p *Pool) prepare(ctx context.Context) (string, bool, error) {
	p.prep.Lock()
	defer p.prep.Unlock()
	if p.template != "" {
		return p.template, p.fixed, nil
	}
	tid, err := p.c.ensureTemplate(ctx, p.Cfg, size{cpu: tmplCPU, mem: tmplMemoryMiB, maxCPU: p.plan.MaxCPU, maxMem: p.plan.MaxMemoryMiB})
	fixed := errors.Is(err, errNoResize)
	if fixed {
		cpu, mem := p.fit(p.Cfg.WorkerCPU, p.Cfg.WorkerMemory)
		logx.For("e2b").Info("this E2B team has fixed-size templates: building one at the pods' size", "pool", p.Cfg.Name, "cpu", cpu, "memory_mib", mem)
		tid, err = p.c.ensureTemplate(ctx, p.Cfg, size{cpu: cpu, mem: mem})
	}
	if err != nil {
		return "", false, fmt.Errorf("pool %s: %w", p.Cfg.Name, err)
	}
	p.template, p.fixed = tid, fixed
	return tid, fixed, nil
}

// fit is a size E2B takes: whole vCPUs (at least 1), memory in the
// template's steps, both within the plan.
func (p *Pool) fit(cpu float64, mem int) (int, int) {
	c := min(max(int(math.Ceil(cpu)), 1), p.plan.MaxCPU)
	m := max(mem, tmplMemoryMiB)
	m = tmplMemoryMiB + (m-tmplMemoryMiB+memoryStep-1)/memoryStep*memoryStep
	return c, min(m, p.plan.MaxMemoryMiB)
}

// spec is one sandbox to create.
type spec struct {
	name, role string
	env        map[string]string
	cpu        float64
	mem        int
}

// life is the longest a sandbox of role lives: the hub its plan's
// longest, others the pool's timeout (Fit keeps it within the plan's).
func (p *Pool) life(role string) time.Duration {
	if role == "hub" || p.Cfg.Timeout <= 0 {
		return p.plan.MaxLife
	}
	return min(p.Cfg.Timeout, p.plan.MaxLife)
}

// body is what a create asks E2B for: s's size fitted (none from a fixed
// template, which takes only its own), the lease within the sandbox's life.
func (p *Pool) body(tid string, fixed bool, s spec) createBody {
	cpu, mem := p.fit(s.cpu, s.mem)
	if fixed {
		cpu, mem = 0, 0
	}
	return createBody{
		TemplateID: tid, Timeout: int(min(Lease, p.life(s.role)) / time.Second), CPUCount: cpu, MemoryMB: mem,
		Metadata: map[string]string{MetaPool: p.Cfg.Name, MetaRole: s.role, MetaBox: s.name},
		EnvVars:  s.env, AllowInternet: true, idempotencyKey: newKey(),
	}
}

// createTries is how many sandboxes a create makes at most: a create E2B
// failed on its side, or a sandbox whose first command could not start,
// is made once more.
const createTries = 2

// create makes sandbox s and remembers its tokens: its id.
func (p *Pool) create(ctx context.Context, s spec) (string, error) {
	tid, fixed, err := p.prepare(ctx)
	if err != nil {
		return "", err
	}
	sb, err := p.c.createSandbox(ctx, p.body(tid, fixed, s))
	if err != nil {
		return "", fmt.Errorf("pool %s: create sandbox %s: %w", p.Cfg.Name, s.name, err)
	}
	now := time.Now()
	p.mu.Lock()
	p.boxes[sb.SandboxID] = &box{token: sb.EnvdAccessToken, domain: deref(sb.Domain), traffic: deref(sb.TrafficAccessToken), role: s.role, started: now,
		ends: now.Add(min(Lease, p.life(s.role)))}
	p.mu.Unlock()
	return sb.SandboxID, nil
}

// createAnd makes sandbox s and runs then on it; a sandbox then fails on
// is killed, and made once more.
func (p *Pool) createAnd(ctx context.Context, s spec, then func(id string) error) (string, error) {
	for try := 1; ; try++ {
		id, err := p.create(ctx, s)
		if err == nil {
			if err = then(id); err != nil {
				err = p.discard(ctx, id, err)
			}
		}
		if err == nil || try >= createTries || ctx.Err() != nil || errors.Is(err, ErrUnauthorized) {
			return id, err
		}
		logx.For("e2b").Warn("a new sandbox failed; making another", "pool", p.Cfg.Name, "box", s.name, "err", err)
	}
}

// discard kills sandbox id, made but not usable, so it does not run on
// unrecorded until its lease ends. It returns cause, with the kill's
// failure when there is one.
func (p *Pool) discard(ctx context.Context, id string, cause error) error {
	p.forget(id)
	if err := p.c.deleteSandbox(context.WithoutCancel(ctx), id); err != nil {
		return errors.Join(cause, err)
	}
	return cause
}

func (p *Pool) forget(id string) {
	p.mu.Lock()
	delete(p.boxes, id)
	p.mu.Unlock()
}

// envdOf is sandbox id's envd: from what this process knows of it, else
// read once (GET /sandboxes/{id}): a list gives no envd token.
func (p *Pool) envdOf(ctx context.Context, id string) (envd, error) {
	p.mu.Lock()
	b, ok := p.boxes[id]
	var e envd
	if ok {
		e = envd{id: id, token: b.token, domain: b.domain}
	}
	p.mu.Unlock()
	if ok && e.token != "" {
		return e, nil
	}
	b, err := p.learn(ctx, id)
	if err != nil {
		return envd{}, err
	}
	return envd{id: id, token: b.token, domain: b.domain}, nil
}

// learn reads sandbox id and remembers it.
func (p *Pool) learn(ctx context.Context, id string) (*box, error) {
	sb, err := p.c.getSandbox(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("pool %s: sandbox %s: %w", p.Cfg.Name, id, err)
	}
	b := &box{token: sb.EnvdAccessToken, domain: deref(sb.Domain), role: sb.Metadata[MetaRole], started: sb.StartedAt, ends: sb.EndAt}
	p.mu.Lock()
	if old, ok := p.boxes[id]; ok {
		b.traffic = old.traffic
	}
	p.boxes[id] = b
	p.mu.Unlock()
	return b, nil
}

// note keeps what a list says of the pool's sandboxes: their start, role
// and lease end, so Extend needs no read of each.
func (p *Pool) note(all []listed) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, sb := range all {
		b, ok := p.boxes[sb.SandboxID]
		if !ok {
			b = &box{}
			p.boxes[sb.SandboxID] = b
		}
		b.role, b.started = sb.Metadata[MetaRole], sb.StartedAt
		if !sb.EndAt.IsZero() {
			b.ends = sb.EndAt
		}
	}
}

// StartCheck starts a sandbox of a worker pod's size that runs nothing,
// for checks to exec in; the caller terminates it.
func (p *Pool) StartCheck(ctx context.Context) (string, error) {
	return p.create(ctx, spec{name: pool.CheckBox, role: "check", cpu: p.Cfg.WorkerCPU, mem: p.Cfg.WorkerMemory})
}

// Running is the set of the pool's running sandboxes.
func (p *Pool) Running(ctx context.Context) (map[string]bool, error) {
	all, err := p.c.listSandboxes(ctx, map[string]string{MetaPool: p.Cfg.Name})
	if err != nil {
		return nil, fmt.Errorf("pool %s: %w", p.Cfg.Name, err)
	}
	p.note(all)
	out := make(map[string]bool, len(all))
	for _, sb := range all {
		out[sb.SandboxID] = true
	}
	return out, nil
}

// Idle is the pool's hubs and whether any other of its sandboxes runs.
func (p *Pool) Idle(ctx context.Context) (hubs []string, busy bool, err error) {
	all, err := p.c.listSandboxes(ctx, map[string]string{MetaPool: p.Cfg.Name})
	if err != nil {
		return nil, false, fmt.Errorf("pool %s: %w", p.Cfg.Name, err)
	}
	p.note(all)
	for _, sb := range all {
		if sb.Metadata[MetaRole] == "hub" {
			hubs = append(hubs, sb.SandboxID)
		} else {
			busy = true
		}
	}
	return hubs, busy, nil
}

// Terminate kills sandbox id; one already gone is not an error.
func (p *Pool) Terminate(ctx context.Context, id string) error {
	p.forget(id)
	p.hubMu.Lock()
	if p.hubNow.ID == id {
		p.hubNow = hubState{}
	}
	p.hubMu.Unlock()
	if err := p.c.deleteSandbox(ctx, id); err != nil {
		return fmt.Errorf("pool %s: %w", p.Cfg.Name, err)
	}
	return nil
}

// Exec runs argv in sandbox id as root; with o.PTY, on a terminal, so
// `lattice pool attach` works.
func (p *Pool) Exec(ctx context.Context, id string, argv []string, o pool.ExecOpts) (int, error) {
	e, err := p.envdOf(ctx, id)
	if err != nil {
		return -1, err
	}
	return p.c.exec(ctx, e, argv, nil, execIO{pty: o.PTY, stdin: o.Stdin, stdout: o.Stdout, stderr: o.Stderr})
}
