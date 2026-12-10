package e2bx

// envd, the agent in every E2B sandbox: its process service over the
// Connect protocol with JSON (a streamed Start, unary SendInput,
// CloseStdin and SendSignal) and its file API, on plain HTTP. Every call
// runs as root (pods and the hub must: a relay pod refuses otherwise).

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// SandboxURLEnv overrides envd's address for every sandbox (tests); the
// sandbox's id still goes in E2b-Sandbox-Id.
const SandboxURLEnv = "E2B_SANDBOX_URL"

// EnvdPort is envd's port in every sandbox.
const EnvdPort = 49983

// keepalive is how often, in seconds, envd sends a keepalive on a quiet
// stream, so a proxy does not close a command that prints nothing.
const keepalive = "30"

// PTY size for an attach: ExecOpts carries none, so a fixed one.
const ptyCols, ptyRows = 120, 40

// inputChunk is the most stdin one SendInput carries.
const inputChunk = 32 << 10

// envd is one sandbox's envd: its id, access token and traffic domain.
type envd struct {
	id, token, domain string
}

// base is envd's address: SandboxURLEnv, sandbox.<domain> on E2B's own
// domain (the sandbox named by header), else the sandbox's own host.
func (e envd) base() string {
	if u := strings.TrimRight(os.Getenv(SandboxURLEnv), "/"); u != "" {
		return u
	}
	d := e.domain
	if d == "" {
		d = DefaultDomain
	}
	if d == DefaultDomain {
		return "https://sandbox." + d
	}
	return fmt.Sprintf("https://%d-%s.%s", EnvdPort, e.id, d)
}

// set puts envd's routing and auth headers on h, as root.
func (e envd) set(h http.Header) {
	h.Set("E2b-Sandbox-Id", e.id)
	h.Set("E2b-Sandbox-Port", fmt.Sprint(EnvdPort))
	if e.token != "" {
		h.Set("X-Access-Token", e.token)
	}
	h.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("root:")))
}

// newRequest is a request to envd at path (with its query), checked
// against the test guard.
func (e envd) newRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	u := e.base() + path
	if err := underTest(u); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, fmt.Errorf("envd %s: %w", pathOf(path), err)
	}
	e.set(req.Header)
	return req, nil
}

// envdError is a non-2xx answer from envd: Connect's {code, message}, or
// the body as it came.
func envdError(path string, resp *http.Response) error {
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10)) // what came is what the error shows
	var ce connectError
	if json.Unmarshal(data, &ce) == nil && (ce.Code != "" || ce.Message != "") {
		return fmt.Errorf("envd %s: %d: %w", pathOf(path), resp.StatusCode, &ce)
	}
	msg := strings.TrimSpace(string(data))
	if len(msg) > 200 {
		msg = msg[:200] + "…"
	}
	return fmt.Errorf("envd %s: %d: %s", pathOf(path), resp.StatusCode, msg)
}

// unary is one unary Connect call of the process service.
func (c *Client) unary(ctx context.Context, e envd, method string, body any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("envd %s: %w", method, err)
	}
	path := "/process.Process/" + method
	req, err := e.newRequest(ctx, http.MethodPost, path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	resp, err := c.stream.Do(req)
	if err != nil {
		return fmt.Errorf("envd %s: %w", method, &netError{err})
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return envdError(path, resp)
	}
	_, _ = io.Copy(io.Discard, resp.Body) // an empty message; drained so the connection is reused
	return nil
}

// selector names a process by its pid or, before its pid is known, by
// the tag its start gave it (process.ProcessSelector is either).
type selector struct {
	Pid uint32 `json:"pid,omitempty"`
	Tag string `json:"tag,omitempty"`
}

// startReq is process.StartRequest.
type startReq struct {
	Process struct {
		Cmd  string            `json:"cmd"`
		Args []string          `json:"args"`
		Envs map[string]string `json:"envs,omitempty"`
	} `json:"process"`
	PTY   *ptyReq `json:"pty,omitempty"`
	Tag   string  `json:"tag,omitempty"`
	Stdin bool    `json:"stdin"`
}

type ptyReq struct {
	Size struct {
		Cols uint32 `json:"cols"`
		Rows uint32 `json:"rows"`
	} `json:"size"`
}

// procEvent is one message of a Start stream.
type procEvent struct {
	Event struct {
		Start *struct {
			Pid uint32 `json:"pid"`
		} `json:"start"`
		Data *struct {
			Stdout []byte `json:"stdout"`
			Stderr []byte `json:"stderr"`
			PTY    []byte `json:"pty"`
		} `json:"data"`
		End *endEvent `json:"end"`
	} `json:"event"`
}

