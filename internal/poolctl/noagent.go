package poolctl

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/actava-ai/lattice/internal/suggest"
)

// ErrNoAgent is a lookup of an agent the pool does not have; callers add
// how to list the agents in their own terms (a command, a tool action).
var ErrNoAgent = errors.New("no agent")

// NoAgentError is ErrNoAgent for one lookup: the pool, the name that was
// looked up and, as "; did you mean X?", the agent it most likely meant.
// A caller that looked up several reads which one failed here.
type NoAgentError struct {
	Pool, Agent, Hint string
}

func (e *NoAgentError) Error() string {
	if strings.TrimSpace(e.Agent) == "" {
		return fmt.Sprintf("pool %s: %v: the agent name is empty", e.Pool, ErrNoAgent)
	}
	return fmt.Sprintf("pool %s: %v %q%s", e.Pool, ErrNoAgent, e.Agent, e.Hint)
}

func (e *NoAgentError) Unwrap() error { return ErrNoAgent }

// noAgent is ErrNoAgent for name in pool, naming the agent it most likely
// meant among known: one that holds name as whole dash-separated parts (a
// campaign unit id such as g1-005 inside its agent's name), else a typo.
// name itself is never the suggestion: a name the pool was told of (Know)
// and could not find is known and missing at once.
func noAgent(pool, name string, known []string) error {
	if strings.TrimSpace(name) == "" {
		return &NoAgentError{Pool: pool, Agent: name}
	}
	known = slices.DeleteFunc(slices.Clone(known), func(k string) bool { return k == name })
	var hint string
	if hits := holding(name, known); len(hits) > 0 {
		hint = "; did you mean " + strings.Join(hits, " or ") + "?"
	} else {
		hint = suggest.Hint(name, known)
	}
	return &NoAgentError{Pool: pool, Agent: name, Hint: hint}
}

// holding is up to three of known that hold name as whole dash-separated
// parts, sorted.
func holding(name string, known []string) []string {
	var out []string
	for _, k := range slices.Sorted(slices.Values(known)) {
		if k != name && strings.Contains("-"+k+"-", "-"+name+"-") {
			out = append(out, k)
		}
	}
	return out[:min(len(out), 3)]
}

// knownAgents is every agent the registry or the last index names.
func (c *Ctl) knownAgents(reg Registry) []string {
	var out []string
	for _, b := range reg.Boxes {
		out = append(out, b.Agents...)
	}
	c.mu.Lock()
	for a := range c.last {
		out = append(out, a)
	}
	c.mu.Unlock()
	slices.Sort(out)
	return slices.Compact(out)
}
