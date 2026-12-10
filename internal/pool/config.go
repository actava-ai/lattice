// Package pool is the data side of agent pools: the
// [pools.<name>] config, the shared volume's layout, and the records that
// pods and the laptop exchange through it. It does no I/O against Modal;
// internal/modalx does, and internal/pod runs inside the sandbox.
package pool

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/conf"
)

// LegacyApp and LegacyVolume are the defaults from before the rename.
// A pool made then keeps them, written into its section when the
// config moves (internal/legacy), since its volume holds its campaigns' work.
const (
	LegacyApp    = "fleet-pool"
	LegacyVolume = "fleet-shared"
)

// Defaults for a [pools.<name>] section. App is one name reused for every
// pool and run: the Modal workspace has a limit on deployed apps.
const (
	DefaultApp     = "lattice-pool"
	DefaultVolume  = "lattice-shared"
	DefaultProfile = "claude"
	DefaultMax     = 100
	// ClaudeImage and ClaudeSetup are the image a claude pool gets when it
	// names neither an image nor setup lines: Node for Claude Code, and
	// Python 3 with numpy and scipy, which agents reach for to compute.
	ClaudeImage = "node:22-bookworm-slim"
	PythonSetup = "RUN apt-get update && apt-get install -y --no-install-recommends python3 python3-numpy python3-scipy && rm -rf /var/lib/apt/lists/*"
	ClaudeSetup = "RUN npm install -g @anthropic-ai/claude-code && npm cache clean --force"
	// CodexSetup adds Codex CLI to a pool's image, only for a campaign
	// that runs units on Codex.
	CodexSetup = "RUN npm install -g @openai/codex && npm cache clean --force"
	// MaxTimeout is Modal's longest sandbox lifetime.
	MaxTimeout = 24 * time.Hour
)

// BasePackages is what every provider adds to a pool's configured image:
// the pod needs tmux, agents need git and certificates, the user is the
// unprivileged one agents run as.
var BasePackages = []string{
	"RUN (command -v apt-get >/dev/null && apt-get update && apt-get install -y --no-install-recommends tmux git ca-certificates procps && rm -rf /var/lib/apt/lists/*) || (command -v apk >/dev/null && apk add --no-cache tmux git ca-certificates procps bash)",
	"RUN id " + AgentUser + " >/dev/null 2>&1 || useradd -m -s /bin/bash " + AgentUser + " || adduser -D -s /bin/bash " + AgentUser,
}

// ImageLines is the Dockerfile lines a pool's sandboxes run on its image:
// BasePackages, then its setup lines.
func (c Config) ImageLines() []string { return append(slices.Clone(BasePackages), c.Setup...) }

// Config is one pool: where its sandboxes run and what they hold.
type Config struct {
	Name string
	// Provider is where the pool's sandboxes run: "modal" (the default),
	// "daytona" or "e2b".
	Provider string
	App      string
	Image    string   // a registry image; the pod's own packages are added on top
	Setup    []string // extra Dockerfile lines run on the image (RUN npm i -g …)
	Profile  string   // what an agent runs when a spawn names no command: "claude" or "fake"
	Volume   string
	Region   string
	Secrets  []string // Modal Secret names; lattice passes names, never values
	CPU      float64
	Memory   int // MiB
	Timeout  time.Duration
	// GPU is each sandbox's GPU and WorkerGPU each campaign worker pod's,
	// in Modal's form ("H100", "H100:2"); empty for none.
	GPU, WorkerGPU string
	// PerSandbox is how many agents share one sandbox; Max caps sandboxes
	// running at once for this pool.
	PerSandbox, Max int
	// A campaign's worker pods: their size, the most agents one
	// takes (memory decides below that), and the memory an agent is
	// expected to need until the campaign has measured its own.
	WorkerCPU                           float64
	WorkerMemory, WorkerSlots, AgentMiB int
	// The laptop's box: how many of a campaign's units may run
	// here as processes under the user's own Claude login (LocalAuto, the
	// default: by memory, up to the cores less two; 0: none), and the
	// memory the user keeps for themselves.
	LocalAgents, LocalReserveMiB int
	// MaxRunning caps a campaign's attempts running at once across every
	// box (0: none): what the login's rate limit allows.
	MaxRunning int
	// E2BPlan is the E2B plan the key's team is on, "hobby" or "pro": an
	// API key cannot read its own plan's limits, so the user says it.
	E2BPlan string
}

// SyncEvery is how often a campaign's shared workspace syncs:
// pods snapshot their cells' work, the laptop refreshes pods' view of the
// volume and pushes and pulls the local box's files.
const SyncEvery = 60 * time.Second

// LocalAuto is local_agents = "auto".
const LocalAuto = -1

// DefaultLocalReserveMiB is what the laptop keeps free for its user
// (2026-11-30 decision: "use whatever is free", 4 GB kept, and nothing
// while macOS reports memory pressure).
const DefaultLocalReserveMiB = 4096

