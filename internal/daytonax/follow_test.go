package daytonax

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// procRoutes is a sandbox sb1 whose process p1 starts with start, answers
// its waits with wait (n counts them, from 1; logsRead counts the log
// reads so far) and its log reads with logs (by cursor).
func procRoutes(f **fake, start map[string]any, wait func(n, logsRead int32) map[string]any, logs func(w http.ResponseWriter, cursor string)) map[string]http.HandlerFunc {
	var waits, reads atomic.Int32
	return map[string]http.HandlerFunc{
		"GET /sandboxes/sb1": func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 200, map[string]string{"id": "sb1", "status": "running", "toolbox_proxy_url": (*f).proxy()})
		},
		"POST /sandboxes/sb1/access-token": func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 201, map[string]string{"access_token": "tok", "expires_at": "2999-01-01T00:00:00Z"})
		},
		"POST /tb/sb1/processes": func(w http.ResponseWriter, _ *http.Request) { reply(w, 201, start) },
		"GET /tb/sb1/processes/p1/wait": func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 200, wait(waits.Add(1), reads.Load()))
		},
		"DELETE /tb/sb1/processes/p1": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) },
		"GET /tb/sb1/processes/p1/logs": func(w http.ResponseWriter, r *http.Request) {
			reads.Add(1)
			logs(w, r.URL.Query().Get("cursor"))
		},
	}
}

func page(eof bool, next string, data ...string) map[string]any {
	frames := []map[string]any{}
	for _, d := range data {
		frames = append(frames, map[string]any{"channel": "stdout", "data": d})
	}
	return map[string]any{"frames": frames, "nextCursor": next, "eof": eof, "truncatedHead": false}
}

var (
	running = map[string]any{"id": "p1", "state": "running", "exitCode": nil}
	exited0 = map[string]any{"id": "p1", "state": "terminal", "exitCode": 0}
)

func TestFollow(t *testing.T) {
	stillRunning := func(int32, int32) map[string]any { return map[string]any{"exitCode": nil, "reason": "timed_out"} }
	var ended atomic.Bool
	for _, tc := range []struct {
		name   string
		start  map[string]any
		wait   func(n, logsRead int32) map[string]any
		logs   func(w http.ResponseWriter, cursor string)
		out    string
		errHas string
	}{
		{"a lost process is an error, not a wait forever", running,
			func(int32, int32) map[string]any { return map[string]any{"exitCode": nil, "reason": "lost"} },
			func(w http.ResponseWriter, _ string) { reply(w, 200, page(false, "")) }, "", "no exit code: lost"},
		{"a failed process is an error", running,
			func(int32, int32) map[string]any { return map[string]any{"exitCode": nil, "reason": "failed"} },
			func(w http.ResponseWriter, _ string) { reply(w, 200, page(false, "")) }, "", "no exit code: failed"},
		{"output is read while the process runs", running,
			// The process ends only once its output was read: as Daytona's
			// retention would lose it if nobody read along.
			func(_ int32, read int32) map[string]any {
				if read == 0 {
					return map[string]any{"exitCode": nil, "reason": "timed_out"}
				}
				ended.Store(true)
				return map[string]any{"exitCode": 0, "reason": "exited"}
			},
			func(w http.ResponseWriter, cursor string) {
				switch {
				case cursor == "":
					reply(w, 200, page(false, "c1", "early "))
				case ended.Load():
					reply(w, 200, page(true, "c2", "late"))
				default:
					reply(w, 200, page(false, "c1"))
				}
			}, "early late", ""},
		{"evicted output is an error", exited0, stillRunning,
			func(w http.ResponseWriter, _ string) {
				p := page(true, "c9", "tail")
				p["truncatedHead"] = true
				reply(w, 200, p)
			}, "", "evicted"},
		{"evicted after it was read is not an error", exited0, stillRunning,
			func(w http.ResponseWriter, cursor string) {
				if cursor == "" {
					reply(w, 200, page(false, "c1", "head "))
					return
				}
				p := page(true, "c2", "tail")
				p["truncatedHead"] = true
				reply(w, 200, p)
			}, "head tail", ""},
		{"an expired cursor is an error", exited0, stillRunning,
			func(w http.ResponseWriter, cursor string) {
				if cursor == "" {
					reply(w, 200, page(false, "c1", "head "))
					return
				}
				apiErr(w, 409, "CURSOR_EXPIRED", "evicted")
			}, "", "evicted before it was read"},
		{"output that never ends after the exit is an error", exited0, stillRunning,
			func(w http.ResponseWriter, _ string) { reply(w, 200, page(false, "c1")) }, "", "did not end"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var f *fake
			f, c := newFake(t, procRoutes(&f, tc.start, tc.wait, tc.logs))
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var out strings.Builder
			code, err := c.exec(ctx, "sb1", []string{"x"}, pool.ExecOpts{Stdout: &out})
			if tc.errHas != "" {
				if err == nil || !strings.Contains(err.Error(), tc.errHas) {
					t.Fatalf("exec = %d, %v; want an error with %q", code, err, tc.errHas)
				}
				return
			}
			if err != nil || code != 0 || out.String() != tc.out {
				t.Fatalf("exec = %d, %v, out %q; want 0 and %q", code, err, out.String(), tc.out)
			}
			if waits := f.seen("GET /tb/sb1/processes/p1/wait"); tc.start["exitCode"] == nil && (len(waits) == 0 || !strings.Contains(waits[0].Query, "timeoutMs=2000")) {
				t.Errorf("waits %+v, want a short one between reads", waits)
			}
		})
	}
}
