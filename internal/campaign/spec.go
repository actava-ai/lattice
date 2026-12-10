// Package campaign is lattice as the orchestrator of a pool:
// a campaign file lists units with their dependencies and
// retries, a scheduler decides what starts next, and an append-only event
// log holds the state, so a campaign resumes after the laptop restarts.
// It decides; cmd/lattice's runner acts through internal/poolctl.
package campaign

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/conf"
	"github.com/actava-ai/lattice/internal/pool"
)

// DefaultRetries is how many times a failed unit is run again.
const DefaultRetries = 2

// Unit is one piece of work: a shell line (Cmd) or a goal for the pool's
// agent (Goal), started once every unit in Needs is done.
type Unit struct {
	ID      string
	Group   string // the [unit.<group>] it came from; ID itself when count is 1
	Item    string // its item, when its group lists items ("ledger"); "" else
	Cmd     string
	Goal    string
	Needs   []string
	Retries int
	Budget  float64 // USD cap for one attempt of a goal unit; 0: none
	// Tool is the agent CLI a goal unit runs: ToolClaude, or ToolCodex
	// only when the campaign file asks for it. Model is its
	// model; "" is the tool's default.
	Tool, Model string
	// Peers is whether the unit may read its peers' work while it runs
	// (PeersRead) or works on its own (PeersIndependent); the
	// finished and headlines values limit what the findings board shows it.
	Peers string
	// Time and TimeMax are an attempt's soft and hard time limits (unit_time,
	// unit_time_max; 0: none).
	Time, TimeMax time.Duration
}

// What a unit may read of its peers while it runs. Independent
// is the default: units that read each other converge early, and a lattice
// of the same answer is no lattice. Units with needs read their inputs once
// those have finished, either way.
const (
	PeersIndependent = "independent"
	PeersRead        = "read"
	// A unit sees its peers' findings on the board (lattice pod board):
	// once the peer's unit has finished, or only as headlines.
	PeersFinished  = "finished"
	PeersHeadlines = "headlines"
)

func parsePeers(v, def string) (string, error) {
	switch v = strings.TrimSpace(v); v {
	case "":
		return def, nil
	case PeersIndependent, PeersRead, PeersFinished, PeersHeadlines:
		return v, nil
	}
	return "", fmt.Errorf("peers %q: want %s, %s, %s or %s", v, PeersIndependent, PeersRead, PeersFinished, PeersHeadlines)
}

// Spec is a campaign file:
//
//	[campaign]
//	pool = "science"
//	name = "lr-sweep"        # a short name the dashboard shows (name.go)
//	retries = "2"            # default for every unit
//	on_fail = "stop"         # or "skip": a failed unit's dependents run anyway
//	budget_usd = "20"        # stop starting units past this (spent + running at their cap)
//	unit_budget_usd = "0.5"  # cap per goal-unit attempt (claude --max-budget-usd)
//	model = "sonnet"         # claude --model for Claude goal units
//	tool = "claude"          # the default; "codex" runs goal units on Codex CLI
//	codex_model = "gpt-5.5"  # codex --model for Codex goal units
//	slots = "8"              # agents per worker pod (default: the pool's per_sandbox)
//	pods = "99"              # worker pods at most (default: the pool's max, less the hub)
//	local = "off"            # units on this laptop too: auto, off or a count (default: the pool's local_agents, auto)
//	peers = "independent"    # or "read": units may read peers' work while they run (also per [unit.x])
//	preflight = { imports = ["numpy"], paths = ["/lattice/data"], writes = ["/lattice/out"] } # checked in one worker sandbox first
//	unit_time = "120m"       # and unit_time_max, pause_on_fail, pause_on_fail_rate, fail_burst: see Watch
//	[unit.fetch]
//	cmd = "curl … > $LATTICE_UNIT_DIR/data.csv"
//	[unit.fit]
//	count = "100"            # fit-001 … fit-100; {i} in goal or cmd is the number
//	goal = "fit model {i} to ../fetch/data.csv"
//	needs = ["fetch"]
//	[unit.lens]
//	items = ["AAPL", "MSFT"] # one unit per item (lens-001, lens-002); {item} is its item
//	goal = "study {item}"
//	[unit.synth]
//	goal = "compare the fits"
//	needs = ["fit"]          # a group name: every unit of it
//	tool = "codex"           # this unit on Codex; tools = ["claude", "codex"] alternates a group's units
//	model = "gpt-5.5"        # this unit's model, for its one tool
type Spec struct {
	Pool   string
	Name   string // a short name for the dashboard; "" shows the id
	OnFail string // "stop" (default) or "skip"
	Budget float64
	Model  string
	Slots  int // 0: the pool's per_sandbox
	Pods   int // 0: the pool's max less one
	// Local is how many units may run on the laptop: nil is the
	// pool's local_agents, 0 none, pool.LocalAuto by memory.
	Local *int
	// Preflight, when the file has one, is checked in one worker sandbox
	// before any unit starts.
	Preflight *pool.Preflight
	// Watch is what the runner watches for while the campaign runs.
	Watch Watch
	Units []Unit // in dependency order
}

