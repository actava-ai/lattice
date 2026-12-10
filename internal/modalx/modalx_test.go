package modalx

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// A sandbox's GPU goes to Modal as it is; the hub never has one.
func TestParamsGPU(t *testing.T) {
	p := &Pool{Cfg: pool.Config{Name: "p", GPU: "H100", WorkerGPU: "H100:2"}}
	for _, tc := range []struct {
		name, role string
		sz         size
		want       string
	}{
		{"hub", "hub", hubSize, ""},
		{"pod without a gpu", "pod", size{cpu: 1, mem: 2048}, ""},
		{"pod with a gpu", "pod", size{cpu: 1, mem: 2048, gpu: "H100:2"}, "H100:2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := p.params("b", tc.role, nil, nil, tc.sz, time.Hour)
			if got.GPU != tc.want || got.CPU != tc.sz.cpu || got.MemoryMiB != tc.sz.mem {
				t.Errorf("params gpu %q cpu %v mem %d; want %q %v %d", got.GPU, got.CPU, got.MemoryMiB, tc.want, tc.sz.cpu, tc.sz.mem)
			}
		})
	}
}

// No test reaches Modal by accident: Open, the one place a Modal client is
// made, refuses in a test binary before it makes one, whatever sign-in the
// machine has, and says how a live test opts in.
func TestOpenRefusesUnderTest(t *testing.T) {
	for _, v := range []string{"", "0", "true"} {
		t.Setenv(LiveTestEnv, v)
		p, err := Open(t.Context(), pool.Defaults("p"))
		if p != nil || !errors.Is(err, ErrUnderTest) || !strings.Contains(err.Error(), LiveTestEnv+"=1") {
			t.Errorf("%s=%q: Open = %v, %v; want the refusal that names the opt-in", LiveTestEnv, v, p, err)
		}
	}
	t.Setenv(LiveTestEnv, "1")
	if err := underTest(); err != nil {
		t.Errorf("opted in: %v", err)
	}
}
