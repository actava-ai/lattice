package main

import (
	"strings"
	"testing"
)

// The calls a grid's Claude got a usage error for, asking how a command
// works (each one is in its transcripts): --help, and a command with
// subcommands on its own, print the usage and succeed.
func TestUsageHelpFlags(t *testing.T) {
	isolate(t)
	runWith(t, nil)
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"pool", "--help"}, "Usage: lattice pool <command>"},
		{[]string{"pool", "-h"}, "Usage: lattice pool <command>"},
		{[]string{"pool", "help"}, "Usage: lattice pool <command>"},
		{[]string{"help", "pool"}, "Usage: lattice pool <command>"},
		{[]string{"campaign", "--help"}, "Usage: lattice campaign <command>"},
		{[]string{"campaign", "run", "--help"}, "Usage: lattice campaign run <file>"},
		{[]string{"accounts", "--help"}, "Usage: lattice accounts <command>"},
		{[]string{"grid", "--help"}, "Usage: lattice grid"},
		{[]string{"campaign"}, "Usage: lattice campaign <command>"},
		{[]string{"pool"}, "Usage: lattice pool <command>"},
		{[]string{"accounts"}, "Usage: lattice accounts <command>"},
	}
	for _, tt := range tests {
		var err error
		out := captureOut(t, func() error { err = run(tt.args); return err })
		if err != nil || !strings.HasPrefix(out, tt.want) {
			t.Errorf("run %q: err %v, printed %.60q; want %q", tt.args, err, out, tt.want)
		}
	}
}

// lattice grid on its own opens the grid: it is not a request for help.
func TestUsageBareGridIsNotHelp(t *testing.T) {
	var b strings.Builder
	if groupHelp(&b, "grid", nil) || b.Len() > 0 {
		t.Errorf("bare grid printed help: %q", b.String())
	}
	if !groupHelp(&b, "campaign", nil) || !strings.HasPrefix(b.String(), "Usage: lattice campaign") {
		t.Errorf("bare campaign: %q", b.String())
	}
}

// A misused command names what was wrong, the closest valid word and an
// example, before any Modal call.
func TestUsageTeaches(t *testing.T) {
	isolate(t)
	runWith(t, nil)
	tests := []struct {
		args []string
		want []string
	}{
		{[]string{"campaign", "view", "sweep", "--once", "200x8"}, []string{"campaign view: wrong arguments: --once takes a size WxH of at least 20x10", "example: lattice campaign view sweep --once 120x40"}},
		{[]string{"campaign", "status", "--json"}, []string{"campaign status: wrong arguments: the campaign id comes first", "  status <id> [--json]"}},
		{[]string{"campaign", "status", "c1", "--jsn"}, []string{"campaign status: unknown flag --jsn; did you mean --json?"}},
		{[]string{"campaign", "sned", "c1", "g1-005", "hi"}, []string{`unknown campaign command "sned"; did you mean send?`, "example: lattice campaign send sweep g1-005"}},
		{[]string{"pool", "exec", "gpu", "probe-001", "nvidia-smi"}, []string{`pool exec: wrong arguments: put "--" between the agent and the command`, "example: lattice pool exec gpu probe-001 -- nvidia-smi"}},
		{[]string{"pool", "peek", "gpu"}, []string{"pool peek: wrong arguments: name the agent after the pool"}},
		// A script whose lookup of the agent found nothing passed "".
		{[]string{"pool", "exec", "gpu", "", "--", "nvidia-smi"}, []string{"pool exec: wrong arguments: the agent's name is empty", "example: lattice pool exec gpu probe-001 -- nvidia-smi"}},
		{[]string{"pool", "ls", "--json"}, []string{"pool ls: wrong arguments: the pool's name comes first"}},
		{[]string{"pool", "ls", "gpu", "--jsn"}, []string{"pool ls: unknown flag --jsn; did you mean --json?", "example: lattice pool ls gpu --json"}},
		{[]string{"accounts", "ad", "work"}, []string{`unknown accounts command "ad"; did you mean add?`}},
		{[]string{"accounts", "add", "--pastee"}, []string{"accounts add: unknown flag --pastee; did you mean --paste?", "example: lattice accounts add work --paste"}},
		{[]string{"campaigns", "ls"}, []string{`unknown command "campaigns". Did you mean campaign?`}},
	}
	for _, tt := range tests {
		err := run(tt.args)
		for _, w := range tt.want {
			if err == nil || !strings.Contains(err.Error(), w) {
				t.Errorf("run %q: %v\nwant it to contain %q", tt.args, err, w)
			}
		}
	}
}

// A misused lattice grid says what was wrong, then its usage and an example.
func TestUsageGridFlag(t *testing.T) {
	tail := "\n" + gridUsage + "\nexample: " + gridExample
	tests := []struct {
		args []string
		why  string
	}{
		{[]string{"--resum"}, "grid: unknown flag --resum; did you mean --resume?"},
		{[]string{"sweep", "extra"}, `grid: give one campaign id or --pool NAME, not "sweep extra"`},
		{[]string{"--pool"}, "grid: --pool needs the pool's name"},
		{[]string{"sweep", "--pool", "gpu"}, `grid: give one campaign id or --pool NAME, not "sweep --pool gpu"`},
	}
	for _, tt := range tests {
		err := flagMisuse("grid", gridUsage, gridExample, gridWhy(tt.args), tt.args)
		if err == nil || err.Error() != tt.why+tail {
			t.Errorf("%q: got %v\nwant %s", tt.args, err, tt.why+tail)
		}
	}
	if !strings.HasPrefix(gridExample, "lattice grid ") {
		t.Errorf("example %q", gridExample)
	}
}

// Every subcommand has its usage lines and an example, so a misuse of any
// of them teaches.
func TestUsageGroupsComplete(t *testing.T) {
	for _, g := range []group{poolGroup, campaignGroup, accountsGroup} {
		for _, sub := range g.subs {
			if len(g.lines(sub)) == 0 {
				t.Errorf("%s %s: no usage line", g.name, sub)
			}
			if !strings.HasPrefix(g.examples[sub], "lattice "+g.name+" "+sub) {
				t.Errorf("%s %s: example %q", g.name, sub, g.examples[sub])
			}
		}
		if len(g.examples) != len(g.subs) {
			t.Errorf("%s: %d examples for %d commands", g.name, len(g.examples), len(g.subs))
		}
	}
}