type endEvent struct {
	ExitCode int    `json:"exitCode"`
	Exited   bool   `json:"exited"`
	Status   string `json:"status"`
	Error    string `json:"error"`
}

// command is what to start: argv through sh, which finds it on PATH, with
// env, a PTY or stdin as asked.
func command(argv []string, env map[string]string, pty, stdin bool) startReq {
	var r startReq
	r.Process.Cmd = "/bin/sh"
	r.Process.Args = append([]string{"-c", `exec "$@"`, "sh"}, argv...)
	r.Process.Envs = env
	if pty {
		r.PTY = &ptyReq{}
		r.PTY.Size.Cols, r.PTY.Size.Rows = ptyCols, ptyRows
	}
	r.Stdin = stdin
	return r
}

// start opens a Start stream for r. There is no Connect-Timeout-Ms: the
// process lives until it ends, whatever becomes of the stream.
func (c *Client) start(ctx context.Context, e envd, r startReq) (io.ReadCloser, error) {
	body, err := envelope(r)
	if err != nil {
		return nil, err
	}
	const path = "/process.Process/Start"
	req, err := e.newRequest(ctx, http.MethodPost, path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/connect+json")
	req.Header.Set("Connect-Protocol-Version", "1")
	req.Header.Set("Keepalive-Ping-Interval", keepalive)
	resp, err := c.stream.Do(req)
	if err != nil {
		return nil, fmt.Errorf("envd start: %w", &netError{err})
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		return nil, envdError(path, resp)
	}
	return resp.Body, nil
}

// startDetached starts argv and returns its pid once envd says it runs,
// leaving it running: dropping the stream does not end the process.
func (c *Client) startDetached(ctx context.Context, e envd, argv []string, env map[string]string) (uint32, error) {
	rc, err := c.start(ctx, e, command(argv, env, false, false))
	if err != nil {
		return 0, err
	}
	defer rc.Close()
	for {
		var ev procEvent
		if err := readEnvelope(rc, &ev); err != nil {
			if errors.Is(err, errStreamEnd) {
				err = errors.New("the stream ended before the process started")
			}
			return 0, fmt.Errorf("envd start: %w", err)
		}
		switch {
		case ev.Event.Start != nil:
			return ev.Event.Start.Pid, nil
		case ev.Event.End != nil:
			return 0, fmt.Errorf("envd start: the process ended at once: %s", ev.Event.End.describe())
		}
	}
}

// describe says how a process ended.
func (e *endEvent) describe() string {
	s := fmt.Sprintf("exit %d", e.ExitCode)
	if e.Status != "" {
		s += " (" + e.Status + ")"
	}
	if e.Error != "" {
		s += ": " + e.Error
	}
	return s
}

// killWait bounds the SIGKILL sent to a process whose exec was cancelled.
const killWait = 10 * time.Second

// exec runs argv in e and returns its exit code: its output goes to o's
// writers as it comes, o.Stdin to its stdin (then CloseStdin; with a PTY,
// to the terminal). A cancelled ctx kills the process (SIGKILL).
func (c *Client) exec(ctx context.Context, e envd, argv []string, env map[string]string, o execIO) (int, error) {
	// A tag names the process before envd says its pid, so a cancel then
	// still kills it.
	req := command(argv, env, o.pty, o.stdin != nil)
	req.Tag = "lattice-" + newKey()
	proc := selector{Tag: req.Tag}
	rc, err := c.start(ctx, e, req)
	if err != nil {
		if ctx.Err() != nil {
			c.kill(ctx, e, proc) // the start may have reached envd
		}
		return -1, err
	}
	defer rc.Close()
	// The input stops with the exec: a stdin still being read (a
	// terminal's) sends nothing to a process that has ended.
	fctx, stopInput := context.WithCancel(ctx)
	defer stopInput()
	var input chan error
	for {
		var ev procEvent
		err := readEnvelope(rc, &ev)
		if err != nil {
			if ctx.Err() != nil {
				c.kill(ctx, e, proc)
				return -1, fmt.Errorf("envd exec: %w", ctx.Err())
			}
			if errors.Is(err, errStreamEnd) {
				err = errors.New("the stream ended before the process did")
			}
			return -1, fmt.Errorf("envd exec: %w", err)
		}
		switch {
		case ev.Event.Start != nil && proc.Pid == 0:
			proc = selector{Pid: ev.Event.Start.Pid}
			if o.stdin != nil {
				input = make(chan error, 1)
				pid := proc.Pid
				go func() { input <- c.feed(fctx, e, pid, o.stdin, o.pty) }()
			}
		case ev.Event.Data != nil:
			if err := o.write(ev.Event.Data.Stdout, ev.Event.Data.Stderr, ev.Event.Data.PTY); err != nil {
				c.kill(ctx, e, proc)
				return -1, fmt.Errorf("envd exec: write its output: %w", err)
			}
		case ev.Event.End != nil:
			return endOf(ev.Event.End, input)
		}
	}
}

// endOf is the exec's result from its end event, and the input's failure
// when it failed (an input still being read does not hold the end).
func endOf(end *endEvent, input chan error) (int, error) {
	select {
	case err := <-input:
		if err != nil {
			return -1, fmt.Errorf("envd exec: send its stdin: %w", err)
		}
	default:
	}
	if !end.Exited && end.Error != "" {
		return -1, fmt.Errorf("envd exec: %s", end.describe())
	}
	return end.ExitCode, nil
}

// feed sends r to process pid in chunks, then closes its stdin (not a
// PTY's, which has none to close). It stops once ctx ends (the exec
// returned: what a blocked read brings later goes nowhere) and at the
// first input envd refuses (the process is gone).
func (c *Client) feed(ctx context.Context, e envd, pid uint32, r io.Reader, pty bool) error {
	buf := make([]byte, inputChunk)
	field := "stdin"
	if pty {
		field = "pty"
	}
	for {
		n, rerr := r.Read(buf)
		if ctx.Err() != nil {
			return fmt.Errorf("stdin after the exec ended: %w", ctx.Err()) // read by no one: the exec has its result
		}
		if n > 0 {
			in := map[string]any{"process": selector{Pid: pid}, "input": map[string][]byte{field: buf[:n]}}
			if err := c.unary(ctx, e, "SendInput", in); err != nil {
				return fmt.Errorf("the process took no more input: %w", err)
			}
		}
		if errors.Is(rerr, io.EOF) {
			if pty {
				return nil
			}
			return c.unary(ctx, e, "CloseStdin", map[string]any{"process": selector{Pid: pid}})
		}
		if rerr != nil {
			return fmt.Errorf("read stdin: %w", rerr)
		}
	}
}

// kill sends SIGKILL to the process proc names (its pid, or its tag
// before the pid came), once ctx has ended: on a context of its own.
func (c *Client) kill(ctx context.Context, e envd, proc selector) {
	kctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), killWait)
	defer cancel()
	_ = c.unary(kctx, e, "SendSignal", map[string]any{"process": proc, "signal": "SIGNAL_SIGKILL"}) // best effort: the sandbox's lease ends it anyway
}

