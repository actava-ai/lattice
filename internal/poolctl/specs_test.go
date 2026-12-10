package poolctl

import (
	"testing"

	"github.com/actava-ai/lattice/internal/pool"
)

// Ordinary sandboxes get the pool's gpu, worker pods its worker_gpu;
// neither borrows the other's.
func TestSpecsCarryGPU(t *testing.T) {
	for _, tc := range []struct {
		name              string
		gpu, workerGPU    string
		wantPod, wantWork string
	}{
		{"none", "", "", "", ""},
		{"pool gpu only", "H100", "", "H100", ""},
		{"worker gpu only", "", "H100:2", "", "H100:2"},
		{"both", "A100-80GB", "H100", "A100-80GB", "H100"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := pool.Defaults("p")
			cfg.GPU, cfg.WorkerGPU = tc.gpu, tc.workerGPU
			for _, s := range spawnSpecs(cfg, "a", agents("a1", "a2", "a3"), 2) {
				if s.Pool != "p" || s.GPU != tc.wantPod || s.Worker {
					t.Errorf("spawn spec %s: pool %q gpu %q worker %v; want p, %q, false", s.Sandbox, s.Pool, s.GPU, s.Worker, tc.wantPod)
				}
			}
			ws := workerSpecs(cfg, "c", 1, 2, 4, 1100)
			if len(ws) != 2 || ws[1].Sandbox != "c-w002" {
				t.Fatalf("workerSpecs = %+v; want c-w001 and c-w002", ws)
			}
			for _, s := range ws {
				if !s.Worker || s.GPU != tc.wantWork || s.CPU != cfg.WorkerCPU || s.MemoryMiB != cfg.WorkerMemory || s.Slots != 4 {
					t.Errorf("worker spec %+v; want a worker of the pool's worker size with gpu %q", s, tc.wantWork)
				}
			}
		})
	}
}