// ParseLocal reads a local_agents value: "auto", or a count (0 is off).
func ParseLocal(v string) (int, error) {
	v = strings.TrimSpace(v)
	switch v {
	case "", "0", "off":
		return 0, nil
	case "auto":
		return LocalAuto, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("local agents %q: want auto, off or a whole number", v)
	}
	return n, nil
}

// Worker pod defaults, from a measured run (2026-11-30: 24 Haiku agents in
// one sandbox finished together on 2 CPUs; an agent's process tree, tools
// included, held 646 MiB at the median and 1,081 MiB at the 90th
// percentile).
const (
	DefaultWorkerCPU    = 2
	DefaultWorkerMemory = 16384
	DefaultWorkerSlots  = 32
	DefaultAgentMiB     = 1100
	// DefaultReserveMiB is what a sandbox keeps for its pod, tmux and the
	// agents' meters, which no agent is started into.
	DefaultReserveMiB = 512
)

var nameRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

// ValidName says whether s can name a pool or a pool agent: it becomes a
// Modal tag, a tmux session and a path on the volume.
func ValidName(s string) bool { return nameRE.MatchString(s) }

// Defaults is the pool name with every default filled in.
func Defaults(name string) Config {
	return Config{
		Name: name, Provider: ProviderModal, App: DefaultApp, Image: ClaudeImage, Setup: []string{PythonSetup, ClaudeSetup}, Profile: DefaultProfile, Volume: DefaultVolume,
		CPU: 1, Memory: 2048, Timeout: 12 * time.Hour, PerSandbox: 1, Max: DefaultMax,
		WorkerCPU: DefaultWorkerCPU, WorkerMemory: DefaultWorkerMemory, WorkerSlots: DefaultWorkerSlots, AgentMiB: DefaultAgentMiB,
		LocalAgents: LocalAuto, LocalReserveMiB: DefaultLocalReserveMiB,
	}
}

// Parse reads a [pools.<name>] section over the defaults.
func Parse(name string, sec map[string]conf.Value) (Config, error) {
	if !ValidName(name) {
		return Config{}, fmt.Errorf("pool %q: want lowercase letters, digits and -, starting with a letter", name)
	}
	c := Defaults(name)
	for k, dst := range map[string]*string{"app": &c.App, "image": &c.Image, "profile": &c.Profile, "volume": &c.Volume, "region": &c.Region} {
		if v := strings.TrimSpace(conf.Str(sec, k)); v != "" {
			*dst = v
		}
	}
	c.Setup = conf.List(sec, "setup")
	if c.Profile == "claude" && conf.Str(sec, "image") == "" && len(c.Setup) == 0 {
		c.Image, c.Setup = ClaudeImage, []string{PythonSetup, ClaudeSetup}
	}
	c.Secrets = conf.List(sec, "secrets")
	var err error
	if c.CPU, err = floatKey(sec, "cpu", c.CPU); err != nil {
		return Config{}, fmt.Errorf("pool %s: %w", name, err)
	}
	if c.WorkerCPU, err = floatKey(sec, "worker_cpu", c.WorkerCPU); err != nil {
		return Config{}, fmt.Errorf("pool %s: %w", name, err)
	}
	for k, dst := range map[string]*int{"memory": &c.Memory, "per_sandbox": &c.PerSandbox, "max": &c.Max,
		"worker_memory": &c.WorkerMemory, "worker_slots": &c.WorkerSlots, "agent_mib": &c.AgentMiB, "local_reserve_mib": &c.LocalReserveMiB} {
		if *dst, err = intKey(sec, k, *dst); err != nil {
			return Config{}, fmt.Errorf("pool %s: %w", name, err)
		}
	}
	if v := strings.TrimSpace(conf.Str(sec, "max_running")); v != "" {
		if c.MaxRunning, err = intKey(sec, "max_running", 0); err != nil {
			return Config{}, fmt.Errorf("pool %s: %w", name, err)
		}
	}
	if v := strings.TrimSpace(conf.Str(sec, "local_agents")); v != "" {
		if c.LocalAgents, err = ParseLocal(v); err != nil {
			return Config{}, fmt.Errorf("pool %s: %w", name, err)
		}
	}
	if err := c.parseGPUs(sec); err != nil {
		return Config{}, fmt.Errorf("pool %s: %w", name, err)
	}
	if err := c.parseProvider(sec); err != nil {
		return Config{}, fmt.Errorf("pool %s: %w", name, err)
	}
	if v := strings.TrimSpace(conf.Str(sec, "timeout")); v != "" {
		d, ok := conf.Dur(sec, "timeout")
		if !ok || d <= 0 || d > MaxTimeout {
			return Config{}, fmt.Errorf("pool %s: timeout %q: want a duration up to 24h", name, v)
		}
		c.Timeout = d
	}
	return c, nil
}

