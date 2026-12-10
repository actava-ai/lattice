package main

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// A value is not a flag, whatever it starts with: the word after a flag
// that takes one, and words with a space in them. Each line is a call that
// was refused as an unknown flag.
func TestUsageFlagValuesAreNotFlags(t *testing.T) {
	tests := []struct {
		name string
		g    group
		sub  string
		args []string
		want string
	}{
		{"a prompt that starts with a dash", poolGroup, "spawn", []string{"gpu", "probe", "--prompt", "- do x"}, ""},
		{"a prompt that starts with a number", poolGroup, "spawn", []string{"gpu", "probe", "--prompt", "-1 step at a time"}, ""},
		{"a one-word prompt with a dash", poolGroup, "spawn", []string{"gpu", "probe", "--prompt", "-careful"}, ""},
		{"a shell line that is a flag", poolGroup, "spawn", []string{"gpu", "probe", "--cmd", "--version"}, ""},
		{"a path with a dash", poolGroup, "check", []string{"gpu", "--path", "-data"}, ""},
		{"a note of two dashes", campaignGroup, "retry", []string{"sweep", "--hollow", "--note", "-- see above"}, ""},
		{"a note joined to its flag", campaignGroup, "retry", []string{"sweep", "--note=-x", "--failed"}, ""},
		{"text with a space is never a flag", campaignGroup, "status", []string{"sweep", "- not a flag"}, ""},
		{"scale's negative number", campaignGroup, "scale", []string{"sweep", "-10"}, ""},
		{"a grid's name", group{usage: gridUsage}, "", []string{"--name", "-b"}, ""},
		{"a real typo still is one", poolGroup, "spawn", []string{"gpu", "probe", "--promt", "x"}, "unknown flag --promt; did you mean --prompt?"},
		{"a typo after a value", campaignGroup, "retry", []string{"sweep", "--note", "-- see above", "--hollw"}, "unknown flag --hollw; did you mean --hollow?"},
		{"a flag without a value takes none", poolGroup, "spawn", []string{"gpu", "probe", "--fake", "--bogus"}, "unknown flag --bogus"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lines := tt.g.lines(tt.sub)
			if tt.sub == "" {
				lines = strings.Split(tt.g.usage, "\n")
			}
			if got := badFlag(tt.args, lines); got != tt.want {
				t.Errorf("badFlag(%q) = %q, want %q", tt.args, got, tt.want)
			}
		})
	}
	// The pool's check before any Modal call lets the same values through.
	for _, args := range [][]string{
		{"gpu", "probe", "--prompt", "- do x"},
		{"gpu", "probe", "-n", "2", "--prompt", "-- see above"},
	} {
		if err := poolArgs("spawn", args); err != nil {
			t.Errorf("poolArgs(spawn, %q) = %v", args, err)
		}
	}
	if err := poolArgs("spawn", []string{"gpu", "probe", "--promt", "x"}); !errors.Is(err, errUsage) {
		t.Errorf("a typo: %v", err)
	}
}

// retry reads a note that starts with dashes as the note.
func TestUsageRetryNoteWithDashes(t *testing.T) {
	_, req, err := parseRetry([]string{"sweep", "--hollow", "--note", "-- see above"})
	if err != nil || req.Note != "-- see above" || !req.Hollow {
		t.Errorf("got %+v, %v", req, err)
	}
	isolate(t)
	runWith(t, nil)
	err = run([]string{"campaign", "retry", "sweep", "--note", "-- see above"})
	if err == nil || !strings.Contains(err.Error(), "say which units after the id") || strings.Contains(err.Error(), "unknown flag") {
		t.Errorf("a note and no units: %v", err)
	}
}

