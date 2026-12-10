package e2bx

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/actava-ai/lattice/internal/pool"
)

// Dockerfile lines become build steps: a RUN as the last USER (root until
// one), ENV pairs in either form; COPY and a second FROM are refused.
func TestSteps(t *testing.T) {
	got, err := steps([]string{
		"RUN apt-get install -y git",
		`ENV A=1 B="two words" C='x'`,
		"ENV OLD form value",
		"WORKDIR /work",
		"USER agent",
		"RUN pip install --user numpy",
		"# a comment",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []step{
		{Type: "RUN", Args: []string{"apt-get install -y git", "root"}},
		{Type: "ENV", Args: []string{"A", "1", "B", "two words", "C", "x"}},
		{Type: "ENV", Args: []string{"OLD", "form value"}},
		{Type: "WORKDIR", Args: []string{"/work"}},
		{Type: "USER", Args: []string{"agent"}},
		{Type: "RUN", Args: []string{"pip install --user numpy", "agent"}},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("steps\n%v\nwant\n%v", got, want)
	}
	for _, bad := range []string{"COPY . /app", "FROM python:3", "ADD x y", "ENV =x"} {
		if _, err := steps([]string{bad}); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}

// A template is named by its image and lines; curl joins the pod's
// packages, and a change of setup names a new template.
func TestTemplateName(t *testing.T) {
	cfg := pool.Defaults("p")
	lines := imageLines(cfg)
	if !slices.Contains(lines, CurlLine) || lines[len(lines)-1] != cfg.Setup[len(cfg.Setup)-1] {
		t.Errorf("lines %q", lines)
	}
	a := templateName(cfg)
	cfg.Setup = append(cfg.Setup, "RUN echo more")
	if b := templateName(cfg); a == b || !strings.HasPrefix(a, "lattice-") || len(a) != len("lattice-")+12 {
		t.Errorf("names %q %q", a, b)
	}
}

// A template with a ready build is used as it is: nothing is built.
func TestEnsureTemplateReady(t *testing.T) {
	f, c := newFake(t, nil)
	tid, err := c.ensureTemplate(t.Context(), pool.Defaults("p"), resizable8)
	if err != nil || tid != "tpl-1" {
		t.Fatalf("tid %q err %v", tid, err)
	}
	if len(f.at("POST /v3/templates")) != 0 {
		t.Error("a ready template was built again")
	}
}

// A missing template is made, its build started from the pool's image
// with its steps, and polled (reading the log on from where it was) until
// ready.
func TestEnsureTemplateBuilds(t *testing.T) {
	var polls atomic.Int32
	f, c := newFake(t, map[string]http.HandlerFunc{
		"GET /templates/aliases/{alias}": func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 404, map[string]any{"code": 404, "message": "not found"})
		},
		"GET /templates/{tid}/builds/{bid}/status": func(w http.ResponseWriter, r *http.Request) {
			if polls.Add(1) < 3 {
				reply(w, 200, map[string]any{"status": "building", "logEntries": []any{map[string]string{"message": "step " + r.URL.Query().Get("logsOffset")}}})
				return
			}
			reply(w, 200, map[string]any{"status": "ready", "logEntries": []any{}})
		},
	})
	cfg := pool.Defaults("p")
	tid, err := c.ensureTemplate(t.Context(), cfg, resizable8)
	if err != nil || tid != "tpl-1" {
		t.Fatalf("tid %q err %v", tid, err)
	}
	mk := f.at("POST /v3/templates")
	if len(mk) != 1 || mk[0].Header.Get("Idempotency-Key") == "" {
		t.Fatalf("template requests %+v", mk)
	}
	var body map[string]any
	decode(t, mk[0].Body, &body)
	if body["name"] != templateName(cfg) || body["maxCpuCount"] != float64(8) || body["maxMemoryMB"] != float64(8192) {
		t.Errorf("template body %v", body)
	}
	st := f.at("POST /v2/templates/tpl-1/builds/b1")
	if len(st) != 1 {
		t.Fatalf("%d build starts", len(st))
	}
	var start struct {
		FromImage string `json:"fromImage"`
		Steps     []step `json:"steps"`
	}
	decode(t, st[0].Body, &start)
	if start.FromImage != cfg.Image || len(start.Steps) != len(imageLines(cfg)) {
		t.Errorf("build %+v", start)
	}
	var offsets []string
	for _, r := range f.at("GET /templates/tpl-1/builds/b1/status") {
		offsets = append(offsets, r.Query)
	}
	if !slices.Equal(offsets, []string{"logsOffset=0", "logsOffset=1", "logsOffset=2"}) {
		t.Errorf("polls %q", offsets)
	}
}

// A failed build is an error with E2B's reason and the log's last lines;
// a build already running is waited for, not started again.
func TestEnsureTemplateFails(t *testing.T) {
	f, c := newFake(t, map[string]http.HandlerFunc{
		"GET /templates/{tid}": func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 200, map[string]any{"builds": []any{map[string]string{"buildID": "b9", "status": "building"}}})
		},
		"GET /templates/{tid}/builds/{bid}/status": func(w http.ResponseWriter, r *http.Request) {
			entries := []any{}
			if r.URL.Query().Get("logsOffset") == "0" {
				entries = append(entries, map[string]string{"message": "E: Unable to locate package nope"})
			}
			reply(w, 200, map[string]any{"status": "error", "reason": map[string]string{"message": "RUN step 3 failed"}, "logEntries": entries})
		},
	})
	_, err := c.ensureTemplate(t.Context(), pool.Defaults("p"), resizable8)
	if miss := hasAll(fmt.Sprint(err), "RUN step 3 failed", "Unable to locate package nope", "fix the pool's image"); miss != "" {
		t.Fatalf("err %v lacks %q", err, miss)
	}
	if len(f.at("POST /v3/templates")) != 0 || len(f.at("GET /templates/tpl-1/builds/b9/status")) != 2 {
		t.Error("the running build was not the one waited for")
	}
}

