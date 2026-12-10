package e2bx

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// Plan is what an E2B plan allows: an API key cannot read its own team's
// limits, so the pool's e2b_plan names the plan and these are its limits
// (E2B's pricing page, 2026-12-08).
type Plan struct {
	Name         string
	Concurrent   int           // sandboxes at once
	MaxLife      time.Duration // the longest a sandbox runs
	MaxCPU       int           // vCPUs a sandbox
	MaxMemoryMiB int
}

// Plans are E2B's plans by their e2b_plan name.
var Plans = map[string]Plan{
	pool.E2BHobby: {Name: "Hobby", Concurrent: 10, MaxLife: time.Hour, MaxCPU: 8, MaxMemoryMiB: 8192},
	pool.E2BPro:   {Name: "Pro", Concurrent: 100, MaxLife: 24 * time.Hour, MaxCPU: 8, MaxMemoryMiB: 8192},
}

// PlanOf is cfg's plan; a config without a known one is refused, as
// pool.Parse refuses it.
func PlanOf(cfg pool.Config) (Plan, error) {
	p, ok := Plans[cfg.E2BPlan]
	if !ok {
		return Plan{}, fmt.Errorf("e2b_plan %q: name the E2B plan, %q or %q", cfg.E2BPlan, pool.E2BHobby, pool.E2BPro)
	}
	return p, nil
}

// Check sees that key is a valid E2B API key: one list of a sandbox
// (GET /v2/sandboxes?limit=1). A key E2B does not know is ErrUnauthorized.
func Check(ctx context.Context, key string) error { return NewClient(key).check(ctx) }

func (c *Client) check(ctx context.Context) error {
	if err := c.call(ctx, request{method: http.MethodGet, path: "/v2/sandboxes?limit=1", retry: true}); err != nil {
		return fmt.Errorf("check the E2B key: %w", err)
	}
	return nil
}

// Fit lowers cfg to what its plan allows: max (sandboxes at once, the hub
// one of them) to the plan's concurrent sandboxes, the timeout to its
// longest sandbox, and sandbox sizes to its largest. Each change is a note
// saying what was lowered.
func Fit(cfg pool.Config) (pool.Config, []string, error) {
	p, err := PlanOf(cfg)
	if err != nil {
		return cfg, nil, err
	}
	var notes []string
	if cfg.Max > p.Concurrent {
		notes = append(notes, fmt.Sprintf("max lowered from %d to %d: E2B's %s plan runs %d sandboxes at once, the hub one of them", cfg.Max, p.Concurrent, p.Name, p.Concurrent))
		cfg.Max = p.Concurrent
	}
	if cfg.Timeout > p.MaxLife {
		notes = append(notes, fmt.Sprintf("timeout lowered from %s to %s: E2B's %s plan runs a sandbox at most that long", cfg.Timeout, p.MaxLife, p.Name))
		cfg.Timeout = p.MaxLife
	}
	for _, k := range []struct {
		key string
		v   *float64
	}{{"cpu", &cfg.CPU}, {"worker_cpu", &cfg.WorkerCPU}} {
		if *k.v > float64(p.MaxCPU) {
			notes = append(notes, fmt.Sprintf("%s lowered from %g to %d: an E2B sandbox has at most %d vCPUs", k.key, *k.v, p.MaxCPU, p.MaxCPU))
			*k.v = float64(p.MaxCPU)
		}
	}
	for _, k := range []struct {
		key string
		v   *int
	}{{"memory", &cfg.Memory}, {"worker_memory", &cfg.WorkerMemory}} {
		if *k.v > p.MaxMemoryMiB {
			notes = append(notes, fmt.Sprintf("%s lowered from %d to %d MiB: an E2B sandbox has at most %d MiB", k.key, *k.v, p.MaxMemoryMiB, p.MaxMemoryMiB))
			*k.v = p.MaxMemoryMiB
		}
	}
	return cfg, notes, nil
}
