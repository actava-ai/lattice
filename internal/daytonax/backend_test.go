package daytonax

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

func testPool(c *Client, a Account) *Pool {
	cfg := pool.Defaults("sci")
	cfg.Provider, cfg.Secrets, cfg.Region = pool.ProviderDaytona, []string{"github", "data-key"}, "us"
	return &Pool{Cfg: cfg, c: c, acct: a, prepared: true}
}

// A create asks for the config's cores (as on Modal) in steps of half a
// core rounded up, MiB, a lifetime always set and capped, the volume at /lattice, the pool's
// labels and secrets, and a fresh idempotency key.
func TestCreateBody(t *testing.T) {
	a := Account{MaxCores: 4, MaxMemoryMiB: 8192, MaxTimeout: time.Hour}
	p := testPool(nil, a)
	for _, tc := range []struct {
		name    string
		b       box
		cores   float64
		mem     int
		seconds int
	}{
		{"cpu is cores", box{name: "w1", role: "pod", cpu: 2, mem: 2048, timeout: 30 * time.Minute}, 2, 2048, 1800},
		{"at least half a core", box{name: "w1", role: "pod", cpu: 0.25, mem: 512, timeout: time.Minute}, 0.5, 512, 60},
		{"half cores rounded up", box{name: "w1", role: "pod", cpu: 1.2, mem: 512, timeout: time.Minute}, 1.5, 512, 60},
		{"capped at the organization's", box{name: "w1", role: "pod", cpu: 32, mem: 65536, timeout: 24 * time.Hour}, 4, 8192, 3600},
		{"the hub", box{name: pool.HubBox, role: "hub", cpu: hubCPU, mem: hubMemory, timeout: pool.MaxTimeout}, 0.5, 1024, 3600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := p.body(tc.b)
			if b.CPU != tc.cores || b.MemoryMiB != tc.mem || b.Lifecycle.TimeoutSeconds != tc.seconds || b.Lifecycle.OnTimeout != "delete" {
				t.Errorf("cpu %v mem %d lifecycle %+v; want %v %d %ds delete", b.CPU, b.MemoryMiB, b.Lifecycle, tc.cores, tc.mem, tc.seconds)
			}
			if len(b.Volumes) != 1 || b.Volumes[0] != (volumeMount{Volume: "lattice-shared", MountPath: pool.Root}) {
				t.Errorf("volumes %+v", b.Volumes)
			}
			if b.Labels[LabelPool] != "sci" || b.Labels[LabelRole] != tc.b.role || b.Labels[LabelBox] != tc.b.name {
				t.Errorf("labels %v", b.Labels)
			}
			if b.Image != imageName(p.Cfg) || b.RegionID != "us" || len(b.IdempotencyKey) != 32 || b.IdempotencyKey == p.body(tc.b).IdempotencyKey {
				t.Errorf("image %q region %q key %q", b.Image, b.RegionID, b.IdempotencyKey)
			}
			sec, _ := json.Marshal(b.Secrets)
			if string(sec) != `["github",{"env":"DATA_KEY","name":"data-key"}]` {
				t.Errorf("secrets %s", sec)
			}
		})
	}
}

// podRoutes is a Daytona that creates sb1, which runs at once, and mints
// its end token.
func podRoutes(f **fake) map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"POST /sandboxes/sb1/access-token": func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 201, map[string]any{"access_token": "end-tok", "token_type": "Bearer", "expires_at": "2999-01-01T00:00:00Z", "operations": []string{"sandbox:delete"}})
		},
		"POST /sandboxes": func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 202, map[string]string{"id": "sb1", "status": "queued", "toolbox_proxy_url": (*f).proxy(), "access_token": "tok"})
		},
		"GET /sandboxes/sb1": func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 200, map[string]string{"id": "sb1", "status": "running", "toolbox_proxy_url": (*f).proxy()})
		},
		"POST /tb/sb1/processes": func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer tok" {
				apiErr(w, 401, "UNAUTHORIZED", "")
				return
			}
			reply(w, 201, map[string]any{"id": "p1", "state": "running"})
		},
	}
}