// Tools a goal unit can run. Claude is the default; Codex runs
// only where the campaign file names it.
const (
	ToolClaude = "claude"
	ToolCodex  = "codex"
)

func validTool(t string) bool { return t == ToolClaude || t == ToolCodex }

// UsesCodex says whether any unit runs on Codex: its boxes need the codex
// CLI.
func (s Spec) UsesCodex() bool {
	return slices.ContainsFunc(s.Units, func(u Unit) bool { return u.Goal != "" && u.Tool == ToolCodex })
}

// unitDefaults are what [campaign] gives every unit.
type unitDefaults struct {
	retries                  int
	budget                   float64
	peers, tool, claudeModel string
	codexModel               string
	time, timeMax            time.Duration
}

// Parse reads a campaign file's text.
func Parse(text string) (Spec, error) {
	d, err := conf.Parse(text)
	if err != nil {
		return Spec{}, fmt.Errorf("campaign: %w", err)
	}
	top := d["campaign"]
	s := Spec{Pool: strings.TrimSpace(conf.Str(top, "pool")), OnFail: strings.TrimSpace(conf.Str(top, "on_fail"))}
	if s.OnFail == "" {
		s.OnFail = "stop"
	}
	if s.OnFail != "stop" && s.OnFail != "skip" {
		return Spec{}, fmt.Errorf("campaign: on_fail %q: want stop or skip", s.OnFail)
	}
	if !pool.ValidName(s.Pool) {
		return Spec{}, errors.New("campaign: [campaign] pool must name a pool")
	}
	name, err := parseName(conf.Str(top, "name"))
	if err != nil {
		return Spec{}, err
	}
	s.Name = name
	retries, err := count(top, "retries", DefaultRetries)
	if err != nil {
		return Spec{}, err
	}
	s.Model = strings.TrimSpace(conf.Str(top, "model"))
	if s.Model == "" {
		s.Model = DefaultClaudeModel
	}
	unitBudget, err1 := money(top, "unit_budget_usd")
	s.Budget, err = money(top, "budget_usd")
	if err = errors.Join(err, err1); err != nil {
		return Spec{}, err
	}
	if s.Slots, err = count(top, "slots", 0); err != nil {
		return Spec{}, err
	}
	if s.Pods, err = count(top, "pods", 0); err != nil {
		return Spec{}, err
	}
	if v := strings.TrimSpace(conf.Str(top, "local")); v != "" {
		n, err := pool.ParseLocal(v)
		if err != nil {
			return Spec{}, fmt.Errorf("campaign: %w", err)
		}
		s.Local = &n
	}
	if s.Preflight, err = parsePreflight(top); err != nil {
		return Spec{}, err
	}
	if s.Watch, err = parseWatch(top); err != nil {
		return Spec{}, err
	}
	peers, err := parsePeers(conf.Str(top, "peers"), PeersIndependent)
	if err != nil {
		return Spec{}, fmt.Errorf("campaign: %w", err)
	}
	def := unitDefaults{retries: retries, budget: unitBudget, peers: peers, tool: ToolClaude,
		claudeModel: s.Model, codexModel: strings.TrimSpace(conf.Str(top, "codex_model")),
		time: s.Watch.UnitTime, timeMax: s.Watch.UnitTimeMax}
	if t := strings.TrimSpace(conf.Str(top, "tool")); t != "" {
		if !validTool(t) {
			return Spec{}, fmt.Errorf("campaign: tool %q: want claude or codex", t)
		}
		def.tool = t
	}
	groups := map[string][]Unit{}
	for name, sec := range d {
		id, ok := strings.CutPrefix(name, "unit.")
		if !ok {
			continue
		}
		us, err := parseGroup(id, sec, def)
		if err != nil {
			return Spec{}, err
		}
		groups[id] = us
	}
	if len(groups) == 0 {
		return Spec{}, errors.New("campaign: no [unit.<id>] sections")
	}
	units, err := expandNeeds(groups)
	if err != nil {
		return Spec{}, err
	}
	if s.Units, err = order(units); err != nil {
		return Spec{}, err
	}
	return s, nil
}

