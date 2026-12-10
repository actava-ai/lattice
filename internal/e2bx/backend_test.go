package e2bx

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// A pod's create: the template, the pool's tags, the cells' variables
// (never the spec), whole vCPUs and memory in the template's steps, the
// lease as its timeout (the pool's shorter timeout when it is shorter),
// internet on, and an idempotency key.
func TestCreateBody(t *testing.T) {
	for _, tc := range []struct {
		name     string
		timeout  time.Duration
		wantSecs int
	}{
		{"lease", 12 * time.Hour, 1800},
		{"a shorter timeout", 10 * time.Minute, 600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, c := newFake(t, nil)
			p := testPool(t, c, pool.E2BPro, func(cfg *pool.Config) { cfg.Timeout = tc.timeout })
			if err := p.SetCellEnv(t.Context(), map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "tok"}); err != nil {
				t.Fatal(err)
			}
			spec, _ := json.Marshal(pool.Spec{Pool: "p1", Sandbox: "w1"})
			if _, err := p.StartPod(t.Context(), "w1", pool.PodStart{Bin: pool.Bin("abc"), Spec: spec, CPU: 1.5, MemoryMiB: 2000}); err != nil {
				t.Fatal(err)
			}
			mk := f.at("POST /v2/sandboxes")
			pod := mk[len(mk)-1]
			if pod.Header.Get("Idempotency-Key") == "" || pod.Header.Get("X-API-Key") != "e2b_secret" {
				t.Errorf("headers %v", pod.Header)
			}
			var b struct {
				TemplateID string            `json:"templateID"`
				Timeout    int               `json:"timeout"`
				CPU        int               `json:"cpuCount"`
				Mem        int               `json:"memoryMB"`
				Metadata   map[string]string `json:"metadata"`
				EnvVars    map[string]string `json:"envVars"`
				Internet   bool              `json:"allow_internet_access"`
			}
			decode(t, pod.Body, &b)
			if b.TemplateID != "tpl-1" || b.Timeout != tc.wantSecs || b.CPU != 2 || b.Mem != 2048 || !b.Internet {
				t.Errorf("body %+v", b)
			}
			if b.Metadata[MetaPool] != "p1" || b.Metadata[MetaRole] != "pod" || b.Metadata[MetaBox] != "w1" {
				t.Errorf("metadata %v", b.Metadata)
			}
			if b.EnvVars["CLAUDE_CODE_OAUTH_TOKEN"] != "tok" || b.EnvVars[pool.SpecEnv] != "" {
				t.Errorf("envVars %v: the cells' variables, not the spec", b.EnvVars)
			}
		})
	}
}

// A pod starts detached as root: its binary fetched from the hub's store
// (tokens from the environment, never the line), made executable, then
// `lattice pod run` without the store's variables; its spec names the
// store at the hub's public URL, with the hub's traffic token.
func TestStartPodCommand(t *testing.T) {
	f, c := newFake(t, nil)
	p := testPool(t, c, pool.E2BHobby, nil)
	spec, _ := json.Marshal(pool.Spec{Pool: "p1", Sandbox: "w1", Volume: &pool.RelayVolume})
	id, err := p.StartPod(t.Context(), "w1", pool.PodStart{Bin: pool.Bin("abc123"), Spec: spec})
	if err != nil {
		t.Fatal(err)
	}
	hub := p.loadHub()
	if hub.ID == "" || hub.ID == id {
		t.Fatalf("hub %+v pod %s", hub, id)
	}
	starts := f.startsTo(id)
	if len(starts) != 1 {
		t.Fatalf("%d starts in the pod", len(starts))
	}
	st := starts[0]
	line := strings.Join(st.Process.Args, " ")
	if miss := hasAll(line, `curl -fsS`, `Authorization: Bearer $LATTICE_STORE_TOKEN`, `e2b-traffic-access-token: $LATTICE_STORE_TRAFFIC`,
		`"$LATTICE_STORE_URL/v1/file?path=bin%2Flattice-abc123"`, `chmod 755 '/usr/local/bin/lattice'`,
		`env -u LATTICE_STORE_TOKEN -u LATTICE_STORE_TRAFFIC -u LATTICE_STORE_URL /usr/local/bin/lattice pod run`); miss != "" {
		t.Errorf("start line %q lacks %q", line, miss)
	}
	if strings.Contains(line, hub.Token) || strings.Contains(line, "traffic-"+hub.ID) {
		t.Error("a token is on the command line")
	}
	envs := st.Process.Envs
	if envs[pool.StoreTokenEnv] != hub.Token || envs["LATTICE_STORE_TRAFFIC"] != "traffic-"+hub.ID || envs["LATTICE_STORE_URL"] != "https://7070-"+hub.ID+".e2b.test" {
		t.Errorf("store variables %v", envs)
	}
	var got pool.Spec
	if err := json.Unmarshal([]byte(envs[pool.SpecEnv]), &got); err != nil {
		t.Fatal(err)
	}
	if got.Store == nil || got.Store.URL != "https://7070-"+hub.ID+".e2b.test" || got.Store.Token != hub.Token || got.Store.Headers[TrafficHeader] != "traffic-"+hub.ID || got.Volume == nil || !got.Volume.Relay {
		t.Errorf("spec %+v store %+v", got, got.Store)
	}
	if st.Stdin {
		t.Error("a pod's start asks for stdin")
	}
}

