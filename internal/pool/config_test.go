package pool

import (
	"strings"
	"testing"

	"github.com/actava-ai/lattice/internal/conf"
)

func parseSection(t *testing.T, toml string) (Config, error) {
	t.Helper()
	d, err := conf.Parse("[pools.p]\n" + toml + "\n")
	if err != nil {
		t.Fatal(err)
	}
	return Parse("p", d["pools.p"])
}

func TestParseGPU(t *testing.T) {
	for _, tc := range []struct {
		name, toml     string
		gpu, workerGPU string
		slots, local   int
	}{
		{"no gpu keys change nothing", ``, "", "", DefaultWorkerSlots, LocalAuto},
		{"pool gpu leaves workers alone", `gpu = "H100"`, "H100", "", DefaultWorkerSlots, LocalAuto},
		{"type with a dash", `gpu = "A100-80GB"`, "A100-80GB", "", DefaultWorkerSlots, LocalAuto},
		{"one worker gpu, one slot, no local units", `worker_gpu = "H100"`, "", "H100", 1, 0},
		{"slots follow the count", `worker_gpu = "H100:2"`, "", "H100:2", 2, 0},
		{"explicit worker_slots wins", "worker_gpu = \"H100:2\"\nworker_slots = \"4\"", "", "H100:2", 4, 0},
		{"explicit local_agents wins", "worker_gpu = \"H100\"\nlocal_agents = \"auto\"", "", "H100", 1, LocalAuto},
		{"explicit local count wins", "worker_gpu = \"H100\"\nlocal_agents = \"3\"", "", "H100", 1, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := parseSection(t, tc.toml)
			if err != nil {
				t.Fatal(err)
			}
			if c.GPU != tc.gpu || c.WorkerGPU != tc.workerGPU || c.WorkerSlots != tc.slots || c.LocalAgents != tc.local {
				t.Errorf("gpu %q worker_gpu %q slots %d local %d; want %q %q %d %d",
					c.GPU, c.WorkerGPU, c.WorkerSlots, c.LocalAgents, tc.gpu, tc.workerGPU, tc.slots, tc.local)
			}
		})
	}
}

func TestParseGPURejects(t *testing.T) {
	for _, key := range []string{"gpu", "worker_gpu"} {
		for _, v := range []string{"H100:0", "H100:x", ":2", "H 100", "H100:2:3", "H100:-1"} {
			t.Run(key+"="+v, func(t *testing.T) {
				_, err := parseSection(t, key+" = \""+v+"\"")
				want := key + ` "` + v + `": want a GPU type such as H100, or H100:2`
				if err == nil || !strings.Contains(err.Error(), want) || !strings.HasPrefix(err.Error(), "pool p: ") {
					t.Errorf("err = %v; want pool p: %s", err, want)
				}
			})
		}
	}
}

// Every pool image gets what the pod needs on top of the configured one,
// then the pool's own setup lines.
func TestImageLines(t *testing.T) {
	lines := Config{Setup: []string{"RUN echo mine"}}.ImageLines()
	all := strings.Join(lines, "\n")
	for _, want := range []string{"tmux", "git", "ca-certificates", AgentUser} {
		if !strings.Contains(all, want) {
			t.Errorf("image lines do not provide %q", want)
		}
	}
	if lines[len(lines)-1] != "RUN echo mine" {
		t.Errorf("setup lines should come last: %q", lines)
	}
}

func TestParseProvider(t *testing.T) {
	for _, tc := range []struct {
		name, toml string
		want       string // the provider, or "" when the parse fails
		errHas     string
	}{
		{"default is modal", ``, ProviderModal, ""},
		{"daytona", `provider = "daytona"`, ProviderDaytona, ""},
		{"modal named", `provider = "modal"`, ProviderModal, ""},
		{"unknown names the known", `provider = "vercel"`, "", "modal, daytona, e2b"},
		{"e2b with its plan", "provider = \"e2b\"\ne2b_plan = \"hobby\"", ProviderE2B, ""},
		{"e2b plan in any case", "provider = \"e2b\"\ne2b_plan = \"Pro\"", ProviderE2B, ""},
		{"e2b without a plan", `provider = "e2b"`, "", `"hobby" or "pro"`},
		{"e2b with an unknown plan", "provider = \"e2b\"\ne2b_plan = \"team\"", "", `"hobby" or "pro"`},
		{"gpu refused on e2b", "provider = \"e2b\"\ne2b_plan = \"pro\"\ngpu = \"H100\"", "", "no GPU sandboxes"},
		{"worker gpu refused on e2b", "provider = \"e2b\"\ne2b_plan = \"pro\"\nworker_gpu = \"A10G\"", "", "no GPU sandboxes"},
		{"gpu refused on daytona", "provider = \"daytona\"\ngpu = \"H100\"", "", "cannot attach a volume"},
		{"worker gpu refused on daytona", "provider = \"daytona\"\nworker_gpu = \"H100\"", "", "cannot attach a volume"},
		{"gpu fine on modal", "gpu = \"H100\"", ProviderModal, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := parseSection(t, tc.toml)
			if tc.want == "" {
				if err == nil || !strings.Contains(err.Error(), tc.errHas) {
					t.Fatalf("err %v, want one with %q", err, tc.errHas)
				}
				return
			}
			if err != nil || c.Provider != tc.want {
				t.Fatalf("provider %q err %v, want %q", c.Provider, err, tc.want)
			}
		})
	}
}
