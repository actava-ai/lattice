package pool

// The provider seam: poolctl drives a Backend, and
// each sandbox provider's package (internal/modalx, internal/daytonax,
// internal/e2bx) implements it. The pod and
// poolctl choose how to write the shared volume from its VolumeTraits.

import (
	"context"
	"io"
	"strings"
	"time"
)

// Backend is one pool's sandboxes on a provider, as the laptop drives them.
type Backend interface {
	// Hub finds or starts the pool's hub sandbox, the laptop's way to read
	// and write the volume, and returns its id.
	Hub(ctx context.Context) (string, error)
	// StartPod starts a sandbox that runs `lattice pod run` on p.Spec.
	StartPod(ctx context.Context, box string, p PodStart) (string, error)
	// StartCheck starts a sandbox shaped as a worker pod that runs nothing,
	// for checks to exec in; the caller terminates it.
	StartCheck(ctx context.Context) (string, error)
	// Running is the set of the pool's running sandbox ids.
	Running(ctx context.Context) (map[string]bool, error)
	// Idle is the pool's hub sandboxes and whether any other of its
	// sandboxes still runs.
	Idle(ctx context.Context) (hubs []string, busy bool, err error)
	// Terminate stops one sandbox; one already ended is not an error.
	Terminate(ctx context.Context, id string) error
	// Exec runs argv in sandbox id and returns its exit code.
	Exec(ctx context.Context, id string, argv []string, o ExecOpts) (int, error)
	// Put copies a local file to path in sandbox id (the hub: onto the
	// volume) and commits it; Get copies path in sandbox id to a local file.
	Put(ctx context.Context, id, local, path string) error
	Get(ctx context.Context, id, path, local string) error
	// Refresh makes sandbox id see what others wrote to the volume;
	// RefreshHub does it for the hub before a read. Callers skip both when
	// Volume().NeedsRefresh is false.
	Refresh(ctx context.Context, id string) error
	RefreshHub(ctx context.Context, hub string) error
	// SetCellEnv gives every pod sandbox started from now on env.
	SetCellEnv(ctx context.Context, env map[string]string) error
	// Volume is what the shared volume allows.
	Volume() VolumeTraits
	Close()
}

// Leaser is a Backend whose sandboxes end at a short lease unless the
// laptop extends it while it still uses them (E2B: no sandbox may hold the
// user's key, so none can end itself). poolctl calls Extend on its rounds
// with the boxes it uses, the hub included; it is cheap to call often, as
// a provider extends each box at most every few minutes. Modal and
// Daytona sandboxes live their whole timeout and do not implement it.
type Leaser interface {
	Extend(ctx context.Context, ids []string) error
}

// Aged is a Backend that knows when a sandbox it found or started began:
// an E2B sandbox ends at a fixed age, the plan's longest life, so a
// campaign on E2B Hobby counts its hour from its hub's start.
type Aged interface {
	Started(id string) (time.Time, bool)
}

// PodStart is what a pod sandbox starts with: the lattice binary on the
// volume, the pod's spec (JSON), and its size (0 or empty: the pool's).
type PodStart struct {
	Bin       string
	Spec      []byte
	CPU       float64
	MemoryMiB int
	GPU       string
}

// ExecOpts are an exec's streams; with PTY, Stdout carries stderr too.
type ExecOpts struct {
	PTY    bool
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// Box names every provider gives the sandboxes that are not pods: the hub,
// and the one `lattice pool check` starts.
const (
	HubBox   = "hub"
	CheckBox = "check"
)

// SpecEnv carries a pod's spec (JSON) into its sandbox, so the pod never
// waits for a spec file to become visible on the volume.
const SpecEnv = "LATTICE_POD_SPEC"

// PodEndURLEnv and PodEndTokenEnv are a pod's end hook, set by a provider
// whose sandbox does not end with its command (Daytona): `lattice pod end`,
// run after `lattice pod run` exits, sends DELETE to the URL with the
// token as its bearer, so the sandbox ends with its pod. Unset (Modal),
// pod end does nothing.
const (
	PodEndURLEnv   = "LATTICE_POD_END_URL"
	PodEndTokenEnv = "LATTICE_POD_END_TOKEN"
)

// VolumeTraits is what the shared volume allows; the pod and poolctl
// choose how to write from it.
type VolumeTraits struct {
	Rename bool `json:"rename"`
	Append bool `json:"append"`
	Chmod  bool `json:"chmod"`
	// NeedsRefresh: a sandbox sees others' writes only after a refresh,
	// and a write is committed with sync (Modal). False: writes show on
	// their own once a file is closed.
	NeedsRefresh bool `json:"needs_refresh"`
	// Relay: there is no shared volume. Each sandbox keeps its own
	// /lattice on local disk; the hub serves the real one as a store
	// (Spec.Store), and a pod's commit is a push to it and its refresh a
	// push then a pull. Absent is false (Modal, Daytona).
	Relay bool `json:"relay,omitempty"`
}

// RelayVolume is a pool without a shared volume, shared through the
// hub's store: /lattice is each sandbox's local disk, so it allows
// everything, and others' writes show only after a refresh.
var RelayVolume = VolumeTraits{Rename: true, Append: true, Chmod: true, NeedsRefresh: true, Relay: true}

// FullVolume is a volume that allows everything and needs refreshing: a
// Modal Volume, and what a spec without traits means.
var FullVolume = VolumeTraits{Rename: true, Append: true, Chmod: true, NeedsRefresh: true}

// VolumeEnv tells `lattice pod` commands run in a sandbox (an agent's
// `lattice pod mail`) what the volume allows: the traits it lacks, as
// "norename,noappend,nochmod,norefresh"; unset or empty is FullVolume.
const VolumeEnv = "LATTICE_POOL_VOLUME"

// volumeFlags pairs each trait with its word in VolumeEnv.
var volumeFlags = []struct {
	word string
	get  func(*VolumeTraits) *bool
}{
	{"norename", func(t *VolumeTraits) *bool { return &t.Rename }},
	{"noappend", func(t *VolumeTraits) *bool { return &t.Append }},
	{"nochmod", func(t *VolumeTraits) *bool { return &t.Chmod }},
	{"norefresh", func(t *VolumeTraits) *bool { return &t.NeedsRefresh }},
}

// Env is t as VolumeEnv's value: empty for FullVolume.
func (t VolumeTraits) Env() string {
	var words []string
	for _, f := range volumeFlags {
		if !*f.get(&t) {
			words = append(words, f.word)
		}
	}
	return strings.Join(words, ",")
}

// TraitsFromEnv reads a VolumeEnv value; unknown words are ignored.
func TraitsFromEnv(s string) VolumeTraits {
	t := FullVolume
	for w := range strings.SplitSeq(s, ",") {
		for _, f := range volumeFlags {
			if strings.TrimSpace(w) == f.word {
				*f.get(&t) = false
			}
		}
	}
	return t
}

// Traits is what the pod's volume allows: FullVolume for a spec that
// names none (one written before the field existed, or for Modal).
func (s Spec) Traits() VolumeTraits {
	if s.Volume == nil {
		return FullVolume
	}
	return *s.Volume
}
