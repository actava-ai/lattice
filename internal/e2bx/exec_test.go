package e2bx

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

var sbx = envd{id: "sb1", token: "envd-sb1", domain: "e2b.test"}

// An exec's stdout and stderr reach their writers, its exit code comes
// back, and the call carries envd's routing, token and root's user.
func TestExecOutputAndExit(t *testing.T) {
	f, c := newFake(t, nil)
	f.start = func(w http.ResponseWriter, _ *http.Request, _ startReq) {
		s := newStream(w)
		s.event(map[string]any{"start": map[string]any{"pid": 42}})
		s.event(map[string]any{"keepalive": map[string]any{}})
		s.event(map[string]any{"data": map[string]any{"stdout": base64.StdEncoding.EncodeToString([]byte("out\n"))}})
		s.event(map[string]any{"data": map[string]any{"stderr": base64.StdEncoding.EncodeToString([]byte("err\n"))}})
		s.event(map[string]any{"end": map[string]any{"exitCode": 3, "exited": true, "status": "exit status 3"}})
		s.end(nil)
	}
	var out, errb bytes.Buffer
	code, err := c.exec(t.Context(), sbx, []string{"ls", "-l"}, map[string]string{"A": "1"}, execIO{stdout: &out, stderr: &errb})
	if err != nil || code != 3 || out.String() != "out\n" || errb.String() != "err\n" {
		t.Fatalf("code %d err %v out %q err %q", code, err, out.String(), errb.String())
	}
	r := f.at("POST /process.Process/Start")[0]
	for k, want := range map[string]string{
		"E2b-Sandbox-Id": "sb1", "E2b-Sandbox-Port": "49983", "X-Access-Token": "envd-sb1",
		"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte("root:")),
		"Content-Type":  "application/connect+json", "Connect-Protocol-Version": "1",
	} {
		if got := r.Header.Get(k); got != want {
			t.Errorf("header %s = %q, want %q", k, got, want)
		}
	}
	if r.Header.Get("Connect-Timeout-Ms") != "" {
		t.Error("a Start carries no timeout: the process lives until it ends")
	}
	var req startReq
	decode(t, r.Body[5:], &req)
	if req.Process.Cmd != "/bin/sh" || !slices.Equal(req.Process.Args[3:], []string{"ls", "-l"}) || req.Process.Envs["A"] != "1" || req.Stdin || req.PTY != nil {
		t.Errorf("start %+v", req)
	}
}