// StartPod creates the sandbox with the spec and the cells' env in its
// environment, then starts the pod as root, detached, with the same env
// and the end hook: the binary copied to local disk and made executable
// before `lattice pod run`, then `lattice pod end` however that ended,
// with a token that may only delete the sandbox, for its lifetime.
func TestStartPod(t *testing.T) {
	var f *fake
	f, c := newFake(t, podRoutes(&f))
	p := testPool(c, Account{})
	_ = p.SetCellEnv(t.Context(), map[string]string{"CLAUDE_TOKEN_A": "x"})
	id, err := p.StartPod(t.Context(), "w1", pool.PodStart{Bin: "/lattice/bin/lattice-abc", Spec: []byte(`{"sandbox":"w1"}`), CPU: 4, MemoryMiB: 4096})
	if err != nil || id != "sb1" {
		t.Fatalf("StartPod = %q, %v", id, err)
	}
	creates := f.at("POST /sandboxes")
	var b createBody
	decode(t, creates[0].Body, &b)
	if b.Env[pool.SpecEnv] != `{"sandbox":"w1"}` || b.Env["CLAUDE_TOKEN_A"] != "x" || b.CPU != 4 || b.MemoryMiB != 4096 || b.IdempotencyKey == "" || b.WaitSeconds != 0 {
		t.Errorf("create body %+v", b)
	}
	starts := f.at("POST /tb/sb1/processes")
	if len(starts) != 1 || strings.Contains(starts[0].Query, "waitMs") {
		t.Fatalf("starts %+v, want one, detached", starts)
	}
	var pr processReq
	decode(t, starts[0].Body, &pr)
	cmd := pr.ShellCommand
	cp, chmod, run := strings.Index(cmd, "cp '/lattice/bin/lattice-abc' /usr/local/bin/lattice"), strings.Index(cmd, "chmod 755 /usr/local/bin/lattice"), strings.Index(cmd, "lattice pod run")
	end := strings.Index(cmd, "; exec /usr/local/bin/lattice pod end")
	if pr.User != "root" || pr.Kind != "exec" || cp < 0 || chmod < cp || run < chmod || end < run {
		t.Errorf("pod start %+v: want cp, chmod 755, lattice pod run, then pod end whatever it exits, as root", pr)
	}
	if !strings.Contains(cmd, "env -u "+pool.PodEndURLEnv+" -u "+pool.PodEndTokenEnv+" /usr/local/bin/lattice pod run") {
		t.Errorf("pod run gets the end hook's variables: %s", cmd)
	}
	if pr.Env[pool.SpecEnv] != `{"sandbox":"w1"}` || pr.Env["CLAUDE_TOKEN_A"] != "x" ||
		pr.Env[pool.PodEndURLEnv] != f.srv.URL+"/sandboxes/sb1" || pr.Env[pool.PodEndTokenEnv] != "end-tok" {
		t.Errorf("pod process env %v: want the spec, the cells' env and the end hook", pr.Env)
	}
	if _, ok := b.Env[pool.PodEndTokenEnv]; ok {
		t.Errorf("the end token is in the sandbox's create env")
	}
	mints := f.at("POST /sandboxes/sb1/access-token")
	var mint struct {
		Operations []string `json:"operations"`
		TTL        int      `json:"ttl_seconds"`
	}
	decode(t, mints[0].Body, &mint)
	if len(mints) != 1 || len(mint.Operations) != 1 || mint.Operations[0] != "sandbox:delete" || mint.TTL != int(p.Cfg.Timeout.Seconds()) {
		t.Errorf("end token mint %+v, want sandbox:delete for the pod's lifetime", mint)
	}
	if p.Volume() != (pool.VolumeTraits{}) {
		t.Errorf("traits %+v, want none", p.Volume())
	}
}

// A spec and cells' env bigger than the environment holds, together, is
// refused before any call.
func TestStartPodSpecTooBig(t *testing.T) {
	for _, tc := range []struct {
		name string
		spec int
		cell int
	}{{"the spec alone", MaxSpec + 1, 0}, {"the spec and the cells' env", MaxSpec / 2, MaxSpec / 2}} {
		t.Run(tc.name, func(t *testing.T) {
			var f *fake
			f, c := newFake(t, podRoutes(&f))
			p := testPool(c, Account{})
			if tc.cell > 0 {
				_ = p.SetCellEnv(t.Context(), map[string]string{"BIG": strings.Repeat("x", tc.cell)})
			}
			_, err := p.StartPod(t.Context(), "w1", pool.PodStart{Spec: make([]byte, tc.spec)})
			if err == nil || !strings.Contains(err.Error(), "fewer agents") || len(f.seen("")) != 0 {
				t.Errorf("err %v after %d calls, want a refusal before any", err, len(f.seen("")))
			}
		})
	}
}

