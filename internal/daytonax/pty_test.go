package daytonax

import (
	"bufio"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// ptyOpts shape the fake terminal. mode is what /attach does once open:
// "echo" sends the first input back, then a close frame; "drop" sends it
// back and ends the socket with no close frame; "hold" echoes until the
// client goes; "ended" sends a close frame at once, as for a process that
// ended before the socket opened (its output is in its logs). The first
// unauthorized attaches are answered 401; wait is the process's wait
// answer.
type ptyOpts struct {
	mode         string
	unauthorized int32
	wait         map[string]any
}

// ptySide is what the fake terminal saw: the input typed, and its
// sockets still open.
type ptySide struct {
	mu    sync.Mutex
	typed []byte
	open  sync.WaitGroup
}

func (s *ptySide) input() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return string(s.typed)
}

// ptyRoutes is sandbox sb1 whose toolbox (token "tok") starts process p1
// on a terminal and serves its socket as o says.
func ptyRoutes(f **fake, o ptyOpts, side *ptySide) map[string]http.HandlerFunc {
	var attaches atomic.Int32
	return map[string]http.HandlerFunc{
		"GET /sandboxes/sb1": func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 200, map[string]string{"id": "sb1", "status": "running", "toolbox_proxy_url": (*f).proxy()})
		},
		"POST /sandboxes/sb1/access-token": func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 200, map[string]string{"access_token": "tok", "expires_at": "2999-01-01T00:00:00Z"})
		},
		"POST /tb/sb1/processes": auth(func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 201, map[string]any{"id": "p1", "state": "running", "terminal": map[string]int{"cols": 120, "rows": 40}})
		}),
		"GET /tb/sb1/processes/p1/attach": func(w http.ResponseWriter, r *http.Request) {
			if attaches.Add(1) <= o.unauthorized {
				apiErr(w, 401, "UNAUTHORIZED", "token expired")
				return
			}
			auth(func(w http.ResponseWriter, r *http.Request) { serveTerminal(w, r, o.mode, side) })(w, r)
		},
		"POST /tb/sb1/processes/p1/resize": auth(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }),
		"GET /tb/sb1/processes/p1/wait":    auth(func(w http.ResponseWriter, _ *http.Request) { reply(w, 200, o.wait) }),
		"DELETE /tb/sb1/processes/p1":      auth(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }),
		"GET /tb/sb1/processes/p1/logs": auth(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("encoding") != "base64" {
				apiErr(w, 400, "BAD_ENCODING", "want base64")
				return
			}
			reply(w, 200, map[string]any{"frames": []map[string]any{{"cursor": "1", "channel": "pty", "data": b64(earlyOutput)}}, "nextCursor": "2", "eof": true})
		}),
	}
}

// earlyOutput is what the fake process printed before its socket opened.
const earlyOutput = "40 120\r\ndone\r\n"

