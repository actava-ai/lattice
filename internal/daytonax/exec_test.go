package daytonax

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// tbOpts shape the fake toolbox: a process's start answer, its waits'
// answers (by count), what `wc -c` prints, and the encoding a logs page
// claims ("" claims none).
type tbOpts struct {
	start       map[string]any
	wait        func(n int32) map[string]any
	size, claim string
	// inline is the output a start that asks for logs carries: "" none,
	// "whole" all of it (eof), "first" the first page only.
	inline string
}

// toolboxRoutes is a sandbox sb1 whose toolbox takes the bearer token
// "tok" (401 otherwise). A process prints "hello" on stdout and "oops" on
// stderr over two log pages, in the encoding asked for; `wc -c` prints
// o.size.
func toolboxRoutes(f **fake, o tbOpts) map[string]http.HandlerFunc {
	var waits atomic.Int32
	var argv atomic.Value
	return map[string]http.HandlerFunc{
		"GET /sandboxes/sb1": func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 200, map[string]string{"id": "sb1", "status": "running", "toolbox_proxy_url": (*f).proxy()})
		},
		"POST /sandboxes/sb1/access-token": func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 200, map[string]string{"access_token": "tok", "expires_at": "2999-01-01T00:00:00Z"})
		},
		"POST /tb/sb1/processes": auth(func(w http.ResponseWriter, r *http.Request) {
			var pr processReq
			_ = json.NewDecoder(r.Body).Decode(&pr)
			argv.Store(strings.Join(pr.Argv, " "))
			enc := r.URL.Query().Get("logs")
			if enc == "" || o.inline == "" {
				reply(w, 201, o.start)
				return
			}
			e := func(s string) string {
				if enc == "base64" {
					return b64(s)
				}
				return s
			}
			start := maps.Clone(o.start)
			frames := []map[string]any{{"cursor": "1", "channel": "stdout", "data": e("hel")}, {"cursor": "2", "channel": "stderr", "data": e("oops")}}
			logs := map[string]any{"frames": frames, "nextCursor": "3", "eof": false, "truncatedHead": false}
			if strings.Contains(argv.Load().(string), "wc -c") {
				logs["frames"], logs["eof"] = []map[string]any{{"cursor": "1", "channel": "stdout", "data": e(o.size)}}, true
			} else if o.inline == "whole" {
				logs["frames"], logs["eof"] = append(frames, map[string]any{"cursor": "3", "channel": "stdout", "data": e("lo")}), true
			}
			start["logs"] = logs
			reply(w, 201, start)
		}),
		"GET /tb/sb1/processes/p1/wait": auth(func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 200, o.wait(waits.Add(1)))
		}),
		"POST /tb/sb1/processes/p1/stdin": auth(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }),
		"DELETE /tb/sb1/processes/p1":     auth(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }),
		"GET /tb/sb1/processes/p1/logs": auth(func(w http.ResponseWriter, r *http.Request) {
			enc := func(s string) string {
				if r.URL.Query().Get("encoding") == "base64" {
					return b64(s)
				}
				return s
			}
			page := func(eof bool, frames ...map[string]any) map[string]any {
				p := map[string]any{"frames": frames, "nextCursor": len(frames) + 1, "eof": eof}
				if o.claim != "" {
					p["encoding"] = o.claim
				}
				return p
			}
			switch {
			case strings.Contains(argv.Load().(string), "wc -c"):
				reply(w, 200, page(true, map[string]any{"channel": "stdout", "data": enc(o.size)}))
			case r.URL.Query().Get("cursor") == "":
				reply(w, 200, page(false, map[string]any{"channel": "stdout", "data": enc("hel")}, map[string]any{"channel": "stderr", "data": enc("oops")}))
			default:
				reply(w, 200, page(true, map[string]any{"channel": "stdout", "data": enc("lo")}))
			}
		}),
	}
}

// auth answers 401 to a request without the toolbox token "tok".
func auth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			apiErr(w, 401, "UNAUTHORIZED", "token expired")
			return
		}
		h(w, r)
	}
}

