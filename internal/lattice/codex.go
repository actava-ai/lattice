package lattice

import (
	"sort"
	"sync"
	"time"

	"github.com/actava-ai/lattice/internal/board"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/sessions"
	"github.com/actava-ai/lattice/internal/tools"
)

// Codex can't be given a session id at launch, so the refresher reads it
// from the rollout Codex writes for the agent's dir after the agent started.
// The files are read before the board lock and the
// ids are recorded under it.

// codexScanEvery is how often one agent's rollouts are looked for: a Codex
// that never writes one (stopped on its sign-in screen) costs a glob of a
// few dirs this often, not every poll.
const codexScanEvery = 10 * time.Second

// codexScan is the refresher's state for the lookup.
type codexScan struct {
	mu   sync.Mutex
	last map[string]time.Time // agent -> its last lookup
	// none: the last board seen had no codex agent waiting for an id, so
	// the next poll need not read the board for one. False at first, so a
	// new process looks once.
	none bool
	find sessions.CodexFinder
}

// due reports whether agent name may be looked up now, and counts it.
func (c *codexScan) due(name string, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if now.Sub(c.last[name]) < codexScanEvery {
		return false
	}
	if c.last == nil {
		c.last = map[string]time.Time{}
	}
	c.last[name] = now
	return true
}

// codexWaits reports whether a is a codex-family tmux agent with no session
// id yet.
func (f *Lattice) codexWaits(a *board.Agent) bool {
	if a.SessionID != "" || a.ACP() || a.Dir == "" {
		return false
	}
	p, ok := f.Profiles[a.Profile]
	return ok && p.Family() == tools.FamilyCodex
}

// codexSessions finds, outside the board lock, the session ids of the codex
// agents with a live pane and no id: agent -> id. The agents are taken
// oldest first and an id goes to one agent only, so two agents in one dir
// get one rollout each.
func (f *Lattice) codexSessions(alive func(string) bool, now time.Time) map[string]string {
	f.codex.mu.Lock()
	none := f.codex.none
	f.codex.mu.Unlock()
	if none {
		return nil
	}
	b := f.Store.Load()
	held := heldSessions(b)
	var waiting []*board.Agent
	for _, a := range b.Agents {
		if f.codexWaits(a) && alive(a.Name) {
			waiting = append(waiting, a)
		}
	}
	sort.Slice(waiting, func(i, j int) bool { return waiting[i].Created.Before(waiting[j].Created) })
	var found map[string]string
	for _, a := range waiting {
		if !f.codex.due(a.Name, now) {
			continue
		}
		home := sessions.CodexHome(f.agentEnv(a.Profile, f.Profiles[a.Profile]))
		id := f.codex.find.SessionID(home, a.Dir, a.Created, now, func(id string) bool { _, ok := held[id]; return ok })
		if id == "" {
			continue
		}
		if found == nil {
			found = map[string]string{}
		}
		found[a.Name], held[id] = id, a.Name
	}
	return found
}

// applyCodexSessions records found ids under the board lock, each for an
// agent that still has none and only when no other agent holds it by now.
// It also notes whether any codex agent is still waiting for one.
func (f *Lattice) applyCodexSessions(b *board.Board, found map[string]string) {
	held := heldSessions(b)
	for name, id := range found {
		a, ok := b.Agents[name]
		if _, dup := held[id]; !ok || dup || a.SessionID != "" {
			continue
		}
		a.SessionID, held[id] = id, name
		logx.For("lattice").Info("codex session found", "agent", name, "session_id", id)
	}
	none := true
	for _, a := range b.Agents {
		if f.codexWaits(a) {
			none = false
			break
		}
	}
	f.codex.mu.Lock()
	f.codex.none = none
	f.codex.mu.Unlock()
}

// heldSessions maps each session id on the board to the agent holding it.
func heldSessions(b *board.Board) map[string]string {
	held := map[string]string{}
	for _, a := range b.Agents {
		if a.SessionID != "" {
			held[a.SessionID] = a.Name
		}
	}
	return held
}