// Every pool command says what was wrong with its arguments, then its
// usage lines and example, before the pool is opened: a call that got as
// far as opening one would return errPoolOpened instead (TestMain).
func TestUsagePoolSaysWhy(t *testing.T) {
	isolate(t)
	runWith(t, nil)
	tests := []struct {
		sub  string
		args []string // after the pool's name
		why  string
	}{
		{"up", []string{"extra"}, `"extra" is one argument too many`},
		{"spawn", nil, "name the agents after the pool"},
		{"spawn", []string{"--fake"}, "name the agents after the pool"},
		{"spawn", []string{"Probe"}, `the agents' name "Probe": want lowercase letters, digits and -, starting with a letter`},
		{"spawn", []string{"probe", "-n", "0"}, "-n is how many agents to start, 1 or more"},
		{"spawn", []string{"probe", "-n"}, "-n needs a value"},
		{"spawn", []string{"probe", "-n", "many"}, `-n does not take "many"`},
		{"spawn", []string{"probe", "extra"}, `"extra" is one argument too many`},
		{"ls", []string{"extra"}, `"extra" is one argument too many`},
		{"watch", []string{"--every", "soon"}, `--every does not take "soon"`},
		{"watch", []string{"--every"}, "--every needs a value"},
		{"view", []string{"extra"}, `"extra" is one argument too many`},
		{"view", []string{"--once", "200x8"}, "--once takes a size WxH of at least 20x10, such as 120x40"},
		{"send", nil, "name the agent after the pool"},
		{"send", []string{"probe-001"}, "give the text to send after the agent"},
		{"peek", []string{"probe-001", "extra"}, `"extra" is one argument too many`},
		{"attach", []string{"probe-001", "extra"}, `"extra" is one argument too many`},
		{"rm", nil, "name the agent after the pool"},
		{"down", []string{"extra"}, `"extra" is one argument too many`},
		{"put", nil, "give the local file, then where on the volume it goes"},
		{"put", []string{"./data.csv"}, "give the local file, then where on the volume it goes"},
		{"put", []string{"./data.csv", "data/data.csv"}, `the volume path starts with /lattice/, which "data/data.csv" does not`},
		{"put", []string{"./data.csv", "/lattice/data/data.csv", "extra"}, `"extra" is one argument too many`},
		{"get", []string{"/lattice/runs/sweep/REPORT.md"}, "give the volume path, then where to save it here"},
		{"get", []string{"./REPORT.md", "/lattice/runs/sweep/REPORT.md"}, `the volume path starts with /lattice/, which "./REPORT.md" does not`},
		{"check", []string{"--import"}, "--import needs a value"},
		{"check", []string{"--path", "data"}, `preflight path "data": want an absolute path in the sandbox`},
		{"check", []string{"extra"}, `unexpected "extra"`},
	}
	for _, tt := range tests {
		t.Run(tt.sub+" "+strings.Join(tt.args, " "), func(t *testing.T) {
			err := run(append([]string{"pool", tt.sub, "gpu"}, tt.args...))
			wantUsage(t, err, "pool "+tt.sub+": wrong arguments: "+tt.why, "lattice pool "+tt.sub)
		})
	}
}

// The check before the pool is opened refuses no call that is right: each
// command's own example, and the shapes with the most in them, pass it and
// go on to open the pool, which tests refuse (TestMain).
func TestUsagePoolLetsRightCallsThrough(t *testing.T) {
	isolate(t)
	runWith(t, nil)
	t.Cleanup(func() { viewOpen = "" }) // view --open leaves its cell in a package variable
	tests := [][]string{
		{"up", "gpu"},
		{"spawn", "gpu", "probe", "-n", "4", "--fake"},
		{"spawn", "gpu", "probe", "--cmd", "python fit.py", "--prompt", "- start with the data"},
		{"spawn", "gpu", "probe"},
		{"ls", "gpu"},
		{"ls", "gpu", "--json", "--all"},
		{"watch", "gpu", "--every", "10s"},
		{"view", "gpu"},
		{"view", "gpu", "--once", "120x40", "--open", "probe-001"},
		{"send", "gpu", "probe-001", "check", "the", "logs"},
		{"send", "gpu", "probe-001", "- check the logs"},
		{"peek", "gpu", "probe-001"},
		{"attach", "gpu", "probe-001"},
		{"exec", "gpu", "probe-001", "--", "nvidia-smi", "--query-gpu=memory.used"},
		{"rm", "gpu", "probe-001", "probe-002"},
		{"down", "gpu"},
		{"put", "gpu", "./data.csv", "/lattice/data/data.csv"},
		{"get", "gpu", "/lattice/runs/sweep/REPORT.md", "./REPORT.md"},
		{"check", "gpu"},
		{"check", "gpu", "--import", "torch", "--import", "numpy", "--path", "/lattice/data"},
	}
	seen := map[string]bool{}
	for _, args := range tests {
		seen[args[0]] = true
		if err := run(append([]string{"pool"}, args...)); !errors.Is(err, errPoolOpened) {
			t.Errorf("lattice pool %q: %v; want it to go on to open the pool", args, err)
		}
	}
	for _, sub := range poolGroup.subs {
		if !seen[sub] {
			t.Errorf("pool %s: no right call tried", sub)
		}
	}
}

// What a command was given is what it gets: the flags' values are read
// after the words are parsed, not before.
func TestUsagePoolFlagValues(t *testing.T) {
	if every, err := watchArgs([]string{"--every", "10s"}); err != nil || every != 10*time.Second {
		t.Errorf("watch --every 10s: %v, %v", every, err)
	}
	if every, err := watchArgs(nil); err != nil || every != 5*time.Second {
		t.Errorf("watch: %v, %v; want the default, 5s", every, err)
	}
	if asJSON, all, err := lsArgs([]string{"--json", "--all"}); err != nil || !asJSON || !all {
		t.Errorf("ls --json --all: %v %v, %v", asJSON, all, err)
	}
	if asJSON, all, err := lsArgs([]string{"--all"}); err != nil || asJSON || !all {
		t.Errorf("ls --all: %v %v, %v", asJSON, all, err)
	}
	o, err := spawnArgs([]string{"probe", "-n", "4", "--fake", "--cmd", "python fit.py", "--prompt", "- start with the data"})
	if want := (spawnOpts{name: "probe", n: 4, fake: true, cmd: "python fit.py", prompt: "- start with the data"}); err != nil || o != want {
		t.Errorf("spawn: %+v, %v; want %+v", o, err, want)
	}
	t.Cleanup(func() { viewOpen = "" })
	if w, h, once, err := poolViewArgs([]string{"--once", "120x40", "--open", "probe-001"}); err != nil || w != 120 || h != 40 || !once || viewOpen != "probe-001" {
		t.Errorf("view --once 120x40 --open probe-001: %d %d %v %q, %v", w, h, once, viewOpen, err)
	}
}