func TestExec(t *testing.T) {
	done := map[string]any{"id": "p1", "state": "terminal", "exitCode": 3}
	running := map[string]any{"id": "p1", "state": "running", "exitCode": nil}
	for _, tc := range []struct {
		name   string
		start  map[string]any
		inline string
		stdin  string
		token  string // the token the client holds at first; "" fetches one
		code   int
		waits  int      // GET wait calls
		logs   []string // the cursors the log reads asked for
	}{
		{"ends within the start, its output inline", done, "whole", "", "", 3, 0, nil},
		{"ends within the start, more output than a page", done, "first", "", "", 3, 0, []string{"3"}},
		{"no output inline: read from the start", done, "", "", "", 3, 0, []string{"", "3"}},
		{"waited for, read on from the inline page", running, "first", "", "", 0, 2, []string{"3"}},
		{"with stdin: no inline output", running, "whole", "input", "", 0, 2, []string{"", "3"}},
		{"expired token refreshed once", done, "whole", "", "old", 3, 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var f *fake
			f, c := newFake(t, toolboxRoutes(&f, tbOpts{start: tc.start, inline: tc.inline, wait: func(n int32) map[string]any {
				if n < 2 {
					return map[string]any{"exitCode": nil}
				}
				return map[string]any{"exitCode": 0}
			}}))
			if tc.token != "" {
				c.remember(sandbox{ID: "sb1", ToolboxProxyURL: f.proxy(), AccessToken: tc.token})
			}
			var out, errb strings.Builder
			o := pool.ExecOpts{Stdout: &out, Stderr: &errb}
			if tc.stdin != "" {
				o.Stdin = strings.NewReader(tc.stdin)
			}
			code, err := c.exec(t.Context(), "sb1", []string{"echo", "hi"}, o)
			if err != nil || code != tc.code {
				t.Fatalf("exec = %d, %v; want %d", code, err, tc.code)
			}
			if out.String() != "hello" || errb.String() != "oops" {
				t.Errorf("stdout %q stderr %q, want hello and oops, each frame once", out.String(), errb.String())
			}
			if n := len(f.seen("GET /tb/sb1/processes/p1/wait")); n != tc.waits {
				t.Errorf("%d waits, want %d", n, tc.waits)
			}
			var cursors []string
			for _, r := range f.seen("GET /tb/sb1/processes/p1/logs") {
				q, _ := url.ParseQuery(r.Query)
				cursors = append(cursors, q.Get("cursor"))
				if q.Get("encoding") != "text" {
					t.Errorf("logs read with %q, want text", r.Query)
				}
			}
			if !slices.Equal(cursors, tc.logs) {
				t.Errorf("log reads at cursors %q, want %q", cursors, tc.logs)
			}
			starts := f.at("POST /tb/sb1/processes")
			var body processReq
			decode(t, starts[len(starts)-1].Body, &body)
			if body.Kind != "exec" || strings.Join(body.Argv, " ") != "echo hi" {
				t.Errorf("start body %+v", body)
			}
			wantStdin, query := "closed", "waitMs=30000&logs=text"
			if tc.stdin != "" {
				wantStdin, query = "open", ""
				sends := f.seen("POST /tb/sb1/processes/p1/stdin")
				var s struct {
					Data, Encoding string
					EOF            bool
				}
				decode(t, sends[len(sends)-1].Body, &s)
				if len(sends) != 1 || s.Data != b64(tc.stdin) || s.Encoding != "base64" || !s.EOF {
					t.Errorf("%d stdin writes, last %+v", len(sends), s)
				}
			}
			if body.Stdin != wantStdin || starts[len(starts)-1].Query != query {
				t.Errorf("stdin %q query %q; want %q, %q", body.Stdin, starts[len(starts)-1].Query, wantStdin, query)
			}
			if n := len(f.seen("POST /sandboxes/sb1/access-token")); n != 1 {
				t.Errorf("%d token fetches, want 1", n)
			}
			c.Close() // the purge runs off the caller's path; Close waits for it
			if body.KeepLogs != "until_cleanup" || len(f.at("DELETE /tb/sb1/processes/p1")) != 1 {
				t.Errorf("keepLogs %q, %d purges; want until_cleanup and one purge", body.KeepLogs, len(f.at("DELETE /tb/sb1/processes/p1")))
			}
		})
	}
}

