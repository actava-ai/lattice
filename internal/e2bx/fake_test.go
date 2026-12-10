package e2bx

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// rec is one request the fake E2B saw.
type rec struct {
	Method, Path, Query string
	Header              http.Header
	Body                []byte
}

// fake is E2B's API and its sandboxes' envd on one httptest server (envd
// at SandboxURLEnv, the sandbox named by E2b-Sandbox-Id). Its sandboxes
// live in boxes; routes a test gives replace the defaults.
type fake struct {
	srv   *httptest.Server
	mu    sync.Mutex
	reqs  []rec
	boxes map[string]map[string]string // id to its metadata, running
	files map[string][]byte            // "<sandbox> <path>" to what was uploaded
	n     int
	// start answers a process Start; nil: start{pid 7}, then end 0.
	start func(w http.ResponseWriter, r *http.Request, req startReq)
}

func newFake(t *testing.T, routes map[string]http.HandlerFunc) (*fake, *Client) {
	t.Helper()
	f := &fake{boxes: map[string]map[string]string{}, files: map[string][]byte{}}
	mux := http.NewServeMux()
	defaults := map[string]http.HandlerFunc{
		"GET /v2/sandboxes":              f.list,
		"POST /v2/sandboxes":             f.create,
		"GET /sandboxes/{id}":            f.get,
		"DELETE /sandboxes/{id}":         f.kill,
		"POST /sandboxes/{id}/timeout":   func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) },
		"GET /templates/aliases/{alias}": func(w http.ResponseWriter, _ *http.Request) { reply(w, 200, map[string]any{"templateID": "tpl-1"}) },
		"GET /templates/{tid}": func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 200, map[string]any{"builds": []any{map[string]string{"buildID": "b0", "status": "ready"}}})
		},
		"POST /process.Process/Start":              f.process,
		"POST /process.Process/{method}":           func(w http.ResponseWriter, _ *http.Request) { reply(w, 200, map[string]any{}) },
		"POST /files":                              f.upload,
		"GET /files":                               f.download,
		"POST /v2/sandboxes/{id}/connect":          f.connect,
		"GET /templates/{tid}/builds/{bid}/status": func(w http.ResponseWriter, _ *http.Request) { reply(w, 200, map[string]any{"status": "ready"}) },
		"POST /v3/templates": func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 202, map[string]any{"templateID": "tpl-1", "buildID": "b1"})
		},
		"POST /v2/templates/{tid}/builds/{bid}": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) },
	}
	maps.Copy(defaults, routes)
	for pat, h := range defaults {
		if h != nil {
			mux.HandleFunc(pat, h)
		}
	}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(b))
		f.mu.Lock()
		f.reqs = append(f.reqs, rec{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Clone(), b})
		f.mu.Unlock()
		// envd, as E2B's sandboxes are always secured: no call without the
		// sandbox's own access token.
		envdCall := strings.HasPrefix(r.URL.Path, "/process.") || r.URL.Path == "/files"
		if envdCall && r.Header.Get("X-Access-Token") != "envd-"+r.Header.Get("E2b-Sandbox-Id") {
			reply(w, 401, map[string]string{"code": "unauthenticated", "message": "missing or wrong X-Access-Token"})
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(f.srv.Close)
	t.Setenv(URLEnv, f.srv.URL)
	t.Setenv(SandboxURLEnv, f.srv.URL)
	c := NewClient("e2b_secret")
	c.first, c.poll = time.Millisecond, time.Millisecond
	return f, c
}

// at is the requests to exactly "METHOD path".
func (f *fake) at(call string) []rec {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []rec
	for _, r := range f.reqs {
		if r.Method+" "+r.Path == call {
			out = append(out, r)
		}
	}
	return out
}

func (f *fake) create(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Metadata map[string]string `json:"metadata"`
	}
	_ = json.NewDecoder(r.Body).Decode(&b)
	f.mu.Lock()
	f.n++
	id := fmt.Sprintf("sb%d", f.n)
	f.boxes[id] = b.Metadata
	f.mu.Unlock()
	reply(w, 201, map[string]any{"sandboxID": id, "templateID": "tpl-1", "envdAccessToken": "envd-" + id, "trafficAccessToken": "traffic-" + id, "domain": "e2b.test"})
}

func (f *fake) connect(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	reply(w, 200, map[string]any{"sandboxID": id, "envdAccessToken": "envd-" + id, "trafficAccessToken": "traffic-" + id, "domain": "e2b.test"})
}

func (f *fake) get(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	md, ok := f.boxes[r.PathValue("id")]
	f.mu.Unlock()
	if !ok {
		reply(w, 404, map[string]any{"code": 404, "message": "not found"})
		return
	}
	reply(w, 200, map[string]any{"sandboxID": r.PathValue("id"), "state": "running", "metadata": md, "envdAccessToken": "envd-" + r.PathValue("id"), "domain": "e2b.test", "startedAt": time.Now().Add(-time.Minute)})
}