// execIO is an exec's streams.
type execIO struct {
	pty            bool
	stdin          io.Reader
	stdout, stderr io.Writer
}

func (o execIO) write(stdout, stderr, pty []byte) error {
	for _, w := range []struct {
		b  []byte
		to io.Writer
	}{{stdout, o.stdout}, {stderr, o.stderr}, {pty, o.stdout}} {
		if len(w.b) > 0 && w.to != nil {
			if _, err := w.to.Write(w.b); err != nil {
				return err
			}
		}
	}
	return nil
}

// upload writes r to path in e as root (POST /files, raw bytes; parents
// are made, a file there is replaced).
func (c *Client) upload(ctx context.Context, e envd, path string, r io.Reader, size int64) error {
	p := "/files?" + url.Values{"path": {path}, "username": {"root"}}.Encode()
	req, err := e.newRequest(ctx, http.MethodPost, p, r)
	if err != nil {
		return err
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := c.stream.Do(req)
	if err != nil {
		return fmt.Errorf("envd upload %s: %w", path, &netError{err})
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return envdError("/files", resp)
	}
	_, _ = io.Copy(io.Discard, resp.Body) // the entry's info, not needed
	return nil
}

// download copies path in e to w as root (GET /files): the bytes it
// wrote.
func (c *Client) download(ctx context.Context, e envd, path string, w io.Writer) (int64, error) {
	p := "/files?" + url.Values{"path": {path}, "username": {"root"}}.Encode()
	req, err := e.newRequest(ctx, http.MethodGet, p, nil)
	if err != nil {
		return 0, err
	}
	resp, err := c.stream.Do(req)
	if err != nil {
		return 0, fmt.Errorf("envd download %s: %w", path, &netError{err})
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return 0, envdError("/files", resp)
	}
	n, err := io.Copy(w, resp.Body)
	if err != nil {
		return n, fmt.Errorf("envd download %s: %w", path, err)
	}
	if resp.ContentLength >= 0 && n != resp.ContentLength {
		return n, fmt.Errorf("envd download %s: %d bytes came of %d", path, n, resp.ContentLength)
	}
	return n, nil
}
