package pool

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/conf"
)

func TestParse(t *testing.T) {
	for _, tc := range []struct {
		name, toml string
		check      func(Config) bool
		wantErr    string
	}{
		{"defaults are a claude pool", "", func(c Config) bool {
			return c.Image == ClaudeImage && len(c.Setup) == 2 && c.Setup[0] == PythonSetup && c.Profile == "claude" && c.App == DefaultApp && c.Max == DefaultMax && c.PerSandbox == 1
		}, ""},
		{"fake pool keeps its image", `profile = "fake"` + "\n" + `image = "debian:bookworm-slim"`, func(c Config) bool {
			return c.Image == "debian:bookworm-slim" && len(c.Setup) == 0
		}, ""},
		{"numbers", `cpu = "0.5"` + "\n" + `memory = "1024"` + "\n" + `per_sandbox = "8"` + "\n" + `timeout = "2h"`, func(c Config) bool {
			return c.CPU == 0.5 && c.Memory == 1024 && c.PerSandbox == 8 && c.Timeout == 2*time.Hour
		}, ""},
		{"lists", `secrets = ["anthropic", "github"]`, func(c Config) bool { return slices.Equal(c.Secrets, []string{"anthropic", "github"}) }, ""},
		{"zero per_sandbox", `per_sandbox = "0"`, nil, "per_sandbox"},
		{"bad cpu", `cpu = "lots"`, nil, "cpu"},
		{"timeout past 24h", `timeout = "25h"`, nil, "timeout"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := conf.Parse("[pools.p]\n" + tc.toml + "\n")
			if err != nil {
				t.Fatal(err)
			}
			c, err := Parse("p", d["pools.p"])
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want one naming %s", err, tc.wantErr)
				}
				return
			}
			if err != nil || !tc.check(c) {
				t.Fatalf("Parse = %+v, %v", c, err)
			}
		})
	}
	if _, err := Parse("Bad_Name", nil); err == nil {
		t.Error("Parse(Bad_Name): want an error")
	}
}

func TestExpand(t *testing.T) {
	for _, tc := range []struct {
		n     int
		first string
		last  string
	}{{1, "a", "a"}, {3, "a-001", "a-003"}, {1000, "a-0001", "a-1000"}} {
		got := Expand("a", tc.n)
		if len(got) != max(tc.n, 1) || got[0] != tc.first || got[len(got)-1] != tc.last {
			t.Errorf("Expand(a, %d) = %v…", tc.n, got[:min(3, len(got))])
		}
	}
}

func TestSummarizeAndSort(t *testing.T) {
	sts := []Status{{Name: "b", State: Working, SpendUSD: 1}, {Name: "c", State: Waiting}, {Name: "a", State: Done, SpendUSD: 0.5}, {Name: "d", State: Lost}}
	s := Summarize("p", sts)
	if s.Agents != 4 || s.States[Working] != 1 || s.SpendUSD != 1.5 {
		t.Errorf("Summarize = %+v", s)
	}
	SortForView(sts)
	var names []string
	for _, st := range sts {
		names = append(names, st.Name)
	}
	if want := []string{"c", "d", "a", "b"}; !slices.Equal(names, want) {
		t.Errorf("SortForView order = %v, want %v (needs-you first, then by name)", names, want)
	}
}

func TestMsgNameSortsByTime(t *testing.T) {
	t0 := time.Unix(1, 0)
	a, b := MsgName("x", t0), MsgName("x", t0.Add(time.Nanosecond))
	if a >= b || MsgName("x", t0) == a {
		t.Errorf("MsgName: %q, %q; want ordered by time and unique", a, b)
	}
}

// The worker pod shape, the laptop's box and the running ceiling are
// pool keys with measured defaults.
func TestComputeKeys(t *testing.T) {
	c, err := Parse("p", nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.WorkerCPU != 2 || c.WorkerMemory != 16384 || c.WorkerSlots != 32 || c.AgentMiB != 1100 || c.LocalAgents != LocalAuto || c.LocalReserveMiB != 4096 || c.MaxRunning != 0 {
		t.Errorf("defaults: %+v", c)
	}
	d, err := conf.Parse("[p]\nworker_cpu = \"4\"\nworker_memory = \"32768\"\nlocal_agents = \"auto\"\nlocal_reserve_mib = \"8192\"\nmax_running = \"300\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if c, err = Parse("p", d["p"]); err != nil {
		t.Fatal(err)
	}
	if c.WorkerCPU != 4 || c.WorkerMemory != 32768 || c.LocalAgents != LocalAuto || c.LocalReserveMiB != 8192 || c.MaxRunning != 300 {
		t.Errorf("set: %+v", c)
	}
	if d, err = conf.Parse("[p]\nlocal_agents = \"off\"\n"); err != nil {
		t.Fatal(err)
	}
	if c, err = Parse("p", d["p"]); err != nil || c.LocalAgents != 0 {
		t.Errorf("local_agents = off: %d, %v", c.LocalAgents, err)
	}
	if _, err := ParseLocal("lots"); err == nil {
		t.Error("local_agents = lots parsed")
	}
}

// A file in a unit's folder on the volume has its place in the unit's
// local folder; any other path has none.
func TestLocalUnitPath(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		ok       bool
	}{
		{"/lattice/runs/c/units/u/steer.md", "/home/agent/units/u/steer.md", true},
		{"/lattice/runs/c/units/u/a/b.txt", "/home/agent/units/u/a/b.txt", true},
		{"/lattice/runs/c/units/u", "", false},
		{"/lattice/runs/c/units.json", "", false},
		{"/lattice/runs/c/other/u/x", "", false},
		{"/lattice/mail/a/x.json", "", false},
	} {
		if got, ok := LocalUnitPath(tc.in); got != tc.want || ok != tc.ok {
			t.Errorf("LocalUnitPath(%q) = %q, %v; want %q, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
