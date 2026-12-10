package pod

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
	"github.com/actava-ai/lattice/internal/testenv"
)

func TestMain(m *testing.M) { os.Exit(testenv.Main(m)) }

// testTmux starts no server; it names a socket under a short /tmp dir (a
// t.TempDir path on macOS is longer than a unix socket path may be) and
// kills the server when the test ends.
func testTmux(t *testing.T) Tmux {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}
	dir, err := os.MkdirTemp("/tmp", "lattice-test-") //nolint:usetesting // a t.TempDir path is too long for a unix socket on macOS
	if err != nil {
		t.Fatal(err)
	}
	tm := Tmux{Socket: filepath.Join(dir, "lattice-test-pod")}
	t.Cleanup(func() {
		_, _ = tm.Run(context.Background(), "kill-server") // already gone when every agent ended
		os.RemoveAll(dir)
	})
	return tm
}

func readStatus(t *testing.T, root, agent string) (pool.Status, bool) {
	t.Helper()
	r, err := Index(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range r.Agents {
		if st.Name == agent {
			return st, true
		}
	}
	return pool.Status{}, false
}

func poll(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(50 * time.Millisecond) //nolint:forbidigo // polling a real tmux server with a deadline
	}
}

func newPod(t *testing.T, agents ...pool.Agent) (*Pod, string) {
	t.Helper()
	root := t.TempDir()
	for i := range agents {
		agents[i].Dir = t.TempDir()
	}
	return &Pod{
		Spec: pool.Spec{Pool: "p", Sandbox: "box", Agents: agents}, Root: root, Local: t.TempDir(), Tmux: testTmux(t),
		Tick: 100 * time.Millisecond, Idle: 400 * time.Millisecond, Linger: 200 * time.Millisecond, MinWrite: time.Millisecond,
	}, root
}

func TestRunEndsWhenEveryAgentExits(t *testing.T) {
	p, root := newPod(t,
		pool.Agent{Name: "ok", Argv: []string{"sh", "-c", "echo hi; exit 0"}},
		pool.Agent{Name: "bad", Argv: []string{"sh", "-c", "echo oops; exit 3"}},
	)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if err := p.Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, tc := range []struct {
		agent, state string
		exit         int
	}{{"ok", pool.Done, 0}, {"bad", pool.Failed, 3}} {
		st, ok := readStatus(t, root, tc.agent)
		if !ok || st.State != tc.state || st.Exit == nil || *st.Exit != tc.exit {
			t.Errorf("%s: got %+v, want state %s exit %d", tc.agent, st, tc.state, tc.exit)
		}
		if st.Pool != "p" || st.Sandbox != "box" {
			t.Errorf("%s: pool/sandbox = %s/%s", tc.agent, st.Pool, st.Sandbox)
		}
	}
	r, err := Index(root)
	if err != nil || len(r.Agents) != 2 || len(r.Pods) != 1 || r.Pods[0].Box != "box" {
		t.Fatalf("Index = %+v, %v; want one pod with 2 agents", r, err)
	}
}

func TestMailIsDeliveredAndRemoved(t *testing.T) {
	p, root := newPod(t, pool.Agent{Name: "listener", Argv: []string{"cat"}})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- p.Run(ctx) }()
	defer func() {
		cancel()
		<-done
	}()
	poll(t, "listener's first status", func() bool { _, ok := readStatus(t, root, "listener"); return ok })
	if _, err := Send(root, "tester", "listener", "hello there", time.Now()); err != nil {
		t.Fatal(err)
	}
	if got, _ := Pending(root); len(got) != 1 || got[0] != "listener" {
		t.Errorf("Pending = %v, want [listener]", got)
	}
	poll(t, "the mail on the listener's screen", func() bool {
		pane, err := p.Tmux.Read(ctx, "listener")
		return err == nil && strings.Contains(pane.Text, "[mail from tester] hello there")
	})
	poll(t, "the inbox to empty", func() bool { got, _ := Pending(root); return len(got) == 0 })
	poll(t, "the listener to go idle", func() bool { st, _ := readStatus(t, root, "listener"); return st.State == pool.Idle })
}

func TestSendRefusesABadName(t *testing.T) {
	if _, err := Send(t.TempDir(), "a", "../etc", "x", time.Now()); err == nil {
		t.Fatal("Send to ../etc: want an error")
	}
}

func TestLastLine(t *testing.T) {
	for in, want := range map[string]string{"a\nb\n\n  \n": "b", "": "", "  x  ": "x"} {
		if got := LastLine(in); got != want {
			t.Errorf("LastLine(%q) = %q, want %q", in, got, want)
		}
	}
}