// A new hub: a small sandbox, the laptop's binary put in it and made
// executable, the store started detached with a token the laptop made (in
// its environment, kept in hub.json at 0600 with the traffic token), and
// waited for. A second Hub finds it and starts nothing.
func TestHubStart(t *testing.T) {
	f, c := newFake(t, nil)
	p := testPool(t, c, pool.E2BPro, nil)
	id, err := p.Hub(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var b struct {
		CPU      int               `json:"cpuCount"`
		Mem      int               `json:"memoryMB"`
		Timeout  int               `json:"timeout"`
		Metadata map[string]string `json:"metadata"`
	}
	decode(t, f.at("POST /v2/sandboxes")[0].Body, &b)
	if b.CPU != 1 || b.Mem != 1024 || b.Timeout != 1800 || b.Metadata[MetaRole] != "hub" {
		t.Errorf("hub body %+v", b)
	}
	if got := f.file(id, "/usr/local/bin/lattice"); got != "ELF-binary" {
		t.Errorf("the hub's binary is %q", got)
	}
	starts := f.startsTo(id)
	if len(starts) != 3 {
		t.Fatalf("%d starts in the hub, want chmod, store, ready", len(starts))
	}
	if a := strings.Join(starts[0].Process.Args, " "); !strings.HasSuffix(a, "chmod 755 /usr/local/bin/lattice") {
		t.Errorf("first start %q", a)
	}
	store := starts[1]
	if a := strings.Join(store.Process.Args, " "); hasAll(a, "pod store --listen :7070", "/root/.lattice/store-token") != "" {
		t.Errorf("store start %q", a)
	}
	tok := store.Process.Envs[pool.StoreTokenEnv]
	if len(tok) != 64 || strings.Contains(strings.Join(store.Process.Args, " "), tok) {
		t.Errorf("store token %q: 32 random bytes, in the environment only", tok)
	}
	if a := strings.Join(starts[2].Process.Args, " "); !strings.Contains(a, "127.0.0.1:7070/v1/id") || starts[2].Process.Envs[pool.StoreTokenEnv] != tok {
		t.Errorf("ready check %q", a)
	}
	fi, err := os.Stat(p.hubPath())
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("hub.json %v %v", fi, err)
	}
	if st := p.loadHub(); st.ID != id || st.Token != tok || st.Traffic != "traffic-"+id || st.Domain != "e2b.test" {
		t.Errorf("hub state %+v", st)
	}
	again, err := p.Hub(t.Context())
	if err != nil || again != id || len(f.at("POST /v2/sandboxes")) != 1 {
		t.Errorf("second Hub %q %v after %d creates", again, err, len(f.at("POST /v2/sandboxes")))
	}
}

// A hub whose store does not answer is killed and made once more; after
// that the error says where its log is, and no hub.json is left.
func TestHubStartFails(t *testing.T) {
	f, c := newFake(t, nil)
	f.start = func(w http.ResponseWriter, _ *http.Request, req startReq) {
		code := 0
		if strings.Contains(strings.Join(req.Process.Args, " "), "/v1/id") {
			code = 1
		}
		s := newStream(w)
		s.event(map[string]any{"start": map[string]any{"pid": 7}})
		s.event(map[string]any{"end": map[string]any{"exitCode": code, "exited": true}})
		s.end(nil)
	}
	p := testPool(t, c, pool.E2BPro, nil)
	_, err := p.Hub(t.Context())
	if err == nil || !strings.Contains(err.Error(), "store.log") {
		t.Fatalf("err %v", err)
	}
	if n, k := len(f.at("POST /v2/sandboxes")), len(f.at("DELETE /sandboxes/sb1"))+len(f.at("DELETE /sandboxes/sb2")); n != 2 || k != 2 {
		t.Errorf("%d creates and %d kills, want 2 and 2", n, k)
	}
	if _, err := os.Stat(p.hubPath()); !os.IsNotExist(err) {
		t.Errorf("hub.json left: %v", err)
	}
}