// A search follows next_cursor through every page; Idle splits the hubs
// from the rest.
func TestSearchPages(t *testing.T) {
	f, c := newFake(t, map[string]http.HandlerFunc{"GET /sandboxes/search": func(w http.ResponseWriter, r *http.Request) {
		var labels map[string]string
		_ = json.Unmarshal([]byte(r.URL.Query().Get("labels")), &labels)
		if labels[LabelPool] != "sci" || !strings.Contains(r.URL.Query().Get("status"), "running") {
			apiErr(w, 400, "BAD", r.URL.RawQuery)
			return
		}
		switch r.URL.Query().Get("cursor") {
		case "":
			reply(w, 200, map[string]any{"sandboxes": []map[string]any{{"id": "h1", "labels": map[string]string{LabelRole: "hub"}}}, "next_cursor": "c2"})
		case "c2":
			reply(w, 200, map[string]any{"sandboxes": []map[string]any{{"id": "w1", "labels": map[string]string{LabelRole: "pod"}}}, "next_cursor": "c3"})
		default:
			reply(w, 200, map[string]any{"sandboxes": []map[string]any{{"id": "w2", "labels": map[string]string{LabelRole: "pod"}}}, "next_cursor": nil})
		}
	}})
	p := testPool(c, Account{})
	got, err := p.Running(t.Context())
	if err != nil || len(got) != 3 || !got["h1"] || !got["w2"] {
		t.Fatalf("Running = %v, %v", got, err)
	}
	if n := len(f.seen("GET /sandboxes/search")); n != 3 {
		t.Errorf("%d pages read, want 3", n)
	}
	hubs, busy, err := p.Idle(t.Context())
	if err != nil || len(hubs) != 1 || hubs[0] != "h1" || !busy {
		t.Errorf("Idle = %v, %v, %v", hubs, busy, err)
	}
}

// Put goes through an exec's stdin.
func TestPut(t *testing.T) {
	var f *fake
	f, c := newFake(t, toolboxRoutes(&f, tbOpts{start: map[string]any{"id": "p1", "state": "terminal", "exitCode": 0}}))
	local := filepath.Join(t.TempDir(), "in")
	_ = os.WriteFile(local, []byte("payload"), 0o644)
	if err := testPool(c, Account{}).Put(t.Context(), "sb1", local, "/lattice/x/y"); err != nil {
		t.Fatal(err)
	}
	var pr processReq
	decode(t, f.at("POST /tb/sb1/processes")[0].Body, &pr)
	if pr.Stdin != "open" || !strings.Contains(strings.Join(pr.Argv, " "), `cat > "$0" /lattice/x/y`) {
		t.Errorf("put ran %+v", pr)
	}
}

// Get reads a file's bytes as base64 through an exec's stdout and refuses
// a copy whose size is not the one counted first, or that came back in
// another encoding.
func TestGet(t *testing.T) {
	for _, tc := range []struct {
		name, size, claim, errHas string
		inline                    string
	}{
		{"whole", "5\n", "", "", ""},
		{"whole, inline in the start", "5\n", "", "", "whole"},
		{"first page inline", "5\n", "", "", "first"},
		{"page says base64", "5\n", "base64", "", ""},
		{"short", "9\n", "", "5 bytes came of 9", ""},
		{"another encoding", "5\n", "text", "got text", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var f *fake
			f, c := newFake(t, toolboxRoutes(&f, tbOpts{start: map[string]any{"id": "p1", "state": "terminal", "exitCode": 0}, size: tc.size, claim: tc.claim, inline: tc.inline}))
			defer c.Close()
			out := filepath.Join(t.TempDir(), "out")
			err := testPool(c, Account{}).Get(t.Context(), "sb1", "/lattice/x/y", out)
			b, rerr := os.ReadFile(out)
			if tc.errHas != "" {
				if err == nil || !strings.Contains(err.Error(), tc.errHas) || rerr == nil {
					t.Fatalf("err %v, file err %v; want %q and no file", err, rerr, tc.errHas)
				}
				return
			}
			if err != nil || string(b) != "hello" {
				t.Fatalf("got %q, %v", b, err)
			}
			if tc.inline == "whole" {
				starts := f.at("POST /tb/sb1/processes")
				if q := starts[len(starts)-1].Query; !strings.Contains(q, "logs=base64") || len(f.seen("GET /tb/sb1/processes/p1/logs")) != 0 {
					t.Errorf("cat started with %q and %d log reads, want its bytes inline in base64", q, len(f.seen("GET /tb/sb1/processes/p1/logs")))
				}
				return
			}
			logs := f.seen("GET /tb/sb1/processes/p1/logs")
			if q := logs[len(logs)-1].Query; !strings.Contains(q, "encoding=base64") {
				t.Errorf("cat read with %q, want base64", q)
			}
		})
	}
}