// The providers a pool can name; poolctl's provider table has an
// entry for each.
const (
	ProviderModal   = "modal"
	ProviderDaytona = "daytona"
	ProviderE2B     = "e2b"
)

// Providers lists them, the default first.
var Providers = []string{ProviderModal, ProviderDaytona, ProviderE2B}

// The E2B plans an e2b_plan may name.
const (
	E2BHobby = "hobby"
	E2BPro   = "pro"
)

// parseProvider reads provider. Daytona refuses a GPU: a GPU sandbox there
// cannot attach a volume, and every pool sandbox mounts the shared one.
// E2B has no GPU sandboxes, and needs e2b_plan.
func (c *Config) parseProvider(sec map[string]conf.Value) error {
	if v := strings.TrimSpace(conf.Str(sec, "provider")); v != "" {
		if !slices.Contains(Providers, v) {
			return fmt.Errorf("provider %q: want one of %s", v, strings.Join(Providers, ", "))
		}
		c.Provider = v
	}
	if c.Provider == ProviderDaytona {
		for _, k := range [][2]string{{"gpu", c.GPU}, {"worker_gpu", c.WorkerGPU}} {
			if k[1] != "" {
				return fmt.Errorf("%s %q: a GPU sandbox cannot attach a volume on Daytona, so a Daytona pool has no GPUs", k[0], k[1])
			}
		}
	}
	if c.Provider == ProviderE2B {
		return c.parseE2B(sec)
	}
	return nil
}

// parseE2B reads e2b_plan, which an E2B pool must name, and refuses a GPU.
func (c *Config) parseE2B(sec map[string]conf.Value) error {
	for _, k := range [][2]string{{"gpu", c.GPU}, {"worker_gpu", c.WorkerGPU}} {
		if k[1] != "" {
			return fmt.Errorf("%s %q: E2B has no GPU sandboxes, so an E2B pool has no GPUs", k[0], k[1])
		}
	}
	v := strings.ToLower(strings.TrimSpace(conf.Str(sec, "e2b_plan")))
	if v != E2BHobby && v != E2BPro {
		return fmt.Errorf("e2b_plan %q: an E2B pool names its plan, %q or %q (an E2B key cannot read its own plan's limits)", v, E2BHobby, E2BPro)
	}
	c.E2BPlan = v
	return nil
}

// gpuRE is Modal's GPU form: a type, then an optional :count.
var gpuRE = regexp.MustCompile(`^[A-Za-z0-9-]+(?::([0-9]+))?$`)

// gpuCount is how many GPUs v asks for: its count, 1 without one, and 0
// when v is not in Modal's form or its count is below 1.
func gpuCount(v string) int {
	m := gpuRE.FindStringSubmatch(v)
	switch {
	case m == nil:
		return 0
	case m[1] == "":
		return 1
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n < 1 {
		return 0
	}
	return n
}

// parseGPUs reads gpu and worker_gpu. A worker pod with GPUs takes one
// agent per GPU unless worker_slots says otherwise, and the laptop, which
// has no such GPU, runs no units unless local_agents says otherwise.
func (c *Config) parseGPUs(sec map[string]conf.Value) error {
	for _, k := range []struct {
		key string
		dst *string
	}{{"gpu", &c.GPU}, {"worker_gpu", &c.WorkerGPU}} {
		v := strings.TrimSpace(conf.Str(sec, k.key))
		if v == "" {
			continue
		}
		if gpuCount(v) < 1 {
			return fmt.Errorf("%s %q: want a GPU type such as H100, or H100:2", k.key, v)
		}
		*k.dst = v
	}
	if c.WorkerGPU == "" {
		return nil
	}
	if strings.TrimSpace(conf.Str(sec, "worker_slots")) == "" {
		c.WorkerSlots = gpuCount(c.WorkerGPU)
	}
	if strings.TrimSpace(conf.Str(sec, "local_agents")) == "" {
		c.LocalAgents = 0
	}
	return nil
}

func intKey(sec map[string]conf.Value, k string, def int) (int, error) {
	v := strings.TrimSpace(conf.Str(sec, k))
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%s %q: want a whole number >= 1", k, v)
	}
	return n, nil
}

func floatKey(sec map[string]conf.Value, k string, def float64) (float64, error) {
	v := strings.TrimSpace(conf.Str(sec, k))
	if v == "" {
		return def, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f <= 0 {
		return 0, fmt.Errorf("%s %q: want a number > 0", k, v)
	}
	return f, nil
}

// Expand names n agents from base: base itself for n <= 1, else
// base-001 … base-<n>, zero-padded to at least three digits.
func Expand(base string, n int) []string {
	if n <= 1 {
		return []string{base}
	}
	w := max(3, len(strconv.Itoa(n)))
	out := make([]string, n)
	for i := range n {
		out[i] = fmt.Sprintf("%s-%0*d", base, w, i+1)
	}
	return out
}