// A worker pod starts what lands in its inbox, records each one's exit and
// spend, and keeps running when they end.
func TestWorkerTakesAssignments(t *testing.T) {
	p, root := newPod(t)
	p.Spec.Worker, p.Spec.Slots = true, 4
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- p.Run(ctx) }()
	defer func() {
		cancel()
		<-done
	}()
	poll(t, "the pod file", func() bool { r, _ := Index(root); return len(r.Pods) == 1 })
	agents := []pool.Agent{
		{Name: "u1", Campaign: "c", Unit: "u1", Attempt: 1, Peers: "headlines", Dir: t.TempDir(), Argv: []string{"sh", "-c", `echo 0.125 > "$LATTICE_SPEND_FILE"; echo found > "$LATTICE_UNIT_DIR/summary.md"; echo $LATTICE_PEERS > "$LATTICE_UNIT_DIR/peers"`}},
		{Name: "u2", Campaign: "c", Unit: "u2", Attempt: 1, Dir: t.TempDir(), Argv: []string{"sh", "-c", "echo oops; exit 4"}},
	}
	if err := Enqueue(p.Local, agents, time.Now()); err != nil {
		t.Fatal(err)
	}
	poll(t, "both units to end", func() bool {
		a, _ := readStatus(t, root, "u1")
		b, _ := readStatus(t, root, "u2")
		return a.Finished() && b.Finished()
	})
	a, _ := readStatus(t, root, "u1")
	b, _ := readStatus(t, root, "u2")
	if a.State != pool.Done || a.SpendUSD != 0.125 || a.Unit != "u1" || b.State != pool.Failed || *b.Exit != 4 || b.Line != "oops" {
		t.Fatalf("u1 %+v, u2 %+v", a, b)
	}
	if got, err := os.ReadFile(filepath.Join(root, "runs", "c", "units", "u1", "summary.md")); err != nil || strings.TrimSpace(string(got)) != "found" {
		t.Errorf("unit dir: %q, %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(root, "runs", "c", "units", "u1", "peers")); err != nil || strings.TrimSpace(string(got)) != "headlines" {
		t.Errorf("LATTICE_PEERS: %q, %v", got, err)
	}
	select {
	case err := <-done:
		t.Fatalf("worker pod exited when its agents ended: %v", err)
	default:
	}
}

func TestMeter(t *testing.T) {
	stream := strings.Join([]string{
		`{"type":"system","subtype":"init"}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Looking at the data\nmore"},{"type":"tool_use","name":"Bash","input":{"command":"ls"}}]}}`,
		`not json`,
		`{"type":"result","subtype":"success","is_error":false,"total_cost_usd":0.0421,"num_turns":3}`,
	}, "\n")
	spend := filepath.Join(t.TempDir(), "spend")
	var out strings.Builder
	res, err := Meter(strings.NewReader(stream), &out, spend)
	if err != nil || !res.Seen || res.IsError || res.CostUSD != 0.0421 || res.Turns != 3 {
		t.Fatalf("Meter = %+v, %v", res, err)
	}
	for _, want := range []string{"● Looking at the data", "→ Bash", "not json", "result: success · 3 turns · $0.0421", BetweenTurns} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	if LastLine(out.String()) != BetweenTurns {
		t.Errorf("last line %q, want the between-turns line", LastLine(out.String()))
	}
	if b, _ := os.ReadFile(spend); strings.TrimSpace(string(b)) != "0.042100" {
		t.Errorf("spend file %q", b)
	}
}

// Codex's `codex exec --json` stream, as captured from Codex CLI 0.167.2
// (2026-12-01): a reply, a shell step and the turn's usage; then a turn
// that failed on a bad key, whose error is what the unit last said.
func TestMeterCodex(t *testing.T) {
	for _, c := range []struct {
		name, stream, said string
		isErr              bool
		tokens             int
		lines              []string
	}{
		{"done", strings.Join([]string{
			`{"type":"thread.started","thread_id":"t1"}`,
			`{"type":"turn.started"}`,
			`{"type":"item.completed","item":{"id":"item_2","type":"agent_message","text":"I’ll run the command now.\n"}}`,
			`{"type":"item.started","item":{"id":"item_3","type":"command_execution","command":"/bin/zsh -lc 'echo hi > out.txt'","aggregated_output":"","exit_code":null,"status":"in_progress"}}`,
			`{"type":"item.completed","item":{"id":"item_3","type":"command_execution","command":"/bin/zsh -lc 'echo hi > out.txt'","aggregated_output":"","exit_code":0,"status":"completed"}}`,
			`{"type":"item.completed","item":{"id":"item_4","type":"agent_message","text":"OK"}}`,
			`{"type":"turn.completed","usage":{"input_tokens":41237,"cached_input_tokens":34048,"output_tokens":49}}`,
		}, "\n"), "OK", false, 41286, []string{"● I’ll run the command now.", "→ shell /bin/zsh -lc 'echo hi > out.txt'", "● OK", "result: success · 1 turns · 41286 tokens"}},
		{"bad key", strings.Join([]string{
			`{"type":"thread.started","thread_id":"t2"}`,
			`{"type":"error","message":"Reconnecting... 2/5 (unexpected status 401 Unauthorized)"}`,
			`{"type":"turn.failed","error":{"message":"unexpected status 401 Unauthorized: Incorrect API key provided: sk-b…, auth error code: invalid_api_key"}}`,
		}, "\n"), "unexpected status 401 Unauthorized: Incorrect API key provided: sk-b…, auth error code: invalid_api_key", true, 0, []string{"result: error · unexpected status 401"}},
	} {
		var out strings.Builder
		res, err := Meter(strings.NewReader(c.stream), &out, "")
		if err != nil || !res.Seen || res.IsError != c.isErr || res.Said != c.said || res.Tokens != c.tokens || res.CostUSD != 0 {
			t.Errorf("%s: Meter = %+v, %v", c.name, res, err)
		}
		for _, want := range c.lines {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%s: output lacks %q:\n%s", c.name, want, out.String())
			}
		}
	}
}