// A failed build's log is read to its end: the status call gives at most
// 100 entries a page, so the last lines come on later pages, read until
// one is empty.
func TestEnsureTemplateFailsReadsTheLogToItsEnd(t *testing.T) {
	f, c := newFake(t, map[string]http.HandlerFunc{
		"GET /templates/{tid}": func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 200, map[string]any{"builds": []any{map[string]string{"buildID": "b9", "status": "building"}}})
		},
		"GET /templates/{tid}/builds/{bid}/status": func(w http.ResponseWriter, r *http.Request) {
			var entries []any
			switch r.URL.Query().Get("logsOffset") {
			case "0":
				for i := range 100 {
					entries = append(entries, map[string]string{"message": fmt.Sprintf("line %d", i)})
				}
			case "100":
				entries = []any{map[string]string{"message": "npm ERR! the real cause"}}
			default:
				entries = []any{}
			}
			reply(w, 200, map[string]any{"status": "error", "reason": map[string]string{"message": "build failed"}, "logEntries": entries})
		},
	})
	_, err := c.ensureTemplate(t.Context(), pool.Defaults("p"), resizable8)
	if miss := hasAll(fmt.Sprint(err), "npm ERR! the real cause", "line 99"); miss != "" {
		t.Fatalf("err %v lacks %q", err, miss)
	}
	var offsets []string
	for _, r := range f.at("GET /templates/tpl-1/builds/b9/status") {
		offsets = append(offsets, r.Query)
	}
	if !slices.Equal(offsets, []string{"logsOffset=0", "logsOffset=100", "logsOffset=101"}) {
		t.Errorf("polls %q", offsets)
	}
}

// resizable8 is a resizable template growing to 8 vCPUs and 8 GiB.
var resizable8 = size{cpu: tmplCPU, mem: tmplMemoryMiB, maxCPU: 8, maxMem: 8192}

// A team E2B does not let resize (Hobby, as E2B answered a live run) gets
// a fixed template at the pods' size, named apart from the resizable one,
// and its creates ask no size, which a fixed template refuses.
func TestPrepareFallsBackToAFixedTemplate(t *testing.T) {
	f, c := newFake(t, map[string]http.HandlerFunc{
		"GET /templates/aliases/{alias}": func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 404, map[string]any{"code": 404, "message": "not found"})
		},
		"POST /v3/templates": func(w http.ResponseWriter, r *http.Request) {
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			if _, ok := b["maxCpuCount"]; ok {
				reply(w, 400, map[string]any{"code": 400, "message": "Resizable templates are not enabled for your team"})
				return
			}
			reply(w, 202, map[string]any{"templateID": "tpl-1", "buildID": "b1"})
		},
		"GET /templates/{tid}/builds/{bid}/status": func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 200, map[string]any{"status": "ready", "logEntries": []any{}})
		},
	})
	p := testPool(t, c, "hobby", func(cfg *pool.Config) { cfg.WorkerCPU, cfg.WorkerMemory = 1.5, 2000 })
	tid, fixed, err := p.prepare(t.Context())
	if err != nil || tid != "tpl-1" || !fixed {
		t.Fatalf("tid %q fixed %v err %v", tid, fixed, err)
	}
	mk := f.at("POST /v3/templates")
	if len(mk) != 2 {
		t.Fatalf("%d template requests, want the resizable one then the fixed one", len(mk))
	}
	var body map[string]any
	decode(t, mk[1].Body, &body)
	want := templateName(p.Cfg) + "-2c2048m"
	if body["name"] != want || body["cpuCount"] != float64(2) || body["memoryMB"] != float64(2048) || body["maxCpuCount"] != nil {
		t.Errorf("fixed template body %v, want %s at 2 vCPUs and 2048 MiB", body, want)
	}
	if b := p.body(tid, true, spec{role: "hub", cpu: 1, mem: 1024}); b.CPUCount != 0 || b.MemoryMB != 0 {
		t.Errorf("a create from a fixed template asks %d vCPUs %d MiB", b.CPUCount, b.MemoryMB)
	}
	if b := p.body(tid, false, spec{role: "pod", cpu: 1.5, mem: 2000}); b.CPUCount != 2 || b.MemoryMB != 2048 {
		t.Errorf("a create from a resizable template asks %d vCPUs %d MiB", b.CPUCount, b.MemoryMB)
	}
}