// DefaultClaudeModel is the model a Claude goal unit runs when the campaign
// file names none: the strongest, since a weak unit can stall
// every unit that needs it.
const DefaultClaudeModel = "opus"

// maxUnits bounds a campaign file: a typo in count cannot ask for a billion sandboxes.
const maxUnits = 100000

// parseGroup reads one [unit.<id>]: one unit, or count of them.
func parseGroup(id string, sec map[string]conf.Value, def unitDefaults) ([]Unit, error) {
	u, err := parseUnit(id, sec, def.retries)
	if err != nil {
		return nil, err
	}
	if u.Peers, err = parsePeers(conf.Str(sec, "peers"), def.peers); err != nil {
		return nil, fmt.Errorf("campaign: unit %s: %w", id, err)
	}
	if u.Budget == 0 {
		u.Budget = def.budget
	}
	if u.Time, u.TimeMax, err = unitTimes(id, sec, def); err != nil {
		return nil, err
	}
	tools, model, err := unitTools(id, sec, def)
	if err != nil {
		return nil, err
	}
	items := conf.List(sec, "items")
	n, err := groupSize(id, sec, items)
	if err != nil {
		return nil, err
	}
	u.Group = id
	pick := func(i int) Unit { // the i-th unit's tool, alternating over tools
		v := u
		if v.Goal != "" {
			v.Tool, v.Model = tools[i%len(tools)], model
			if v.Model == "" {
				v.Model = def.claudeModel
				if v.Tool == ToolCodex {
					v.Model = def.codexModel
				}
			}
		}
		return v
	}
	if n == 1 && items == nil && !strings.Contains(u.Goal+u.Cmd, "{i}") {
		return []Unit{pick(0)}, nil
	}
	w := max(3, len(strconv.Itoa(n)))
	out := make([]Unit, n)
	for i := range n {
		v := pick(i)
		num := fmt.Sprintf("%0*d", w, i+1)
		fill := func(s string) string {
			if items != nil {
				s = strings.ReplaceAll(s, "{item}", items[i])
			}
			return strings.ReplaceAll(s, "{i}", num)
		}
		v.ID = id + "-" + num
		if items != nil {
			v.Item = items[i]
		}
		v.Goal, v.Cmd = fill(u.Goal), fill(u.Cmd)
		v.Needs = slices.Clone(u.Needs)
		out[i] = v
	}
	return out, nil
}

// groupSize is how many units a group makes: count, else one per item in
// items (both given must agree), else one. {item} needs items: a unit
// told "your item is {item}" must never read those words.
func groupSize(id string, sec map[string]conf.Value, items []string) (int, error) {
	n, err := count(sec, "count", 0)
	switch {
	case err != nil:
		return 0, fmt.Errorf("campaign: unit %s: count: want 1 to %d", id, maxUnits)
	case items == nil && strings.Contains(conf.Str(sec, "goal")+conf.Str(sec, "cmd"), "{item}"):
		return 0, fmt.Errorf("campaign: unit %s: {item} needs items = [...]", id)
	case items != nil && len(items) == 0:
		return 0, fmt.Errorf("campaign: unit %s: items is empty", id)
	case items != nil && n > 0 && n != len(items):
		return 0, fmt.Errorf("campaign: unit %s: count %d but %d items: give one, or make them agree", id, n, len(items))
	case items != nil:
		n = len(items)
	case n == 0 && strings.TrimSpace(conf.Str(sec, "count")) == "":
		n = 1
	}
	if n < 1 || n > maxUnits {
		return 0, fmt.Errorf("campaign: unit %s: count: want 1 to %d", id, maxUnits)
	}
	return n, nil
}

// unitTools is the tools a group's units take turns on (one, unless
// tools lists several) and its own model, if it names one.
func unitTools(id string, sec map[string]conf.Value, def unitDefaults) ([]string, string, error) {
	tools := conf.List(sec, "tools")
	if t := strings.TrimSpace(conf.Str(sec, "tool")); t != "" {
		if len(tools) > 0 {
			return nil, "", fmt.Errorf("campaign: unit %s: give tool or tools, not both", id)
		}
		tools = []string{t}
	}
	if len(tools) == 0 {
		tools = []string{def.tool}
	}
	for _, t := range tools {
		if !validTool(t) {
			return nil, "", fmt.Errorf("campaign: unit %s: tool %q: want claude or codex", id, t)
		}
	}
	model := strings.TrimSpace(conf.Str(sec, "model"))
	if model != "" && len(tools) > 1 {
		return nil, "", fmt.Errorf("campaign: unit %s: model names one tool's model; with tools, set model and codex_model on [campaign]", id)
	}
	return tools, model, nil
}