// A hub running that this laptop has no state for is read back: its
// tokens by a connect, the store's token from the hub.
func TestHubReadBack(t *testing.T) {
	f, c := newFake(t, nil)
	f.boxes["hub9"] = map[string]string{MetaPool: "p1", MetaRole: "hub", MetaBox: "hub"}
	f.start = func(w http.ResponseWriter, _ *http.Request, _ startReq) {
		s := newStream(w)
		s.event(map[string]any{"start": map[string]any{"pid": 7}})
		s.event(map[string]any{"data": map[string]any{"stdout": "c3RvcmUtdG9r"}}) // "store-tok"
		s.event(map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
		s.end(nil)
	}
	p := testPool(t, c, pool.E2BPro, nil)
	id, err := p.Hub(t.Context())
	if err != nil || id != "hub9" {
		t.Fatalf("hub %q %v", id, err)
	}
	if st := p.loadHub(); st.Token != "store-tok" || st.Traffic != "traffic-hub9" {
		t.Errorf("state %+v", st)
	}
	if len(f.at("POST /v2/sandboxes")) != 0 {
		t.Error("a hub was made beside the one running")
	}
}

// The pool's sandboxes are listed by its tag, page by page.
func TestRunningPages(t *testing.T) {
	f, c := newFake(t, map[string]http.HandlerFunc{
		"GET /v2/sandboxes": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("nextToken") == "" {
				w.Header().Set("X-Next-Token", "page2")
				reply(w, 200, []any{map[string]any{"sandboxID": "a", "metadata": map[string]string{MetaRole: "hub"}}})
				return
			}
			reply(w, 200, []any{map[string]any{"sandboxID": "b", "metadata": map[string]string{MetaRole: "pod"}}})
		},
	})
	p := testPool(t, c, pool.E2BPro, nil)
	got, err := p.Running(t.Context())
	if err != nil || len(got) != 2 || !got["a"] || !got["b"] {
		t.Fatalf("running %v %v", got, err)
	}
	reqs := f.at("GET /v2/sandboxes")
	q := reqs[len(reqs)-1].Query
	if hasAll(q, "metadata=lattice-pool%3Dp1", "state=running", "nextToken=page2") != "" {
		t.Errorf("query %q", q)
	}
	hubs, busy, err := p.Idle(t.Context())
	if err != nil || len(hubs) != 1 || hubs[0] != "a" || !busy {
		t.Errorf("idle %v %v %v", hubs, busy, err)
	}
}

// Killing a sandbox already gone is not an error.
func TestTerminateGone(t *testing.T) {
	f, c := newFake(t, nil)
	p := testPool(t, c, pool.E2BPro, nil)
	if err := p.Terminate(t.Context(), "gone"); err != nil {
		t.Fatalf("err %v", err)
	}
	if len(f.at("DELETE /sandboxes/gone")) != 1 {
		t.Error("no delete sent")
	}
}

// A pod's refresh is `lattice pod sync` in it; a check sandbox gets the
// binary from the store at its path under /lattice.
func TestRefreshAndStage(t *testing.T) {
	f, c := newFake(t, nil)
	f.boxes["w1"] = map[string]string{MetaPool: "p1", MetaRole: "pod"}
	p := testPool(t, c, pool.E2BPro, nil)
	if err := p.Refresh(t.Context(), "w1"); err != nil {
		t.Fatal(err)
	}
	if a := strings.Join(f.startsTo("w1")[0].Process.Args, " "); !strings.HasSuffix(a, "/usr/local/bin/lattice pod sync") {
		t.Errorf("refresh %q", a)
	}
	if err := p.StageBinary(t.Context(), "w1", pool.Bin("abc")); err != nil {
		t.Fatal(err)
	}
	st := f.startsTo("w1")[1]
	if a := strings.Join(st.Process.Args, " "); hasAll(a, "path=bin%2Flattice-abc", "-o '/lattice/bin/lattice-abc'", "chmod 755") != "" || st.Process.Envs[pool.StoreTokenEnv] == "" {
		t.Errorf("stage %q %v", a, st.Process.Envs)
	}
}

