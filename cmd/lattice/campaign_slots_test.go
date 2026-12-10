package main

import (
	"testing"

	"github.com/actava-ai/lattice/internal/conf"
	"github.com/actava-ai/lattice/internal/pool"
)

func TestPodSlots(t *testing.T) {
	for _, tc := range []struct {
		name, toml    string
		campaignSlots int
		want          int
	}{
		{"cpu pool keeps the larger ceiling", `per_sandbox = "4"`, 0, pool.DefaultWorkerSlots},
		{"cpu pool with small worker_slots", "per_sandbox = \"4\"\nworker_slots = \"2\"", 0, 4},
		{"gpu pool: one agent per gpu despite per_sandbox", "per_sandbox = \"4\"\nworker_gpu = \"H100\"", 0, 1},
		{"gpu pool: one per gpu of a two-gpu pod", "per_sandbox = \"4\"\nworker_gpu = \"H100:2\"", 0, 2},
		{"gpu pool: explicit worker_slots", "worker_gpu = \"H100\"\nworker_slots = \"2\"", 0, 2},
		{"campaign slots win on a gpu pool", "per_sandbox = \"4\"\nworker_gpu = \"H100\"", 3, 3},
		{"campaign slots win on a cpu pool", ``, 5, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := conf.Parse("[pools.p]\n" + tc.toml + "\n")
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := pool.Parse("p", d["pools.p"])
			if err != nil {
				t.Fatal(err)
			}
			if got := podSlots(tc.campaignSlots, cfg); got != tc.want {
				t.Errorf("podSlots(%d) = %d, want %d", tc.campaignSlots, got, tc.want)
			}
		})
	}
}
