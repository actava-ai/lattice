package pool

import (
	"cmp"
	"slices"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
)

// States a pool agent can be in. Done and Failed are a command that
// exited (0 or not); an interactive agent is Working, Idle or Waiting.
const (
	Starting = "starting"
	Working  = "working"
	Idle     = "idle"
	Waiting  = "waiting"
	Error    = "error" // alive, but its screen shows an error
	Done     = "done"
	Failed   = "failed"
	Lost     = "lost" // the laptop's verdict: its sandbox is gone and it never finished
)

// Status is /lattice/agents/<name>/status.json, written by the pod.
type Status struct {
	Name     string    `json:"name"`
	Pool     string    `json:"pool"`
	Sandbox  string    `json:"sandbox"`
	State    string    `json:"state"`
	Line     string    `json:"line,omitempty"` // the last non-empty line on the agent's screen
	Since    time.Time `json:"since"`          // when State last changed
	Updated  time.Time `json:"updated"`
	Exit     *int      `json:"exit,omitempty"`
	SpendUSD float64   `json:"spend_usd,omitempty"`
	Campaign string    `json:"campaign,omitempty"`
	Unit     string    `json:"unit,omitempty"`
	Attempt  int       `json:"attempt,omitempty"`
	// MemMiB is the agent's process tree's resident memory at the last
	// reading, PeakMiB the most it has held.
	MemMiB  int `json:"mem_mib,omitempty"`
	PeakMiB int `json:"peak_mib,omitempty"`
	// What runs under the agent, read where the pod can read
	// its processes (Watched; a Linux box, not the Mac): CPUPct is the CPU
	// of its work over the last tick, in percent of one core (340 is 3.4
	// cores), the agent's own CLI and the shells above it left out; Kids
	// counts its work's processes that are not shells; Top is the busiest
	// one's command line; GPUPct and GPUMiB are the GPU its tree uses, from
	// nvidia-smi, on a box with one; BusyAt is when its work last used 1%
	// or more of a core or a GPU.
	Watched bool      `json:"watched,omitempty"`
	CPUPct  int       `json:"cpu_pct,omitempty"`
	Kids    int       `json:"kids,omitempty"`
	Top     string    `json:"top,omitempty"`
	GPUPct  int       `json:"gpu_pct,omitempty"`
	GPUMiB  int       `json:"gpu_mib,omitempty"`
	BusyAt  time.Time `json:"busy_at,omitzero"`
	// NoAnswer says a unit's command exited 0 leaving no Markdown file of
	// its own in its folder: no summary.md. Answered
	// says it left one. Neither is set for an agent that is not a unit,
	// one that failed, or a folder its pod could not read.
	NoAnswer bool `json:"no_answer,omitempty"`
	Answered bool `json:"answered,omitempty"`
	// Quota is the newest reading of the allowance of the account the
	// agent runs under, as its tool gave it; absent when it gave
	// none.
	Quota *accounts.Reading `json:"quota,omitempty"`
}

// SteerFile is the note a unit's agent is told to read, in its folder:
// what the person running the campaign said to it. It is not the unit's
// answer.
const SteerFile = "steer.md"

// Mem is a box's memory as its pod reads it, in MiB: LimitMiB is
// what it may use (a sandbox's requested memory, or the laptop's RAM),
// UsedMiB what is in use, and Pressure that the system says it is short.
type Mem struct {
	LimitMiB int  `json:"limit_mib,omitempty"`
	UsedMiB  int  `json:"used_mib,omitempty"`
	Pressure bool `json:"pressure,omitempty"`
	// ReserveMiB is what the box keeps free: DefaultReserveMiB in a
	// sandbox, what the user keeps for themselves on the laptop.
	ReserveMiB int `json:"reserve_mib,omitempty"`
}

// Free is the memory left above the box's reserve, in MiB; zero under
// pressure or when nothing is known.
func (m Mem) Free() int {
	if m.Pressure || m.LimitMiB <= 0 {
		return 0
	}
	reserve := m.ReserveMiB
	if reserve == 0 {
		reserve = DefaultReserveMiB
	}
	return max(0, m.LimitMiB-m.UsedMiB-reserve)
}

// Finished says whether the agent's command has exited.
func (s Status) Finished() bool { return s.State == Done || s.State == Failed || s.State == Lost }

// NeedsYou says whether the overview should show the agent as its own
// tile: everything else is counted on the pool's tile.
func (s Status) NeedsYou() bool {
	return s.State == Waiting || s.State == Error || s.State == Failed || s.State == Lost
}

