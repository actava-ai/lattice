package mcp

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/modalx"
	"github.com/actava-ai/lattice/internal/pool"
	"github.com/actava-ai/lattice/internal/poolctl"
	"github.com/actava-ai/lattice/internal/sysx"
)

// lattice_pool reads a campaign from its log without Modal, and stop needs
// the user's yes.
func TestPoolToolCampaigns(t *testing.T) {
	f, s := spawnHome(t, "")
	dir := campaign.Dir(f.Home, "c1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	text := "[campaign]\npool = \"science\"\n[unit.fit]\ncount = \"3\"\ncmd = \"true\"\n"
	if err := os.WriteFile(filepath.Join(dir, "campaign.toml"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	log := campaign.Log{Path: filepath.Join(dir, "state.jsonl")}
	now := time.Now()
	if err := log.Append(
		campaign.Event{At: now, Ev: campaign.EvStarted, Unit: "fit-001", Attempt: 1},
		campaign.Event{At: now, Ev: campaign.EvDone, Unit: "fit-001", SpendUSD: 0.5},
	); err != nil {
		t.Fatal(err)
	}
	msg, isErr := callText(t, s, "lattice_pool", map[string]any{"action": "campaigns"})
	if isErr || !strings.Contains(msg, "c1 (pool science, updated ") || !strings.Contains(msg, "): running · 1/3 done") || !strings.Contains(msg, "$0.50") {
		t.Fatalf("campaigns: %q", msg)
	}
	msg, isErr = callText(t, s, "lattice_pool", map[string]any{"action": "stop", "name": "c1"})
	if !isErr || !strings.Contains(msg, "confirmed=true") {
		t.Fatalf("stop without confirmed: %q", msg)
	}
	if msg, isErr = callText(t, s, "lattice_pool", map[string]any{"action": "nope"}); !isErr {
		t.Fatalf("unknown action: %q", msg)
	}
}

// run starts a campaign as a detached `lattice campaign run` and refuses a
// file with no budget, a bad id and an id already used.
func TestPoolToolRun(t *testing.T) {
	f, s := spawnHome(t, "")
	// The orchestrator stand-in writes the campaign's log the way
	// `lattice campaign run <file> --id <id>` does, then exits.
	exe := filepath.Join(t.TempDir(), "lattice")
	script := "#!/bin/sh\nmkdir -p \"" + f.Home + "/campaigns/$5\" && cp \"$3\" \"" + f.Home + "/campaigns/$5/campaign.toml\" && : > \"" + f.Home + "/campaigns/$5/state.jsonl\"\n"
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	f.Exe = exe
	good := "[campaign]\npool = \"science\"\nbudget_usd = \"2\"\n[unit.fit]\ncount = \"3\"\ngoal = \"fit {i}\"\n"
	for _, tc := range []struct {
		name, id, text, want string
		isErr                bool
	}{
		{"no budget", "c1", "[campaign]\npool = \"science\"\n[unit.a]\ncmd = \"true\"\n", "budget_usd", true},
		{"bad id", "Big Id", good, "lowercase", true},
		{"started", "c1", good, "campaign c1: ", false},
		{"id taken", "c1", good, "exists", true},
	} {
		msg, isErr := callText(t, s, "lattice_pool", map[string]any{"action": "run", "name": tc.id, "text": tc.text})
		if isErr != tc.isErr || !strings.Contains(msg, tc.want) {
			t.Errorf("%s: %q (error %v), want %q", tc.name, msg, isErr, tc.want)
		}
	}
	if b, err := os.ReadFile(filepath.Join(f.Home, "campaign-files", "c1.toml")); err != nil || string(b) != good {
		t.Errorf("campaign file: %q, %v", b, err)
	}
}

func TestPoolToolResults(t *testing.T) {
	f, s := spawnHome(t, "")
	dir := filepath.Join(f.Home, "campaigns", "c1")
	unit := filepath.Join(dir, "results", "pi-001")
	if err := os.MkdirAll(unit, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "campaign.toml"), []byte("[campaign]\npool = \"science\"\n[unit.pi]\ncount = \"2\"\ngoal = \"g {i}\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unit, "result.md"), []byte("# Monte Carlo\nestimate 3.14\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		in    map[string]any
		want  string
		isErr bool
	}{
		{"every unit", map[string]any{"action": "results", "name": "c1"}, "pi-001               estimate 3.14", false},
		{"one unit", map[string]any{"action": "results", "name": "c1", "agent": "pi-001"}, "estimate 3.14", false},
		{"no such unit", map[string]any{"action": "results", "name": "c1", "agent": "pi-009"}, "no answer came home", true},
		{"no name", map[string]any{"action": "results"}, "campaign id", true},
	} {
		msg, isErr := callText(t, s, "lattice_pool", tc.in)
		if isErr != tc.isErr || !strings.Contains(msg, tc.want) {
			t.Errorf("%s: %q (error %v), want %q", tc.name, msg, isErr, tc.want)
		}
	}
}

// pause, scale and send with a campaign id steer it without Modal: a
// control event in its log, a note in a local unit's folder.
func TestPoolToolSteersACampaign(t *testing.T) {
	f, s := spawnHome(t, "")
	dir := campaign.Dir(f.Home, "c1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "campaign.toml"), []byte("[campaign]\npool = \"science\"\n[unit.a]\ngoal = \"x\"\n[unit.b]\ngoal = \"y\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := (campaign.Log{Path: filepath.Join(dir, "state.jsonl")}).Append(
		campaign.Event{At: now, Ev: campaign.EvStarted, Unit: "a", Attempt: 1, Agent: "c1-a-1", Box: campaign.LocalBox},
		campaign.Event{At: now, Ev: campaign.EvStarted, Unit: "b", Attempt: 1, Agent: "c1-b-1", Box: campaign.LocalBox},
		campaign.Event{At: now, Ev: campaign.EvDone, Unit: "b", Attempt: 1},
	); err != nil {
		t.Fatal(err)
	}
	note := campaign.SteerPath(campaign.LocalRoot(f.Home, "c1"), "c1", "a")
	if err := os.MkdirAll(filepath.Dir(note), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		call  map[string]any
		want  string
		isErr bool
	}{
		{map[string]any{"action": "pause", "name": "c1"}, "c1 paused", false},
		{map[string]any{"action": "scale", "name": "c1", "text": "80"}, "at most 80 attempts at once", false},
		{map[string]any{"action": "send", "name": "c1", "agent": "a", "text": "look at Q3"}, "added to its steer.md", false},
		{map[string]any{"action": "send", "name": "c1", "agent": "b", "text": "hi"}, "unit b is done; nothing to steer", true},
	} {
		msg, isErr := callText(t, s, "lattice_pool", tc.call)
		if isErr != tc.isErr || !strings.Contains(msg, tc.want) {
			t.Errorf("%v: %q (error %v), want %q", tc.call, msg, isErr, tc.want)
		}
	}
	_, st, err := campaign.Current(f.Home, "c1")
	if err != nil || !st.Paused || st.Ceiling != 80 {
		t.Errorf("state after steering: %+v, %v", st, err)
	}
	if b, err := os.ReadFile(note); err != nil || !strings.Contains(string(b), "look at Q3") {
		t.Errorf("note %q, %v", b, err)
	}
}

// A runner whose start fails writes the campaign's log with its end event
// before it exits: run must report the failure, not "started".
func TestStartCampaignFailedStart(t *testing.T) {
	for _, tc := range []struct {
		name, ev, exit string
		started        bool
	}{
		{"failed start", campaign.EvEnded, "exit 1", false},
		{"running", campaign.EvStarted, "exit 0", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, s := spawnHome(t, "")
			state := filepath.Join(campaign.Dir(f.Home, "c1"), "state.jsonl")
			exe := filepath.Join(t.TempDir(), "lattice")
			script := "#!/bin/sh\nmkdir -p '" + filepath.Dir(state) + "'\n" +
				"printf '{\"at\":\"%s\",\"ev\":\"" + tc.ev + "\",\"unit\":\"a\",\"note\":\"pool nopool: unknown\"}\\n' \"$(date -u +%Y-%m-%dT%H:%M:%SZ)\" >> '" + state + "'\n" +
				"echo 'campaign: pool nopool: unknown'\nsleep 1\n" + tc.exit + "\n"
			if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			f.Exe = exe
			out, err := startCampaign(s, "c1", "run", "x.toml")
			if tc.started != (err == nil && strings.Contains(out, "started (pid")) {
				t.Errorf("out %q, err %v; want started %v", out, err, tc.started)
			}
			if !tc.started && (err == nil || !strings.Contains(err.Error(), "ended at once")) {
				t.Errorf("failed start: err %v", err)
			}
			var pid int
			if _, perr := fmt.Sscanf(out[strings.Index(out, "(pid ")+1:], "pid %d", &pid); tc.started && perr == nil {
				// The detached fake exits before TempDir cleanup: poll, with a deadline.
				for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && sysx.Kill(pid, 0) == nil; {
					<-time.After(50 * time.Millisecond)
				}
			}
		})
	}
}

// findings shows what stands; all adds what was superseded, retracted or
// dismissed, each with its status and why.
func TestFindingsFoldsStatus(t *testing.T) {
	now := time.Now()
	st := &campaign.State{Units: map[string]campaign.UnitState{"a": {Attempts: 2, State: campaign.Done}}}
	ds := []pool.Discovery{
		{ID: "old", Campaign: "c", Unit: "a", Agent: "c-a-1", Headline: "stale", At: now.Add(-2 * time.Hour)},
		{ID: "new", Campaign: "c", Unit: "a", Agent: "c-a-2", Headline: "good", Importance: pool.High, At: now.Add(-time.Hour)},
	}
	if got := findingsText(st, ds, false, 20); strings.Contains(got, "stale") || !strings.Contains(got, "★ flagged: ") || !strings.Contains(got, "good") {
		t.Errorf("default:\n%s", got)
	}
	got := findingsText(st, ds, true, 20)
	if !strings.Contains(got, "a: stale · id a/2 — superseded: superseded by attempt 2") || !strings.Contains(got, "good") {
		t.Errorf("all:\n%s", got)
	}
	if got := findingsText(st, ds, true, 1); strings.Contains(got, "stale") {
		t.Errorf("limit 1 prints one line:\n%s", got)
	}
	// old line shape kept; evidence kept; a pool's finding (no unit) names its agent
	ds = append(ds,
		pool.Discovery{ID: "ev", Campaign: "c", Unit: "a", Agent: "c-a-2", Headline: "with proof", Evidence: "out/x.csv", At: now},
		pool.Discovery{ID: "pl", Agent: "agent-7", Headline: "pool note", At: now})
	got = findingsText(st, ds, true, 20)
	for _, want := range []string{
		"★ flagged: " + now.Add(-time.Hour).Local().Format("15:04") + " a: good · id a/2\n",
		" a: with proof (out/x.csv) · id a/1\n",
		" agent-7: pool note · id agent-7/1\n",
		" a: stale · id a/3 — superseded: superseded by attempt 2\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	if regexp.MustCompile(`\d{19}`).MatchString(got) {
		t.Errorf("a full id is shown:\n%s", got)
	}
	if got := findingsText(st, nil, false, 20); got != "no findings yet\n" {
		t.Errorf("empty: %q", got)
	}
}

func TestFindingsAllWithdrawn(t *testing.T) {
	st := &campaign.State{Units: map[string]campaign.UnitState{"a": {Attempts: 2, State: campaign.Done}}}
	ds := []pool.Discovery{{ID: "old", Campaign: "c", Unit: "a", Agent: "c-a-1", Headline: "stale", At: time.Now()}}
	want := "no open findings (1 withdrawn; all=true lists them)\n"
	if got := findingsText(st, ds, false, 20); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// dismiss and restore are lattice_pool actions: they ask for a campaign and a
// finding (dismiss also a reason), need no confirmation, and say where an
// ended campaign's data is.
func TestPoolToolDismiss(t *testing.T) {
	f, s := spawnHome(t, "")
	dir := campaign.Dir(f.Home, "c1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "campaign.toml"), []byte("[campaign]\npool = \"science\"\n[unit.a]\ngoal = \"x\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := (campaign.Log{Path: filepath.Join(dir, "state.jsonl")}).Append(
		campaign.Event{At: now, Ev: campaign.EvStarted, Unit: "a", Attempt: 1, Agent: "c1-a-1", Box: campaign.LocalBox},
		campaign.Event{At: now, Ev: campaign.EvDone, Unit: "a", Attempt: 1},
	); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		call map[string]any
		want string
	}{
		{map[string]any{"action": "dismiss", "name": "c1", "agent": "f1"}, "text (why) are required"},
		{map[string]any{"action": "dismiss", "name": "c1", "agent": "f1", "text": "wrong"}, "campaign c1 has ended; its data is in "}, // no confirmed
		{map[string]any{"action": "dismiss", "name": "c1", "agent": "f1", "text": "wrong", "confirmed": true}, "campaign c1 has ended; its data is in "},
		{map[string]any{"action": "restore", "name": "c1"}, "agent (the finding id) are required"},
		{map[string]any{"action": "restore", "name": "c1", "agent": "a/1"}, "campaign c1 has ended; its data is in "},
		{map[string]any{"action": "restore", "name": "c1", "agent": "a/1", "text": "fine after all"}, "campaign c1 has ended; its data is in "},
	} {
		msg, isErr := callText(t, s, "lattice_pool", tc.call)
		if !isErr || !strings.Contains(msg, tc.want) {
			t.Errorf("%v: %q (error %v), want %q", tc.call, msg, isErr, tc.want)
		}
	}
	if !strings.Contains(poolToolDef.Description, "dismiss (name=campaign id, agent=finding id, text=why)") ||
		!strings.Contains(poolToolDef.Description, "restore (same, text optional) puts a dismissed one back") {
		t.Error("the lattice_pool description does not say what dismiss and restore take")
	}
	if strings.Contains(poolToolDef.Description, "confirmed=true after") || strings.Contains(poolToolDef.Description, "ask the user first, then call with confirmed") {
		t.Error("the lattice_pool description still asks for a confirmation to dismiss")
	}
}

// A running campaign's dismiss and restore go on to read the findings: the
// call is not stopped for want of confirmed=true.
func TestPoolDismissNeedsNoConfirmation(t *testing.T) {
	f, s := spawnHome(t, "")
	dir := campaign.Dir(f.Home, "c2")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "campaign.toml"), []byte("[campaign]\npool = \"nopool\"\n[unit.a]\ngoal = \"x\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := (campaign.Log{Path: filepath.Join(dir, "state.jsonl")}).Append(
		campaign.Event{At: time.Now(), Ev: campaign.EvStarted, Unit: "a", Attempt: 1, Agent: "c2-a-1", Box: campaign.LocalBox},
	); err != nil {
		t.Fatal(err)
	}
	for _, call := range []map[string]any{
		{"action": "dismiss", "name": "c2", "agent": "a/1", "text": "wrong"},
		{"action": "restore", "name": "c2", "agent": "a/1"},
	} {
		// Past the confirmation the call opens the campaign's pool, which a
		// test is refused: that refusal is how far it must get.
		msg, isErr := callText(t, s, "lattice_pool", call)
		if !isErr || !strings.Contains(msg, modalx.ErrUnderTest.Error()) {
			t.Errorf("%v: %q (error %v): want the call to go past any confirmation, to the pool", call, msg, isErr)
		}
	}
}

func TestCampaignHintNamesTheFindingsAction(t *testing.T) {
	got := campaignHint("no open findings (1 withdrawn; all=true lists them)\n")
	if want := "no open findings (1 withdrawn; findings all=true lists them)\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := campaignHint("· a\n"); got != "· a\n" {
		t.Errorf("changed %q", got)
	}
}

// A pool agent nobody has gets where agent names come from: a guessed name
// is often a campaign unit's id.
func TestPoolAgentHint(t *testing.T) {
	err := agentHint("gw", fmt.Errorf("pool gw: %w %q", poolctl.ErrNoAgent, "grid-019"))
	want := `pool gw: no agent "grid-019" (action=status name=gw lists the pool's agents; a campaign unit takes send with name=the campaign id)`
	if err == nil || err.Error() != want || !errors.Is(err, poolctl.ErrNoAgent) {
		t.Errorf("got %v", err)
	}
	other := errors.New("modal down")
	if got := agentHint("gw", other); !errors.Is(got, other) || got.Error() != other.Error() {
		t.Errorf("other errors pass through: got %v", got)
	}
	if desc := poolToolDef.InputSchema["properties"].(map[string]any)["agent"].(map[string]any)["description"].(string); !strings.Contains(desc, "a name status (name=pool) lists") {
		t.Errorf("agent arg does not say where pool agents come from: %q", desc)
	}
}
