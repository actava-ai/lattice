package poolctl

import (
	"context"
	"errors"
	"testing"
)

func TestNoAgent(t *testing.T) {
	known := []string{"sweep-fit-019-1", "sweep-fit-019-2", "sweep-fit-002-1", "probe-001", "probe-002"}
	tests := []struct {
		name, agent, want string
	}{
		// A campaign unit id where the agent was wanted: the agents holding it.
		{"unit id", "fit-019", `pool gpu: no agent "fit-019"; did you mean sweep-fit-019-1 or sweep-fit-019-2?`},
		{"typo", "probe-01", `pool gpu: no agent "probe-01"; did you mean probe-001?`},
		{"nothing near", "data", `pool gpu: no agent "data"`},
		// A name the pool knows of and cannot find is not its own suggestion.
		{"itself", "probe-002", `pool gpu: no agent "probe-002"; did you mean probe-001?`},
		// An empty name from a script whose lookup found nothing.
		{"empty", "", "pool gpu: no agent: the agent name is empty"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := noAgent("gpu", tt.agent, known)
			if err.Error() != tt.want {
				t.Errorf("got  %q\nwant %q", err, tt.want)
			}
			if !errors.Is(err, ErrNoAgent) {
				t.Error("not ErrNoAgent")
			}
			if na, ok := errors.AsType[*NoAgentError](err); !ok || na.Agent != tt.agent || na.Pool != "gpu" {
				t.Errorf("the error does not carry the name looked up: %+v", na)
			}
		})
	}
	if err := noAgent("gpu", "loader", []string{"loader", "probe-001"}); err.Error() != `pool gpu: no agent "loader"` {
		t.Errorf("itself, nothing near: %q", err)
	}
}

// A campaign's log names the pod of each attempt it started. Told that, a
// lookup of a running attempt's agent (`pool exec <pool>
// <campaign>-<unit>-<attempt> -- …`, `campaign send <id> <unit> …`) reads
// boxes.json alone: the hub's index, which had missed running agents in
// every such call that failed, is not asked. This Ctl has no hub, so a
// lookup that asked it would fail.
func TestKnowFindsACampaignAgentWithoutTheIndex(t *testing.T) {
	c := testCtl(t)
	reg := Registry{Boxes: map[string]Box{
		"sweep-w003": {ID: "sb-3", Slots: 4, Campaign: "sweep"},
		"probe-001":  {ID: "sb-9", Agents: []string{"probe-001"}},
	}}
	if err := reg.save(c.registryPath()); err != nil {
		t.Fatal(err)
	}
	if id, err := c.boxID("sweep-fit-001-1"); err == nil {
		t.Fatalf("before Know: found %s with no hub to ask", id)
	}
	c.Know("sweep-fit-001-1", "sweep-w003")
	if id, err := c.boxID("sweep-fit-001-1"); err != nil || id != "sb-3" {
		t.Errorf("after Know: %q, %v; want sb-3", id, err)
	}
	// Told of a pod that boxes.json no longer lists, the lookup asks the
	// index as it does for any miss, twice; an index that does not have the
	// agent either makes it no agent, and the agent is not suggested to
	// itself.
	reads := 0
	c.reindex = func(context.Context) error {
		reads++
		c.mu.Lock()
		defer c.mu.Unlock()
		c.last = map[string]string{"loader": "sweep-w003"} // as Index does: only what the pods report
		return nil
	}
	c.Know("sweep-fit-002-1", "sweep-w009")
	id, err := c.boxID("sweep-fit-002-1")
	if !errors.Is(err, ErrNoAgent) || err.Error() != `pool p: no agent "sweep-fit-002-1"` || reads != 2 {
		t.Errorf("a pod that is gone: %q, %v after %d index reads; want no agent after 2", id, err, reads)
	}
	// An index that has it, in a pod boxes.json lists, finds it.
	c.reindex = func(context.Context) error {
		c.Know("sweep-fit-002-1", "sweep-w003")
		return nil
	}
	c.Know("sweep-fit-002-1", "sweep-w009")
	if id, err := c.boxID("sweep-fit-002-1"); err != nil || id != "sb-3" {
		t.Errorf("found by the index after a stale pod: %q, %v; want sb-3", id, err)
	}
	if id, err := c.boxID("probe-001"); err != nil || id != "sb-9" {
		t.Errorf("a fixed agent: %q, %v", id, err)
	}
}