// open checks the key (read:secrets too, for a pool with secrets) and fits
// the config to the organization's limits.
func TestOpen(t *testing.T) {
	_, c := newFake(t, map[string]http.HandlerFunc{
		"GET /api-keys/current": keyRoute(append(append([]string{}, Scopes...), ScopeSecrets)), "GET /orgs/org1/limits": limitsRoute(limitsJSON)})
	cfg := pool.Defaults("sci")
	cfg.Secrets = []string{"github"}
	p, err := open(t.Context(), c, cfg)
	if err != nil {
		t.Fatal(err)
	}
	got, notes := p.Fitted()
	if got.Max != 10 || got.Timeout != time.Hour || len(notes) == 0 {
		t.Errorf("fitted %+v, notes %q", got, notes)
	}
}

func TestTerminateGone(t *testing.T) {
	_, c := newFake(t, map[string]http.HandlerFunc{"DELETE /sandboxes/{id}": func(w http.ResponseWriter, _ *http.Request) {
		apiErr(w, 404, "NOT_FOUND", "")
	}})
	if err := testPool(c, Account{}).Terminate(t.Context(), "gone"); err != nil {
		t.Errorf("a sandbox already gone: %v", err)
	}
}

// A sandbox made but not usable (it never ran, twice, or its pod did not
// start) is deleted, and StartPod hands back no id to lose.
func TestStartPodDiscardsOnFailure(t *testing.T) {
	for _, tc := range []struct {
		name     string
		override map[string]http.HandlerFunc
		deletes  int
		errHas   string
	}{
		{"never ran", map[string]http.HandlerFunc{"GET /sandboxes/sb1": func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 200, map[string]any{"id": "sb1", "status": "failed", "error": "no capacity"})
		}}, 2, "is failed before it ran: no capacity"},
		{"pod did not start", map[string]http.HandlerFunc{"POST /tb/sb1/processes": func(w http.ResponseWriter, _ *http.Request) {
			apiErr(w, 500, "BOOM", "")
		}}, 1, "BOOM"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var f *fake
			routes := podRoutes(&f)
			maps.Copy(routes, tc.override)
			routes["DELETE /sandboxes/sb1"] = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(202) }
			f, c := newFake(t, routes)
			id, err := testPool(c, Account{}).StartPod(t.Context(), "w1", pool.PodStart{Bin: "/lattice/bin/x", Spec: []byte(`{}`)})
			if err == nil || id != "" || !strings.Contains(err.Error(), tc.errHas) || len(f.at("DELETE /sandboxes/sb1")) != tc.deletes {
				t.Errorf("StartPod = %q, %v after %d deletes; want no id, %q and %d deletes", id, err, len(f.at("DELETE /sandboxes/sb1")), tc.errHas, tc.deletes)
			}
		})
	}
}

// A refused end-token mint starts the pod without the hook: the sandbox
// is kept, and ends at its lifetime or by the laptop.
func TestStartPodWithoutEndHook(t *testing.T) {
	for _, code := range []int{400, 403, 404, 501} {
		var f *fake
		routes := podRoutes(&f)
		routes["POST /sandboxes/sb1/access-token"] = func(w http.ResponseWriter, _ *http.Request) { apiErr(w, code, "NOPE", "") }
		f, c := newFake(t, routes)
		id, err := testPool(c, Account{}).StartPod(t.Context(), "w1", pool.PodStart{Bin: "/lattice/bin/x", Spec: []byte(`{}`)})
		if err != nil || id != "sb1" || len(f.at("DELETE /sandboxes/sb1")) != 0 {
			t.Fatalf("mint %d: StartPod = %q, %v; want the pod started, no delete", code, id, err)
		}
		var pr processReq
		decode(t, f.at("POST /tb/sb1/processes")[0].Body, &pr)
		if _, ok := pr.Env[pool.PodEndTokenEnv]; ok || pr.Env[pool.SpecEnv] != "{}" {
			t.Errorf("mint %d: pod env %v, want the spec and no end hook", code, pr.Env)
		}
	}
}