// Agent is one agent in a sandbox's spec.
type Agent struct {
	Name     string            `json:"name"`
	Argv     []string          `json:"argv"`               // run as the agent user in its own tmux session
	Patterns string            `json:"patterns,omitempty"` // lattice's status pattern set for its screen (claude, fake)
	Prompt   string            `json:"prompt,omitempty"`   // pasted once the agent's screen settles
	Dir      string            `json:"dir,omitempty"`      // default WorkDir(Name)
	Env      map[string]string `json:"env,omitempty"`
	Campaign string            `json:"campaign,omitempty"`
	Unit     string            `json:"unit,omitempty"`
	Attempt  int               `json:"attempt,omitempty"`
	Peers    string            `json:"peers,omitempty"` // what of its peers' findings a unit sees (LATTICE_PEERS)
}

// Spec is what one sandbox runs, handed to it at create.
type Spec struct {
	Pool    string  `json:"pool"`
	Sandbox string  `json:"sandbox"` // lattice's name for the sandbox, also its Modal tag
	Agents  []Agent `json:"agents"`
	// Worker pods stay up when their agents end and take more through
	// their inbox (`lattice pod start`), up to Slots at a time: a campaign's
	// units run in worker pods, so 10,000 units need not mean 10,000
	// sandboxes.
	Worker bool `json:"worker,omitempty"`
	Slots  int  `json:"slots,omitempty"`
	// CPU and MemoryMiB are the sandbox's size (0: the pool's); MemoryMiB is
	// also the limit its gauge counts against, since a gVisor sandbox
	// cannot read its own. AgentMiB is how big the laptop expects an agent
	// to be: the pod starts an assigned agent only when that fits.
	CPU       float64 `json:"cpu,omitempty"`
	MemoryMiB int     `json:"memory_mib,omitempty"`
	AgentMiB  int     `json:"agent_mib,omitempty"`
	// GPU is the sandbox's GPU in Modal's form, empty for none.
	GPU string `json:"gpu,omitempty"`
	// Volume is what the shared volume allows; nil is
	// FullVolume, so a spec written before it existed reads as Modal's.
	Volume *VolumeTraits `json:"volume,omitempty"`
	// Store is the hub's store a relay pool shares /lattice through
	// (VolumeTraits.Relay); nil elsewhere.
	Store *StoreRef `json:"store,omitempty"`
}

// StoreRef is how a pod reaches its pool's store: its base URL, the bearer
// token the store checks, and any headers the provider's proxy wants.
type StoreRef struct {
	URL     string            `json:"url"`
	Token   string            `json:"token"`
	Headers map[string]string `json:"headers,omitempty"`
}

// StoreTokenEnv is the store's bearer token in `lattice pod store`'s
// environment; the store refuses to start without one.
const StoreTokenEnv = "LATTICE_STORE_TOKEN"

// PodFile is /lattice/pods/<box>.json.
type PodFile struct {
	Seq     int64     `json:"seq"` // the newer of a pod's two files has the higher one
	Box     string    `json:"box"`
	Pool    string    `json:"pool"`
	Updated time.Time `json:"updated"`
	Slots   int       `json:"slots,omitempty"`
	Mem     Mem       `json:"mem,omitzero"`
	Agents  []Status  `json:"agents"`
}

// Discovery is one finding an agent flagged with `lattice pod discover`:
// /lattice/feed/<campaign or pool>/<FeedName>.
type Discovery struct {
	At         time.Time `json:"at"`
	Agent      string    `json:"agent"`
	Pool       string    `json:"pool"`
	Campaign   string    `json:"campaign,omitempty"`
	Unit       string    `json:"unit,omitempty"`
	Importance string    `json:"importance"` // "high" needs the user; "normal" is progress
	Headline   string    `json:"headline"`
	Evidence   string    `json:"evidence,omitempty"` // a path on the volume
	// ID is the record's file name; empty in old records (see FeedName).
	ID string `json:"id,omitempty"`
	// Kind is "result" (default) or "blocker".
	Kind string `json:"kind,omitempty"`
	// Target, Action and Reason make the record a change to the finding
	// Target names: Action is "retract", "replace", "dismiss" or "restore".
	Target string `json:"target,omitempty"`
	Action string `json:"action,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// High is the importance that puts a discovery in front of the user.
const High = "high"

// Msg is one mail message, /lattice/mail/<to>/<MsgName>.
type Msg struct {
	From string    `json:"from"`
	To   string    `json:"to"`
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

// Summary counts a pool's agents by state, for its overview tile.
type Summary struct {
	Pool     string         `json:"pool"`
	Agents   int            `json:"agents"`
	States   map[string]int `json:"states"`
	SpendUSD float64        `json:"spend_usd"`
}

// Summarize counts statuses by state and sums their spend.
func Summarize(pool string, sts []Status) Summary {
	s := Summary{Pool: pool, Agents: len(sts), States: map[string]int{}}
	for _, st := range sts {
		s.States[st.State]++
		s.SpendUSD += st.SpendUSD
	}
	return s
}

// SortForView puts the agents that need someone first, then by name.
func SortForView(sts []Status) {
	slices.SortFunc(sts, func(a, b Status) int {
		if a.NeedsYou() != b.NeedsYou() {
			if a.NeedsYou() {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.Name, b.Name)
	})
}