// wantUsage checks a usage error: what was wrong first, then the usage
// lines and the example of the command.
func wantUsage(t *testing.T, err error, first, example string) {
	t.Helper()
	if err == nil {
		t.Fatalf("no error; want %q", first)
	}
	msg := err.Error()
	if line, _, _ := strings.Cut(msg, "\n"); line != first {
		t.Errorf("first line %q\nwant       %q", line, first)
	}
	if !strings.Contains(msg, "\nusage:\n  ") || !strings.Contains(msg, "\nexample: "+example) {
		t.Errorf("no usage lines or example %q in:\n%s", example, msg)
	}
}

// So does every campaign and accounts command, through the command line.
func TestUsageCampaignAndAccountsSayWhy(t *testing.T) {
	isolate(t)
	runWith(t, nil)
	extra := `"extra" is one argument too many`
	tests := []struct {
		args []string
		why  string
	}{
		{[]string{"campaign", "run", "sweep.toml", "--id", "Bad_ID"}, `--id "Bad_ID": want lowercase letters, digits and -, starting with a letter, at most 20 characters`},
		{[]string{"campaign", "run", "sweep.toml", "extra"}, extra},
		{[]string{"campaign", "run", "sweep.toml", "--every", "soon"}, `--every does not take "soon"`},
		{[]string{"campaign", "run", "sweep.toml", "--id"}, "--id needs a value"},
		{[]string{"campaign", "resume", "sweep", "extra"}, extra},
		{[]string{"campaign", "status", "sweep", "extra"}, extra},
		{[]string{"campaign", "view", "sweep", "extra"}, extra},
		{[]string{"campaign", "stop", "sweep", "extra"}, extra},
		{[]string{"campaign", "pause", "sweep", "extra"}, extra},
		{[]string{"campaign", "scale", "sweep"}, "give the ceiling after the id: a number, or +n or -n to move it"},
		{[]string{"campaign", "scale", "sweep", "+10", "extra"}, extra},
		{[]string{"campaign", "send", "sweep"}, "name the unit after the id, then the text"},
		{[]string{"campaign", "send", "sweep", "fit-001"}, "give the text to send after the unit"},
		{[]string{"campaign", "retry", "sweep"}, "say which units after the id: their names, --hollow or --failed"},
		{[]string{"campaign", "retry", "sweep", "--note", "write summary.md"}, "say which units after the id: their names, --hollow or --failed"},
		{[]string{"campaign", "retry", "sweep", "--hollow", "--note"}, "--note needs its text"},
		{[]string{"campaign", "findings", "sweep", "extra"}, extra},
		{[]string{"campaign", "dismiss", "sweep"}, "name the finding after the id, then say why"},
		{[]string{"campaign", "dismiss", "sweep", "fit-003/2"}, "say why after the finding: the agents read the reason"},
		{[]string{"campaign", "restore", "sweep"}, "name the finding after the id"},
		{[]string{"campaign", "ls", "extra"}, extra},
		{[]string{"campaign", "results", "sweep", "fit-001", "extra"}, extra},
		{[]string{"accounts", "add"}, "the account's name comes first"},
		{[]string{"accounts", "add", "work", "--max", "lots"}, `--max does not take "lots"`},
		{[]string{"accounts", "add", "work", "extra"}, extra},
		{[]string{"accounts", "ls", "extra"}, extra},
		{[]string{"accounts", "test", "work", "extra"}, extra},
		{[]string{"accounts", "unpark"}, "name the account"},
		{[]string{"accounts", "rm", "work", "extra"}, extra},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			cmd := tt.args[0] + " " + tt.args[1]
			wantUsage(t, run(tt.args), cmd+": wrong arguments: "+tt.why, "lattice "+cmd)
		})
	}
	// A mistyped flag is named with the closest one, whichever command.
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"campaign", "retry", "sweep", "--hollw"}, "campaign retry: unknown flag --hollw; did you mean --hollow?"},
		{[]string{"campaign", "findings", "sweep", "--al"}, "campaign findings: unknown flag --al; did you mean --all?"},
		{[]string{"campaign", "resume", "sweep", "--evry", "5s"}, "campaign resume: unknown flag --evry; did you mean --every?"},
	} {
		wantUsage(t, run(tt.args), tt.want, "lattice "+tt.args[0]+" "+tt.args[1])
	}
}