// A binary that cannot be copied ends the pod's command at once, exit 1
// with a line saying so, rather than running on to a pod end that is not
// there.
func TestPodCommandCopyFails(t *testing.T) {
	var errb strings.Builder
	cmd := exec.CommandContext(t.Context(), "sh", "-c", podCommand(filepath.Join(t.TempDir(), "missing")))
	cmd.Stderr = &errb
	_ = cmd.Run()
	if code := cmd.ProcessState.ExitCode(); code != 1 || !strings.Contains(errb.String(), "cannot copy the lattice binary") {
		t.Errorf("exit %d, stderr %q; want 1 and the reason", code, errb.String())
	}
}

// A hub listed running is used as listed, and its first exec mints a
// token without reading the sandbox again for its toolbox address.
func TestHubAsListed(t *testing.T) {
	var f *fake
	routes := toolboxRoutes(&f, tbOpts{start: map[string]any{"id": "p1", "state": "terminal", "exitCode": 0}, inline: "whole"})
	routes["GET /sandboxes/search"] = func(w http.ResponseWriter, _ *http.Request) {
		reply(w, 200, map[string]any{"sandboxes": []map[string]any{{"id": "sb1", "status": "running", "toolbox_proxy_url": f.proxy(), "labels": map[string]string{LabelRole: "hub"}}}})
	}
	f, c := newFake(t, routes)
	defer c.Close()
	p := testPool(c, Account{})
	hub, err := p.Hub(t.Context())
	if err != nil || hub != "sb1" {
		t.Fatalf("Hub = %q, %v", hub, err)
	}
	if _, err := p.Exec(t.Context(), hub, []string{"true"}, pool.ExecOpts{}); err != nil {
		t.Fatal(err)
	}
	if n := len(f.at("GET /sandboxes/sb1")); n != 0 {
		t.Errorf("%d reads of the hub, want none: the listing has its state and address", n)
	}
}

// A new sandbox that fails before it runs is deleted and made once more,
// with a new idempotency key; its reason is read again when the failed
// state came first.
func TestCreateRetriesAFailedSandbox(t *testing.T) {
	var f *fake
	var creates, reads atomic.Int32
	routes := podRoutes(&f)
	routes["POST /sandboxes"] = func(w http.ResponseWriter, _ *http.Request) {
		id := fmt.Sprintf("sb%d", creates.Add(1)) // sb1, then sb2
		reply(w, 202, map[string]string{"id": id, "status": "queued", "toolbox_proxy_url": f.proxy(), "access_token": "tok"})
	}
	routes["GET /sandboxes/sb1"] = func(w http.ResponseWriter, _ *http.Request) {
		if reads.Add(1) == 1 {
			reply(w, 200, map[string]any{"id": "sb1", "status": "failed", "error": nil})
			return
		}
		reply(w, 200, map[string]any{"id": "sb1", "status": "failed", "error": "host lost"})
	}
	routes["GET /sandboxes/sb2"] = func(w http.ResponseWriter, _ *http.Request) {
		reply(w, 200, map[string]string{"id": "sb2", "status": "running", "toolbox_proxy_url": f.proxy()})
	}
	routes["DELETE /sandboxes/{id}"] = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(202) }
	f, c := newFake(t, routes)
	defer c.Close()
	id, err := testPool(c, Account{}).StartCheck(t.Context())
	if err != nil || id != "sb2" {
		t.Fatalf("StartCheck = %q, %v; want sb2 after one retry", id, err)
	}
	if n := len(f.at("DELETE /sandboxes/sb1")); n != 1 {
		t.Errorf("%d deletes of the failed sandbox, want 1", n)
	}
	posts := f.at("POST /sandboxes")
	var a, b createBody
	decode(t, posts[0].Body, &a)
	decode(t, posts[1].Body, &b)
	if len(posts) != 2 || a.IdempotencyKey == b.IdempotencyKey {
		t.Errorf("%d creates, keys %q %q; want 2 with new keys", len(posts), a.IdempotencyKey, b.IdempotencyKey)
	}
}

// The reason a sandbox failed is read again when the failed state came
// before it.
func TestWaitRunningReadsTheReason(t *testing.T) {
	var reads atomic.Int32
	_, c := newFake(t, map[string]http.HandlerFunc{"GET /sandboxes/sb1": func(w http.ResponseWriter, _ *http.Request) {
		if reads.Add(1) == 1 {
			reply(w, 200, map[string]any{"id": "sb1", "status": "failed"})
			return
		}
		reply(w, 200, map[string]any{"id": "sb1", "status": "failed", "error": "image pull failed"})
	}})
	if _, err := c.waitRunning(t.Context(), "sb1"); err == nil || !strings.Contains(err.Error(), "image pull failed") {
		t.Errorf("err %v, want the reason read again", err)
	}
}
