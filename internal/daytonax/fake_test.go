package daytonax

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// rec is one request the fake Daytona saw.
type rec struct {
	Method, Path, Query, Auth string
	Body                      []byte
}

// fake is Daytona's API and its sandboxes' toolboxes on one httptest
// server: routes are ServeMux patterns ("GET /sandboxes/{id}"); a toolbox
// lives under /tb/<sandbox id>.
type fake struct {
	srv  *httptest.Server
	mu   sync.Mutex
	reqs []rec
}

func newFake(t *testing.T, routes map[string]http.HandlerFunc) (*fake, *Client) {
	t.Helper()
	f := &fake{}
	mux := http.NewServeMux()
	for pat, h := range routes {
		mux.HandleFunc(pat, h)
	}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(b))
		f.mu.Lock()
		f.reqs = append(f.reqs, rec{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), b})
		f.mu.Unlock()
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(f.srv.Close)
	t.Setenv(URLEnv, f.srv.URL)
	c := NewClient("dtn_secret")
	c.first, c.poll = time.Millisecond, time.Millisecond
	return f, c
}

// proxy is the toolbox_proxy_url the fake hands out.
func (f *fake) proxy() string { return f.srv.URL + "/tb" }

// seen is the requests whose "METHOD path" starts with prefix.
func (f *fake) seen(prefix string) []rec {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []rec
	for _, r := range f.reqs {
		if strings.HasPrefix(r.Method+" "+r.Path, prefix) {
			out = append(out, r)
		}
	}
	return out
}

// at is the requests to exactly "METHOD path".
func (f *fake) at(call string) []rec {
	var out []rec
	for _, r := range f.seen(call) {
		if r.Method+" "+r.Path == call {
			out = append(out, r)
		}
	}
	return out
}

// reply writes v as JSON with status code.
func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// apiErr writes Daytona's error body.
func apiErr(w http.ResponseWriter, code int, c, msg string) {
	reply(w, code, map[string]string{"code": c, "message": msg, "trace_id": "tr-1", "source": "DAYTONA_API"})
}

// decode reads a recorded body into v.
func decode(t *testing.T, b []byte, v any) {
	t.Helper()
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("body %s: %v", b, err)
	}
}