// expandNeeds turns a need that names a group into all its units.
func expandNeeds(groups map[string][]Unit) (map[string]Unit, error) {
	units := map[string]Unit{}
	for _, us := range groups {
		for _, u := range us {
			if _, dup := units[u.ID]; dup {
				return nil, fmt.Errorf("campaign: unit %s is defined twice", u.ID)
			}
			units[u.ID] = u
		}
	}
	for id, u := range units {
		var needs []string
		for _, n := range u.Needs {
			g, ok := groups[n]
			if !ok {
				needs = append(needs, n) // a single unit id; order checks it exists
				continue
			}
			for _, gu := range g {
				needs = append(needs, gu.ID)
			}
		}
		u.Needs = needs
		units[id] = u
	}
	return units, nil
}

func money(sec map[string]conf.Value, k string) (float64, error) {
	v := strings.TrimSpace(conf.Str(sec, k))
	if v == "" {
		return 0, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f < 0 {
		return 0, fmt.Errorf("campaign: %s %q: want dollars >= 0", k, v)
	}
	return f, nil
}

func parseUnit(id string, sec map[string]conf.Value, retries int) (Unit, error) {
	if !pool.ValidName(id) || len(id) > 24 {
		return Unit{}, fmt.Errorf("campaign: unit %q: want lowercase letters, digits and -, at most 24", id)
	}
	u := Unit{ID: id, Cmd: strings.TrimSpace(conf.Str(sec, "cmd")), Goal: strings.TrimSpace(conf.Str(sec, "goal")), Needs: conf.List(sec, "needs")}
	if (u.Cmd == "") == (u.Goal == "") {
		return Unit{}, fmt.Errorf("campaign: unit %s: give exactly one of cmd or goal", id)
	}
	var err error
	if u.Retries, err = count(sec, "retries", retries); err != nil {
		return Unit{}, fmt.Errorf("campaign: unit %s: %w", id, err)
	}
	if u.Budget, err = money(sec, "budget_usd"); err != nil {
		return Unit{}, fmt.Errorf("campaign: unit %s: %w", id, err)
	}
	return u, nil
}

func count(sec map[string]conf.Value, k string, def int) (int, error) {
	v := strings.TrimSpace(conf.Str(sec, k))
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("campaign: %s %q: want a whole number >= 0", k, v)
	}
	return n, nil
}

// order sorts units so each comes after what it needs, ties by id, and
// refuses an unknown dependency or a cycle.
func order(units map[string]Unit) ([]Unit, error) {
	ids := make([]string, 0, len(units))
	for id, u := range units {
		for _, n := range u.Needs {
			if _, ok := units[n]; !ok {
				return nil, fmt.Errorf("campaign: unit %s needs unknown unit %q", id, n)
			}
		}
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var out []Unit
	placed := map[string]bool{}
	for len(out) < len(units) {
		progress := false
		for _, id := range ids {
			u := units[id]
			if placed[id] || !allIn(u.Needs, placed) {
				continue
			}
			out, placed[id], progress = append(out, u), true, true
		}
		if !progress {
			return nil, errors.New("campaign: the units' needs form a cycle")
		}
	}
	return out, nil
}

func allIn(ids []string, set map[string]bool) bool {
	for _, id := range ids {
		if !set[id] {
			return false
		}
	}
	return true
}

// parsePreflight reads [campaign] preflight = { imports = [...], paths =
// [...], writes = [...] }; nil when the file has none.
func parsePreflight(top map[string]conf.Value) (*pool.Preflight, error) {
	if _, ok := top["preflight"]; !ok {
		return nil, nil
	}
	m := conf.Map(top, "preflight")
	if m == nil {
		return nil, errors.New(`campaign: preflight: want { imports = ["module"], paths = ["/path"], writes = ["/dir"] }`)
	}
	pf := &pool.Preflight{}
	for k, v := range m {
		l, ok := conf.ListOf(v)
		switch {
		case !ok:
			return nil, fmt.Errorf("campaign: preflight %s: want a list such as [\"a\", \"b\"]", k)
		case k == "imports":
			pf.Imports = l
		case k == "paths":
			pf.Paths = l
		case k == "writes":
			pf.Writes = l
		default:
			return nil, fmt.Errorf("campaign: preflight %s: want imports, paths or writes", k)
		}
	}
	if err := pf.Validate(); err != nil {
		return nil, fmt.Errorf("campaign: %w", err)
	}
	return pf, nil
}