func (f *fake) kill(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	_, ok := f.boxes[r.PathValue("id")]
	delete(f.boxes, r.PathValue("id"))
	f.mu.Unlock()
	if !ok {
		reply(w, 404, map[string]any{"code": 404, "message": "sandbox not found"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// list answers with the sandboxes whose metadata has every pair the query
// names, in one page.
func (f *fake) list(w http.ResponseWriter, r *http.Request) {
	want, _ := url.ParseQuery(r.URL.Query().Get("metadata"))
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []any{}
	for id, md := range f.boxes {
		match := true
		for k := range want {
			if md[k] != want.Get(k) {
				match = false
			}
		}
		if match {
			out = append(out, map[string]any{"sandboxID": id, "state": "running", "metadata": md, "startedAt": time.Now()})
		}
	}
	reply(w, 200, out)
}

func (f *fake) upload(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.files[r.Header.Get("E2b-Sandbox-Id")+" "+r.URL.Query().Get("path")] = b
	f.mu.Unlock()
	reply(w, 200, []any{map[string]string{"path": r.URL.Query().Get("path")}})
}

func (f *fake) download(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	b, ok := f.files[r.Header.Get("E2b-Sandbox-Id")+" "+r.URL.Query().Get("path")]
	f.mu.Unlock()
	if !ok {
		http.Error(w, "no such file", http.StatusNotFound)
		return
	}
	_, _ = w.Write(b)
}

// file is what was uploaded to path in sandbox id.
func (f *fake) file(id, path string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return string(f.files[id+" "+path])
}

// process answers a Start: the test's, else start{pid 7} and exit 0.
func (f *fake) process(w http.ResponseWriter, r *http.Request) {
	req := startOf(r)
	if f.start != nil {
		f.start(w, r, req)
		return
	}
	s := newStream(w)
	s.event(map[string]any{"start": map[string]any{"pid": 7}})
	s.event(map[string]any{"end": map[string]any{"exitCode": 0, "exited": true, "status": "exit status 0"}})
	s.end(nil)
}

// startOf reads a Start's one envelope.
func startOf(r *http.Request) startReq {
	var req startReq
	b, _ := io.ReadAll(r.Body)
	if len(b) >= 5 {
		_ = json.Unmarshal(b[5:], &req)
	}
	return req
}

// startsTo is the Starts sent to sandbox id.
func (f *fake) startsTo(id string) []startReq {
	var out []startReq
	for _, r := range f.at("POST /process.Process/Start") {
		if r.Header.Get("E2b-Sandbox-Id") == id {
			var req startReq
			_ = json.Unmarshal(r.Body[5:], &req)
			out = append(out, req)
		}
	}
	return out
}

// stream writes a Start's answer, envelope by envelope, flushed.
type stream struct {
	w http.ResponseWriter
}

func newStream(w http.ResponseWriter) stream {
	w.Header().Set("Content-Type", "application/connect+json")
	w.WriteHeader(http.StatusOK)
	return stream{w}
}

func (s stream) frame(flag byte, v any) {
	data, _ := json.Marshal(v)
	hdr := make([]byte, 5)
	hdr[0] = flag
	binary.BigEndian.PutUint32(hdr[1:], uint32(len(data)))
	_, _ = s.w.Write(append(hdr, data...))
	s.w.(http.Flusher).Flush()
}

func (s stream) event(ev map[string]any) { s.frame(0, map[string]any{"event": ev}) }

// end writes the end-of-stream envelope, with err when given.
func (s stream) end(err *connectError) {
	if err == nil {
		s.frame(flagEndStream, map[string]any{})
		return
	}
	s.frame(flagEndStream, map[string]any{"error": err})
}

// reply writes v as JSON with status code.
func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// decode reads a recorded body into v.
func decode(t *testing.T, b []byte, v any) {
	t.Helper()
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("body %s: %v", b, err)
	}
}

// testPool is a Pool of cfg on c, its state under a temp dir, its hub's
// binary a small file.
func testPool(t *testing.T, c *Client, plan string, change func(*pool.Config)) *Pool {
	t.Helper()
	cfg := pool.Defaults("p1")
	cfg.Provider, cfg.E2BPlan = pool.ProviderE2B, plan
	if change != nil {
		change(&cfg)
	}
	bin := t.TempDir() + "/lattice-linux-amd64"
	if err := writePrivate(bin, []byte("ELF-binary"), "test binary"); err != nil {
		t.Fatal(err)
	}
	p, err := open(t.Context(), c, cfg, t.TempDir(), func() (string, error) { return bin, nil })
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// hasAll is the first of subs s lacks, "" when it has them all.
func hasAll(s string, subs ...string) string {
	for _, sub := range subs {
		if !strings.Contains(s, sub) {
			return sub
		}
	}
	return ""
}