// Put and Get go through envd's file API; Get leaves nothing on failure.
func TestPutGet(t *testing.T) {
	f, c := newFake(t, nil)
	f.boxes["h"] = map[string]string{MetaPool: "p1", MetaRole: "hub"}
	p := testPool(t, c, pool.E2BPro, nil)
	dir := t.TempDir()
	src := dir + "/units.json"
	if err := os.WriteFile(src, []byte(`{"u":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := p.Put(t.Context(), "h", src, "/lattice/runs/x/units.json"); err != nil {
		t.Fatal(err)
	}
	if err := p.Get(t.Context(), "h", "/lattice/runs/x/units.json", dir+"/back"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dir + "/back"); string(b) != `{"u":1}` {
		t.Errorf("came back %q", b)
	}
	if err := p.Get(t.Context(), "h", "/nope", dir+"/none"); err == nil {
		t.Error("a missing file came back")
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 2 {
		t.Errorf("files left: %v", ents)
	}
}

// A spec too big for a pod's environment is refused before any create.
func TestStartPodTooBig(t *testing.T) {
	f, c := newFake(t, nil)
	p := testPool(t, c, pool.E2BPro, nil)
	spec, _ := json.Marshal(pool.Spec{Pool: "p1", Agents: []pool.Agent{{Name: "a", Prompt: strings.Repeat("x", MaxEnv)}}})
	_, err := p.StartPod(t.Context(), "w1", pool.PodStart{Bin: pool.Bin("abc"), Spec: spec})
	if err == nil || !strings.Contains(err.Error(), "fewer agents") {
		t.Fatalf("err %v", err)
	}
	for _, r := range f.at("POST /v2/sandboxes") {
		if strings.Contains(string(r.Body), `"pod"`) {
			t.Error("a pod was created")
		}
	}
}

// A new process finds the hub its hub.json names and runs commands in it:
// a list gives no envd token, so it reads the hub once for one.
func TestHubFoundByANewProcess(t *testing.T) {
	f, c := newFake(t, nil)
	p := testPool(t, c, pool.E2BPro, nil)
	id, err := p.Hub(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	q, err := open(t.Context(), c, p.Cfg, p.dir, p.bin)
	if err != nil {
		t.Fatal(err)
	}
	again, err := q.Hub(t.Context())
	if err != nil || again != id {
		t.Fatalf("hub %q %v, want %q", again, err, id)
	}
	if code, err := q.Exec(t.Context(), id, []string{"true"}, pool.ExecOpts{}); err != nil || code != 0 {
		t.Fatalf("exec in the hub: %d %v", code, err)
	}
	src := t.TempDir() + "/f"
	if err := os.WriteFile(src, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := q.Put(t.Context(), id, src, "/lattice/f"); err != nil {
		t.Fatalf("put in the hub: %v", err)
	}
	if n := len(f.at("POST /v2/sandboxes")); n != 1 {
		t.Errorf("%d creates", n)
	}
}

// A hub killed a moment ago (lattice pool down) is listed a while yet,
// but reads of it fail 404: the next process starts a new hub rather than
// failing on the old one, as a live run did.
func TestHubJustKilledIsPassedOver(t *testing.T) {
	var gone atomic.Value
	gone.Store("")
	var f *fake
	f, c := newFake(t, map[string]http.HandlerFunc{
		"GET /sandboxes/{id}": func(w http.ResponseWriter, r *http.Request) {
			if r.PathValue("id") == gone.Load() {
				reply(w, 404, map[string]any{"code": 404, "message": "not found"})
				return
			}
			f.get(w, r)
		},
		"POST /v2/sandboxes/{id}/connect": func(w http.ResponseWriter, r *http.Request) {
			if r.PathValue("id") == gone.Load() {
				reply(w, 404, map[string]any{"code": 404, "message": "not found"})
				return
			}
			f.connect(w, r)
		},
	})
	p := testPool(t, c, pool.E2BPro, nil)
	old, err := p.Hub(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	gone.Store(old)
	q, err := open(t.Context(), c, p.Cfg, p.dir, p.bin)
	if err != nil {
		t.Fatal(err)
	}
	id, err := q.Hub(t.Context())
	if err != nil || id == old || id == "" {
		t.Fatalf("hub %q %v, want a new one beside the gone %q", id, err, old)
	}
	if st := q.loadHub(); st.ID != id {
		t.Errorf("hub.json names %q, want %q", st.ID, id)
	}
}

// A create whose first try E2B still runs is asked again with the same
// key until its answer comes: one sandbox, not two.
func TestCreateInProgress(t *testing.T) {
	var n atomic.Int32
	var f *fake
	f, c := newFake(t, map[string]http.HandlerFunc{
		"POST /v2/sandboxes": func(w http.ResponseWriter, r *http.Request) {
			if n.Add(1) <= 3 {
				w.Header().Set("Should-Retry", "false")
				reply(w, 409, map[string]any{"code": 409, "message": "in progress", "error_code": "idempotency_in_progress"})
				return
			}
			f.create(w, r)
		},
	})
	p := testPool(t, c, pool.E2BPro, nil)
	id, err := p.StartCheck(t.Context())
	if err != nil || id == "" {
		t.Fatalf("check sandbox %q %v", id, err)
	}
	reqs := f.at("POST /v2/sandboxes")
	if len(reqs) != 4 {
		t.Fatalf("%d creates sent, want 4", len(reqs))
	}
	for _, r := range reqs {
		if r.Header.Get("Idempotency-Key") != reqs[0].Header.Get("Idempotency-Key") {
			t.Error("a retry changed its idempotency key")
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.boxes) != 1 {
		t.Errorf("%d sandboxes made", len(f.boxes))
	}
}