// A quick command whose result comes whole in the start costs one
// toolbox request on the caller's path: the start. The purge follows in
// the background.
func TestExecOneRequest(t *testing.T) {
	var f *fake
	f, c := newFake(t, toolboxRoutes(&f, tbOpts{start: map[string]any{"id": "p1", "state": "terminal", "exitCode": 0, "reason": "exited"}, inline: "whole"}))
	c.remember(sandbox{ID: "sb1", ToolboxProxyURL: f.proxy(), AccessToken: "tok", TokenExpires: "2999-01-01T00:00:00Z"})
	var out strings.Builder
	if code, err := c.exec(t.Context(), "sb1", []string{"true"}, pool.ExecOpts{Stdout: &out}); err != nil || code != 0 || out.String() != "hello" {
		t.Fatalf("exec = %d, %v, %q", code, err, out.String())
	}
	var path []string
	for _, r := range f.seen("") {
		if r.Method != http.MethodDelete {
			path = append(path, r.Method+" "+r.Path)
		}
	}
	if len(path) != 1 || path[0] != "POST /tb/sb1/processes" {
		t.Errorf("requests on the caller's path %q, want the start alone", path)
	}
	c.Close()
	if n := len(f.at("DELETE /tb/sb1/processes/p1")); n != 1 {
		t.Errorf("%d purges after Close, want 1", n)
	}
}

// Output evicted before the inline first page is lost: an error.
func TestExecInlineTruncated(t *testing.T) {
	var f *fake
	f, c := newFake(t, map[string]http.HandlerFunc{
		"GET /sandboxes/sb1": func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 200, map[string]string{"id": "sb1", "status": "running", "toolbox_proxy_url": f.proxy()})
		},
		"POST /sandboxes/sb1/access-token": func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 201, map[string]string{"access_token": "tok"})
		},
		"POST /tb/sb1/processes": func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 201, map[string]any{"id": "p1", "state": "terminal", "exitCode": 0,
				"logs": map[string]any{"frames": []map[string]any{{"cursor": "9", "channel": "stdout", "data": "tail"}}, "nextCursor": "9", "eof": true, "truncatedHead": true}})
		},
		"DELETE /tb/sb1/processes/p1": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) },
	})
	defer c.Close()
	if _, err := c.exec(t.Context(), "sb1", []string{"x"}, pool.ExecOpts{}); err == nil || !strings.Contains(err.Error(), "evicted") {
		t.Errorf("err %v, want the output's loss", err)
	}
}

func TestToolboxBase(t *testing.T) {
	for _, tc := range []struct{ proxy, want string }{
		{"https://proxy.daytona.com/toolbox", "https://proxy.daytona.com/toolbox/sb1"},
		{"https://proxy.daytona.com/toolbox/", "https://proxy.daytona.com/toolbox/sb1"},
		{"https://{sandbox_id}.proxy.daytona.com", "https://sb1.proxy.daytona.com"},
		{"https://proxy.daytona.com/t/{sandboxId}/", "https://proxy.daytona.com/t/sb1"},
	} {
		if got := toolboxBase(tc.proxy, "sb1"); got != tc.want {
			t.Errorf("toolboxBase(%q) = %q, want %q", tc.proxy, got, tc.want)
		}
	}
}

// A wait that answers at once without an exit code is polled at the
// client's pace, not in a busy loop.
func TestWaitDoesNotSpin(t *testing.T) {
	var f *fake
	f, c := newFake(t, toolboxRoutes(&f, tbOpts{start: map[string]any{"id": "p1", "state": "running"},
		wait: func(int32) map[string]any { return map[string]any{"exitCode": nil} }}))
	c.poll = 20 * time.Millisecond
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := c.exec(ctx, "sb1", []string{"sleep", "9"}, pool.ExecOpts{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v, want the deadline", err)
	}
	if n := len(f.at("GET /tb/sb1/processes/p1/wait")); n > 10 {
		t.Errorf("%d waits in 100ms, want them paced", n)
	}
}