// stdin goes in chunks by SendInput, then CloseStdin; the process ends
// after it.
func TestExecStdin(t *testing.T) {
	var mu sync.Mutex
	var got []byte
	closed := make(chan struct{})
	f, c := newFake(t, map[string]http.HandlerFunc{
		"POST /process.Process/SendInput": func(w http.ResponseWriter, r *http.Request) {
			var in struct {
				Process selector          `json:"process"`
				Input   map[string][]byte `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			mu.Lock()
			got = append(got, in.Input["stdin"]...)
			mu.Unlock()
			reply(w, 200, map[string]any{})
		},
		"POST /process.Process/CloseStdin": func(w http.ResponseWriter, _ *http.Request) {
			close(closed)
			reply(w, 200, map[string]any{})
		},
	})
	f.start = func(w http.ResponseWriter, r *http.Request, req startReq) {
		if !req.Stdin {
			t.Error("stdin not asked for")
		}
		s := newStream(w)
		s.event(map[string]any{"start": map[string]any{"pid": 9}})
		select {
		case <-closed:
		case <-r.Context().Done():
			return
		}
		s.event(map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
		s.end(nil)
	}
	in := bytes.Repeat([]byte("x"), inputChunk+100)
	code, err := c.exec(t.Context(), sbx, []string{"cat"}, nil, execIO{stdin: bytes.NewReader(in)})
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v", code, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !bytes.Equal(got, in) {
		t.Errorf("stdin came as %d bytes, want %d", len(got), len(in))
	}
	if n := len(f.at("POST /process.Process/SendInput")); n != 2 {
		t.Errorf("%d SendInput calls, want 2 chunks", n)
	}
}

// A cancelled exec kills its process: SIGKILL to its pid.
func TestExecCancelKills(t *testing.T) {
	f, c := newFake(t, nil)
	f.start = func(w http.ResponseWriter, r *http.Request, _ startReq) {
		s := newStream(w)
		s.event(map[string]any{"start": map[string]any{"pid": 11}})
		s.event(map[string]any{"data": map[string]any{"stdout": base64.StdEncoding.EncodeToString([]byte("running"))}})
		<-r.Context().Done()
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	out := writerFunc(func(b []byte) (int, error) { cancel(); return len(b), nil })
	_, err := c.exec(ctx, sbx, []string{"sleep", "1000"}, nil, execIO{stdout: out})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v, want cancelled", err)
	}
	sig := f.at("POST /process.Process/SendSignal")
	if len(sig) != 1 {
		t.Fatalf("%d SendSignal calls, want 1", len(sig))
	}
	var body struct {
		Process selector `json:"process"`
		Signal  string   `json:"signal"`
	}
	decode(t, sig[0].Body, &body)
	if body.Process.Pid != 11 || body.Signal != "SIGNAL_SIGKILL" {
		t.Errorf("signal %+v", body)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }

// A detached start returns at start{pid}, before the process ends.
func TestStartDetached(t *testing.T) {
	f, c := newFake(t, nil)
	done := make(chan struct{})
	f.start = func(w http.ResponseWriter, r *http.Request, _ startReq) {
		defer close(done)
		s := newStream(w)
		s.event(map[string]any{"start": map[string]any{"pid": 5}})
		<-r.Context().Done() // the process runs on; the caller has left
	}
	pid, err := c.startDetached(t.Context(), sbx, []string{"lattice", "pod", "run"}, map[string]string{"X": "y"})
	if err != nil || pid != 5 {
		t.Fatalf("pid %d err %v", pid, err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the stream was not closed after the start")
	}
	if len(f.at("POST /process.Process/SendSignal")) != 0 {
		t.Error("a detached process was signalled")
	}
}

// A process that ends at once fails a detached start, with its reason.
func TestStartDetachedEndsAtOnce(t *testing.T) {
	f, c := newFake(t, nil)
	f.start = func(w http.ResponseWriter, _ *http.Request, _ startReq) {
		s := newStream(w)
		s.event(map[string]any{"end": map[string]any{"exitCode": 127, "exited": true, "error": "sh: not found"}})
		s.end(nil)
	}
	if _, err := c.startDetached(t.Context(), sbx, []string{"nope"}, nil); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("err %v", err)
	}
}

// The stream's own error, in its end envelope or as an HTTP error, fails
// the exec with envd's words.
func TestExecStreamErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		start  func(w http.ResponseWriter, r *http.Request, _ startReq)
		errHas string
	}{
		{"end envelope error", func(w http.ResponseWriter, _ *http.Request, _ startReq) {
			s := newStream(w)
			s.event(map[string]any{"start": map[string]any{"pid": 1}})
			s.end(&connectError{Code: "internal", Message: "envd lost the process"})
		}, "envd lost the process"},
		{"no end", func(w http.ResponseWriter, _ *http.Request, _ startReq) {
			s := newStream(w)
			s.event(map[string]any{"start": map[string]any{"pid": 1}})
		}, "unexpected EOF"},
		{"clean end before the process", func(w http.ResponseWriter, _ *http.Request, _ startReq) {
			newStream(w).end(nil)
		}, "ended before the process did"},
		{"http error", func(w http.ResponseWriter, _ *http.Request, _ startReq) {
			reply(w, 401, map[string]string{"code": "unauthenticated", "message": "invalid access token"})
		}, "invalid access token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, c := newFake(t, nil)
			f.start = tc.start
			if _, err := c.exec(t.Context(), sbx, []string{"true"}, nil, execIO{}); err == nil || !strings.Contains(err.Error(), tc.errHas) {
				t.Fatalf("err %v, want one with %q", err, tc.errHas)
			}
		})
	}
}

// With a PTY the start asks for a terminal, its output is the pty's and
// input goes as input.pty, with no CloseStdin.
func TestExecPTY(t *testing.T) {
	sent := make(chan []byte, 4)
	f, c := newFake(t, map[string]http.HandlerFunc{
		"POST /process.Process/SendInput": func(w http.ResponseWriter, r *http.Request) {
			var in struct {
				Input map[string][]byte `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			sent <- in.Input["pty"]
			reply(w, 200, map[string]any{})
		},
	})
	f.start = func(w http.ResponseWriter, r *http.Request, req startReq) {
		if req.PTY == nil || req.PTY.Size.Cols == 0 || req.PTY.Size.Rows == 0 {
			t.Errorf("pty %+v", req.PTY)
		}
		s := newStream(w)
		s.event(map[string]any{"start": map[string]any{"pid": 3}})
		select {
		case <-sent:
		case <-r.Context().Done():
			return
		}
		s.event(map[string]any{"data": map[string]any{"pty": base64.StdEncoding.EncodeToString([]byte("\x1b[1mhi"))}})
		s.event(map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
		s.end(nil)
	}
	var out bytes.Buffer
	code, err := c.exec(t.Context(), sbx, []string{"tmux", "attach"}, nil, execIO{pty: true, stdin: strings.NewReader("q"), stdout: &out})
	if err != nil || code != 0 || out.String() != "\x1b[1mhi" {
		t.Fatalf("code %d err %v out %q", code, err, out.String())
	}
	if len(f.at("POST /process.Process/CloseStdin")) != 0 {
		t.Error("a terminal's stdin was closed")
	}
}

// Files go up raw as root and come back whole.
func TestUploadDownload(t *testing.T) {
	f, c := newFake(t, nil)
	if err := c.upload(t.Context(), sbx, "/usr/local/bin/lattice", strings.NewReader("ELF"), 3); err != nil {
		t.Fatal(err)
	}
	r := f.at("POST /files")[0]
	if r.Header.Get("Content-Type") != "application/octet-stream" || !strings.Contains(r.Query, "username=root") || string(r.Body) != "ELF" {
		t.Errorf("upload %+v", r)
	}
	var out bytes.Buffer
	if n, err := c.download(t.Context(), sbx, "/usr/local/bin/lattice", &out); err != nil || n != 3 || out.String() != "ELF" {
		t.Fatalf("download %d %q %v", n, out.String(), err)
	}
	if _, err := c.download(t.Context(), sbx, "/nope", &out); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("a missing file: %v", err)
	}
}

// A cancel before envd said the pid still kills the process: by the tag
// its start gave it, unique to the exec.
func TestExecCancelBeforeStartKillsByTag(t *testing.T) {
	f, c := newFake(t, nil)
	reached := make(chan struct{})
	f.start = func(w http.ResponseWriter, r *http.Request, _ startReq) {
		newStream(w) // headers, then nothing: the start event never comes
		close(reached)
		<-r.Context().Done()
	}
	ctx, cancel := context.WithCancel(t.Context())
	go func() { <-reached; cancel() }()
	if _, err := c.exec(ctx, sbx, []string{"sleep", "1000"}, nil, execIO{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
	var start startReq
	decode(t, f.at("POST /process.Process/Start")[0].Body[5:], &start)
	if !strings.HasPrefix(start.Tag, "lattice-") {
		t.Fatalf("start tag %q", start.Tag)
	}
	sig := f.at("POST /process.Process/SendSignal")
	if len(sig) != 1 {
		t.Fatalf("%d SendSignal calls, want 1", len(sig))
	}
	var body struct {
		Process map[string]any `json:"process"`
		Signal  string         `json:"signal"`
	}
	decode(t, sig[0].Body, &body)
	if body.Process["tag"] != start.Tag || body.Process["pid"] != nil || body.Signal != "SIGNAL_SIGKILL" {
		t.Errorf("signal %+v, want SIGKILL to tag %s", body, start.Tag)
	}
}

// blockingReader gives nothing until released, then data once.
type blockingReader struct {
	release chan struct{}
	data    string
}

func (b *blockingReader) Read(p []byte) (int, error) {
	<-b.release
	return copy(p, b.data), nil
}

// An exec whose stdin is still being read (a terminal) returns when its
// process ends, and what that stdin brings later is not sent: feed stops
// with the exec.
func TestFeedStopsWithTheExec(t *testing.T) {
	_, c := newFake(t, nil)
	in := &blockingReader{release: make(chan struct{}), data: "late"}
	code, err := c.exec(t.Context(), sbx, []string{"true"}, nil, execIO{stdin: in})
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v", code, err)
	}
	// feed after the exec, as the goroutine would see it: its context ended.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	close(in.release)
	err = c.feed(ctx, sbx, 7, in, true)
	if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "after the exec ended") {
		t.Fatalf("feed after the end: %v; want it to stop before sending", err)
	}
}

// feed stops at the first input envd refuses: the process is gone.
func TestFeedStopsWhenTheProcessIsGone(t *testing.T) {
	f, c := newFake(t, map[string]http.HandlerFunc{
		"POST /process.Process/SendInput": func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 404, map[string]string{"code": "not_found", "message": "process with pid 7 not found"})
		},
	})
	in := strings.NewReader(strings.Repeat("y", 4*inputChunk))
	err := c.feed(t.Context(), sbx, 7, in, false)
	if err == nil || !strings.Contains(err.Error(), "took no more input") || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("err %v", err)
	}
	if n := len(f.at("POST /process.Process/SendInput")); n != 1 {
		t.Errorf("%d SendInput calls after the first was refused", n)
	}
}