// serveTerminal is the terminal's socket in mode (ptyOpts).
func serveTerminal(w http.ResponseWriter, r *http.Request, mode string, side *ptySide) {
	side.open.Add(1) // before the 101: the client may wait as soon as it has it
	defer side.open.Done()
	conn, br, err := wsUpgrade(w, r, "")
	if err != nil {
		return
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	echo := func(br *bufio.Reader) bool {
		op, p, err := srvRead(br)
		if err != nil || op != opBinary {
			return false
		}
		side.mu.Lock()
		side.typed = append(side.typed, p...)
		side.mu.Unlock()
		_, err = conn.Write(srvFrame(true, opBinary, p))
		return err == nil
	}
	switch mode {
	case "echo":
		if echo(br) {
			_, _ = conn.Write(srvFrame(true, opClose, nil))
			_, _, _ = srvRead(br) // the client's close reply
		}
	case "drop":
		echo(br)
	case "hold":
		for echo(br) {
		}
	case "ended":
		_, _ = conn.Write(srvFrame(true, opClose, nil))
		_, _, _ = srvRead(br) // the client's close reply, or its input
	}
}

// cancelWriter collects output; its first write calls onWrite.
type cancelWriter struct {
	mu      sync.Mutex
	b       strings.Builder
	onWrite func()
}

func (w *cancelWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.onWrite != nil {
		w.onWrite()
		w.onWrite = nil
	}
	return w.b.Write(p)
}

func (w *cancelWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.String()
}

func TestPTYExec(t *testing.T) {
	exited := map[string]any{"exitCode": 7, "reason": "exited"}
	for _, tc := range []struct {
		name     string
		o        ptyOpts
		cancel   bool   // the first output cancels the exec
		want     string // the error says this; "" none
		attaches int
		tokens   int
	}{
		{"exit code and output", ptyOpts{mode: "echo", wait: exited}, false, "", 1, 1},
		{"ended before the socket opened: its output from the logs", ptyOpts{mode: "ended", wait: exited}, false, "", 1, 1},
		{"a 401 on the dial: a new token, once", ptyOpts{mode: "echo", unauthorized: 1, wait: exited}, false, "", 2, 2},
		{"a second 401 is an error", ptyOpts{mode: "echo", unauthorized: 2, wait: exited}, false, "sandbox sb1: attach to a terminal", 2, 2},
		{"a dropped socket", ptyOpts{mode: "drop", wait: exited}, false, "sandbox sb1: the terminal's connection ended before its process did", 1, 1},
		{"closed while the process runs", ptyOpts{mode: "echo", wait: map[string]any{"exitCode": nil, "reason": "timed_out"}}, false, "sandbox sb1: the terminal closed while its process still runs", 1, 1},
		{"cancelled", ptyOpts{mode: "hold", wait: exited}, true, "context canceled", 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var f *fake
			side := &ptySide{}
			f, c := newFake(t, ptyRoutes(&f, tc.o, side))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			out := &cancelWriter{}
			if tc.cancel {
				out.onWrite = cancel
			}
			argv := []string{"env", "TERM=xterm-256color", "tmux", "attach-session"}
			code, err := c.exec(ctx, "sb1", argv, pool.ExecOpts{PTY: true, Stdin: strings.NewReader("hello\r"), Stdout: out})
			side.open.Wait()
			c.Close()
			if tc.want == "" {
				if err != nil || code != 7 {
					t.Fatalf("exec = %d, %v; want 7", code, err)
				}
				if tc.o.mode == "ended" {
					if out.String() != earlyOutput {
						t.Errorf("output %q, want the logs' %q", out.String(), earlyOutput)
					}
				} else if out.String() != "hello\r" || side.input() != "hello\r" {
					t.Errorf("output %q, typed %q; want the input both ways", out.String(), side.input())
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("exec = %d, %v; want an error saying %q", code, err, tc.want)
			}
			if tc.cancel && !errors.Is(err, context.Canceled) {
				t.Errorf("err %v, want the cancel", err)
			}
			// The logs are read only when the socket brought nothing: never twice.
			if n, want := len(f.at("GET /tb/sb1/processes/p1/logs")), map[bool]int{true: 1}[tc.o.mode == "ended"]; n != want {
				t.Errorf("%d log reads, want %d", n, want)
			}
			var body processReq
			decode(t, f.at("POST /tb/sb1/processes")[0].Body, &body)
			if body.Kind != "pty" || !slices.Equal(body.Argv, argv) || body.Stdin != "open" || body.KeepLogs != "until_cleanup" || body.Terminal == nil || *body.Terminal != (termSize{120, 40}) {
				t.Errorf("start body %+v", body)
			}
			if n, m := len(f.at("GET /tb/sb1/processes/p1/attach")), len(f.at("POST /sandboxes/sb1/access-token")); n != tc.attaches || m != tc.tokens {
				t.Errorf("%d attaches and %d tokens, want %d and %d", n, m, tc.attaches, tc.tokens)
			}
			if n := len(f.at("DELETE /tb/sb1/processes/p1")); n != 1 {
				t.Errorf("%d deletes of the process, want 1", n)
			}
			checkRedraw(t, f, tc.attaches > int(tc.o.unauthorized))
		})
	}
}

// checkRedraw checks that, once the socket opened, the terminal was set
// to 39 rows and back to 40, after it (or never, when it did not open).
func checkRedraw(t *testing.T, f *fake, opened bool) {
	t.Helper()
	var calls []string
	var rows []int
	for _, r := range f.seen("") {
		switch r.Method + " " + r.Path {
		case "GET /tb/sb1/processes/p1/attach":
			calls = append(calls, "attach")
		case "POST /tb/sb1/processes/p1/resize":
			var s termSize
			decode(t, r.Body, &s)
			calls, rows = append(calls, "resize"), append(rows, s.Rows)
		}
	}
	if !opened {
		if len(rows) != 0 {
			t.Errorf("resized %v with no socket open", rows)
		}
		return
	}
	if !slices.Equal(rows, []int{39, 40}) || calls[len(calls)-3] != "attach" {
		t.Errorf("calls %v, rows %v; want the open attach, then 39 and 40", calls, rows)
	}
}