func TestDiscoverAndFeed(t *testing.T) {
	root := t.TempDir()
	t0 := time.Unix(100, 0)
	for i, d := range []pool.Discovery{
		{At: t0, Agent: "a", Campaign: "c", Unit: "u1", Headline: "first"},
		{At: t0.Add(time.Second), Agent: "b", Campaign: "c", Unit: "u2", Importance: pool.High, Headline: "second"},
		{At: t0.Add(2 * time.Second), Agent: "c", Pool: "p", Headline: "pool-level"},
	} {
		if _, err := Discover(root, d); err != nil {
			t.Fatalf("discover %d: %v", i, err)
		}
	}
	got, err := Feed(root, "c", 10)
	if err != nil || len(got) != 2 || got[0].Headline != "second" || got[0].Importance != pool.High || got[1].Importance != "normal" {
		t.Fatalf("Feed(c) = %+v, %v", got, err)
	}
	if got, _ := Feed(root, "p", 1); len(got) != 1 || got[0].Headline != "pool-level" {
		t.Errorf("Feed(p) = %+v", got)
	}
	if _, err := Discover(root, pool.Discovery{Agent: "a", Campaign: "c"}); err == nil {
		t.Error("empty headline: want an error")
	}
	for _, action := range []string{"replace", "retract", "dismiss"} {
		_, err := Discover(root, pool.Discovery{Agent: "a", Campaign: "c", Action: action, Target: "x", Reason: "y"})
		if blank := action == "replace"; (err != nil) != blank {
			t.Errorf("%s without a headline: err %v, want an error only for replace", action, err)
		}
	}
}

// A pod's two files: the newer sequence wins, and a torn one is skipped
// for the other (S4).
func TestIndexTakesTheNewestWholeFile(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "pods")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name string, f pool.PodFile) {
		t.Helper()
		if err := writeInPlace(filepath.Join(dir, name), f); err != nil {
			t.Fatal(err)
		}
	}
	write("b.0.json", pool.PodFile{Seq: 4, Box: "b", Agents: []pool.Status{{Name: "old"}}})
	write("b.1.json", pool.PodFile{Seq: 5, Box: "b", Agents: []pool.Status{{Name: "new"}}})
	if r, _ := Index(root); len(r.Agents) != 1 || r.Agents[0].Name != "new" {
		t.Fatalf("newest: %+v", r.Agents)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.1.json"), []byte(`{"seq":6,"box":"b","agen`), 0o644); err != nil {
		t.Fatal(err)
	}
	if r, _ := Index(root); len(r.Agents) != 1 || r.Agents[0].Name != "old" || len(r.Pods) != 1 {
		t.Fatalf("torn newer file: %+v", r)
	}
}

func TestGather(t *testing.T) {
	root := t.TempDir()
	for i := range 150 {
		dir := filepath.Join(root, fmt.Sprintf("u-%03d", i))
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, "out.txt"), []byte(fmt.Sprintf("result %d", i)), 0o644)
	}
	var out strings.Builder
	n, err := Gather(filepath.Join(root, "u-*", "out.txt"), &out, 8)
	if err != nil || n != 150 {
		t.Fatalf("Gather = %d, %v", n, err)
	}
	if !strings.Contains(out.String(), "u-000/out.txt <==\nresult 0\n") || strings.Count(out.String(), "==> ") != 150 {
		t.Errorf("output:\n%s", out.String()[:200])
	}
	_ = os.MkdirAll(filepath.Join(root, "u-999"), 0o755) // a dir without the file is skipped
	if n, _ := Gather(filepath.Join(root, "u-*", "out.txt"), io.Discard, 8); n != 150 {
		t.Errorf("with an empty dir: %d files", n)
	}
}

func TestFeedReadsEveryRecord(t *testing.T) {
	root := t.TempDir()
	t0 := time.Unix(1000, 0)
	for i := range 250 {
		d := pool.Discovery{At: t0.Add(time.Duration(i) * time.Millisecond), Agent: "a", Campaign: "c", Headline: fmt.Sprint("h", i)}
		if _, err := Discover(root, d); err != nil {
			t.Fatalf("discover %d: %v", i, err)
		}
	}
	got, err := Feed(root, "c", 0)
	if err != nil || len(got) != 250 {
		t.Fatalf("Feed(c, 0) = %d records, %v; want 250", len(got), err)
	}
	for _, d := range got {
		want := strings.TrimSuffix(pool.FeedName(d.Agent, d.At), ".json")
		if d.ID != want {
			t.Fatalf("ID = %q, want %q", d.ID, want)
		}
	}
	if got, _ := Feed(root, "c", 7); len(got) != 7 {
		t.Errorf("Feed(c, 7) = %d records, want 7", len(got))
	}
}
