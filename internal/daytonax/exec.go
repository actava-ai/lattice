package daytonax

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/pool"
)

// Exec's limits: how long a POST waits for a quick command to end, the
// most stdin one request carries, how long a wait holds between reads of
// a running process's output, and how many reads of an ended process's
// output in a row may bring nothing before it is an error.
const (
	execWaitMs   = 30000
	stdinChunk   = 1 << 20
	followWaitMs = 2000
	logStalls    = 10
)

type processReq struct {
	Kind         string            `json:"kind"`
	Argv         []string          `json:"argv,omitempty"`
	ShellCommand string            `json:"shellCommand,omitempty"`
	Env          map[string]string `json:"env,omitempty"`
	User         string            `json:"user,omitempty"`
	Stdin        string            `json:"stdin"`
	// KeepLogs "until_cleanup" keeps a process's output after it exits,
	// until the process is deleted (purge).
	KeepLogs string `json:"keepLogs,omitempty"`
	// Terminal is a pty process's size.
	Terminal *termSize `json:"terminal,omitempty"`
}

type process struct {
	ID       string          `json:"id"`
	State    string          `json:"state"`
	ExitCode *int            `json:"exitCode"`
	Reason   string          `json:"reason"`
	Signal   json.RawMessage `json:"signal"`
	// Logs is the first page of output, inline in a start's answer when
	// it asked for them (logs=, with waitMs).
	Logs *logPage `json:"logs"`
}

type frame struct {
	Cursor   string `json:"cursor"`
	Channel  string `json:"channel"`
	Data     string `json:"data"`
	Encoding string `json:"encoding"`
}

type logPage struct {
	Frames     []frame    `json:"frames"`
	NextCursor flexString `json:"nextCursor"`
	EOF        bool       `json:"eof"`
	Encoding   string     `json:"encoding"`
	// TruncatedHead is output evicted before this page: lost when the page
	// is the first.
	TruncatedHead bool `json:"truncatedHead"`
}

// How an exec's output is read: as text (every exec; poolctl base64s what
// is binary itself), or as base64 (Get, a file's bytes as they are).
const (
	encText   = "text"
	encBase64 = "base64"
)

// startProcess starts a process in sandbox id; with waitMs > 0 Daytona
// holds the answer that long for it to end, and with logs (text or
// base64; it needs waitMs) the answer carries the first page of its
// output.
func (c *Client) startProcess(ctx context.Context, id string, req processReq, waitMs int, logs string) (process, error) {
	u := "/processes"
	if waitMs > 0 {
		u += fmt.Sprintf("?waitMs=%d", waitMs)
		if logs != "" {
			u += "&logs=" + url.QueryEscape(logs)
		}
	}
	var p process
	if err := c.tb(ctx, id, request{method: http.MethodPost, url: u, body: req, out: &p}); err != nil {
		return p, fmt.Errorf("sandbox %s: start a process: %w", id, err)
	}
	return p, nil
}

// exec runs argv in sandbox id with o's streams and returns its exit code;
// with o.PTY, on a terminal (ptyExec).
func (c *Client) exec(ctx context.Context, id string, argv []string, o pool.ExecOpts) (int, error) {
	if o.PTY {
		return c.ptyExec(ctx, id, argv, o)
	}
	return c.run(ctx, id, argv, o, encText)
}

// run is exec with its output read in enc. Without stdin, the start
// waits for the process and carries its first page of output, so a quick
// command costs one request: its result whole. The process keeps its
// output past its exit until it is read, then is deleted off the caller's
// path (purge).
func (c *Client) run(ctx context.Context, id string, argv []string, o pool.ExecOpts, enc string) (int, error) {
	req, wait, logs := processReq{Kind: "exec", Argv: argv, Stdin: "closed", KeepLogs: "until_cleanup"}, execWaitMs, enc
	if o.Stdin != nil {
		req.Stdin, wait, logs = "open", 0, ""
	}
	p, err := c.startProcess(ctx, id, req, wait, logs)
	if err != nil {
		return -1, err
	}
	defer c.purge(ctx, id, p.ID)
	if o.Stdin != nil {
		if err := c.sendStdin(ctx, id, p.ID, o.Stdin); err != nil {
			return -1, err
		}
	}
	cursor := ""
	if p.Logs != nil {
		if p.Logs.TruncatedHead {
			return -1, fmt.Errorf("sandbox %s: a process's output was evicted before it was read (more than Daytona keeps)", id)
		}
		if err := writeFrames(*p.Logs, enc, o.Stdout, o.Stderr); err != nil {
			return -1, fmt.Errorf("sandbox %s: copy a process's output: %w", id, err)
		}
		if p.State == "terminal" && p.Logs.EOF {
			code, err := exitOf(id, p.ExitCode, p.Reason, p.Signal)
			if err == nil && code == nil {
				err = fmt.Errorf("sandbox %s: the process ended with no exit code", id)
			}
			if err != nil {
				return -1, err
			}
			return *code, nil
		}
		if cursor = pageEnd(*p.Logs); cursor == "" && len(p.Logs.Frames) > 0 {
			return -1, fmt.Errorf("sandbox %s: a process's first output page names no cursor to read on from", id)
		}
	}
	return c.follow(ctx, id, p, enc, cursor, o.Stdout, o.Stderr)
}

// pageEnd is the cursor after page: its nextCursor, else its last frame's.
func pageEnd(page logPage) string {
	if next := string(page.NextCursor); next != "" {
		return next
	}
	if n := len(page.Frames); n > 0 {
		return page.Frames[n-1].Cursor
	}
	return ""
}

// purgeTimeout bounds a background purge; Close waits closeWait at most
// for the purges still going.
const (
	purgeTimeout = 30 * time.Second
	closeWait    = 5 * time.Second
)

// purge deletes process pid and the output it kept, in the background:
// the caller has its result already. One that fails is logged: the output
// stays until the sandbox goes. Close waits for purges still going.
func (c *Client) purge(ctx context.Context, id, pid string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), purgeTimeout)
	c.purges.Go(func() {
		defer cancel()
		err := c.tb(ctx, id, request{method: http.MethodDelete, url: "/processes/" + url.PathEscape(pid)})
		if err != nil && statusOf(err) != http.StatusNotFound {
			logx.For("daytona").Warn("delete a finished process", "sandbox", id, "process", pid, "err", err)
		}
	})
}

// Close waits for the purges still going, at most closeWait: a process's
// output is then left until its sandbox goes.
func (c *Client) Close() {
	c.ws.CloseIdleConnections()
	done := make(chan struct{})
	go func() {
		c.purges.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(closeWait):
		logx.For("daytona").Warn("finished processes not deleted yet; their output stays until their sandbox goes")
	}
}

// sendStdin streams in to process pid, then closes its stdin.
func (c *Client) sendStdin(ctx context.Context, id, pid string, in io.Reader) error {
	buf := make([]byte, stdinChunk)
	u := "/processes/" + url.PathEscape(pid) + "/stdin"
	for {
		n, rerr := io.ReadFull(in, buf)
		eof := errors.Is(rerr, io.EOF) || errors.Is(rerr, io.ErrUnexpectedEOF)
		if rerr != nil && !eof {
			return fmt.Errorf("read stdin for sandbox %s: %w", id, rerr)
		}
		body := map[string]any{"data": base64.StdEncoding.EncodeToString(buf[:n]), "encoding": "base64", "eof": eof}
		if err := c.tb(ctx, id, request{method: http.MethodPost, url: u, body: body}); err != nil {
			return fmt.Errorf("sandbox %s: write stdin: %w", id, err)
		}
		if eof {
			return nil
		}
	}
}

// waitProcess waits for process pid to end: its exit code.
func (c *Client) waitProcess(ctx context.Context, id, pid string) (*int, error) {
	for {
		t0 := time.Now()
		code, err := c.waitOnce(ctx, id, pid, 60000)
		if err != nil || code != nil {
			return code, err
		}
		if err := c.pace(ctx, t0, 60000); err != nil {
			return nil, fmt.Errorf("sandbox %s: wait for a process: %w", id, err)
		}
	}
}

// pace waits c.poll when a wait that began at t0 and could hold ms came
// back in less than half that: Daytona answered without waiting, and the
// next one is not sent at once.
func (c *Client) pace(ctx context.Context, t0 time.Time, ms int) error {
	if time.Since(t0) >= time.Duration(ms)*time.Millisecond/2 {
		return nil
	}
	return sleep(ctx, c.poll)
}

// waitOnce waits up to ms for process pid to end: its exit code, or nil
// while it runs. A process that ended without an exit code (on a signal,
// or lost or failed: any reason but timed_out, which is the wait's own
// end) is an error naming why.
func (c *Client) waitOnce(ctx context.Context, id, pid string, ms int) (*int, error) {
	u := fmt.Sprintf("/processes/%s/wait?timeoutMs=%d", url.PathEscape(pid), ms)
	var w struct {
		ExitCode *int            `json:"exitCode"`
		Reason   string          `json:"reason"`
		Signal   json.RawMessage `json:"signal"`
	}
	if err := c.tb(ctx, id, request{method: http.MethodGet, url: u, out: &w, retry: true}); err != nil {
		return nil, fmt.Errorf("sandbox %s: wait for a process: %w", id, err)
	}
	return exitOf(id, w.ExitCode, w.Reason, w.Signal)
}

// exitOf reads how a process ended: its exit code, or nil while it runs.
// One that ended without an exit code (on a signal, or lost or failed:
// any reason but timed_out, a wait's own end) is an error naming why.
func exitOf(id string, code *int, reason string, signal json.RawMessage) (*int, error) {
	if code != nil {
		return code, nil
	}
	if sig := strings.Trim(strings.TrimSpace(string(signal)), `"`); sig != "" && sig != "null" {
		return nil, fmt.Errorf("sandbox %s: the process ended on signal %s %s", id, sig, reason)
	}
	if reason != "" && reason != "timed_out" {
		return nil, fmt.Errorf("sandbox %s: the process ended with no exit code: %s", id, reason)
	}
	return nil, nil
}

// follow reads process p's output in enc as it comes, each frame to
// stdout or stderr by its channel (a nil writer drops it), until the
// process has ended and its output is all read: its exit code. Reading
// while the process runs keeps Daytona's retention from evicting output
// unread; while it runs and prints nothing, a short wait paces the reads.
// Output evicted all the same (truncatedHead, CURSOR_EXPIRED) is an error,
// as is output of an ended process that does not end within logStalls
// reads. It reads on from cursor: "" is the start, else the end of a page
// already written.
func (c *Client) follow(ctx context.Context, id string, p process, enc, cursor string, stdout, stderr io.Writer) (int, error) {
	code, stalls := p.ExitCode, 0
	for {
		page, err := c.logPage(ctx, id, p.ID, enc, cursor)
		if err != nil {
			return -1, err
		}
		if err := writeFrames(page, enc, stdout, stderr); err != nil {
			return -1, fmt.Errorf("sandbox %s: copy a process's output: %w", id, err)
		}
		if page.EOF {
			break
		}
		next := string(page.NextCursor)
		moved := len(page.Frames) > 0 || (next != "" && next != cursor)
		if next != "" {
			cursor = next
		}
		switch {
		case moved:
			stalls = 0
			continue
		case code == nil:
			t0 := time.Now()
			if code, err = c.waitOnce(ctx, id, p.ID, followWaitMs); err != nil {
				return -1, err
			}
			if code == nil { // ended: its output is read on at once
				err = c.pace(ctx, t0, followWaitMs)
			}
		default:
			if stalls++; stalls >= logStalls {
				return -1, fmt.Errorf("sandbox %s: a process's output did not end after it exited %d", id, *code)
			}
			err = sleep(ctx, c.poll)
		}
		if err != nil {
			return -1, fmt.Errorf("sandbox %s: read a process's output: %w", id, err)
		}
	}
	if code == nil {
		var err error
		if code, err = c.waitProcess(ctx, id, p.ID); err != nil {
			return -1, err
		}
	}
	return *code, nil
}

// logPage reads one page of process pid's output after cursor. Output
// that Daytona's retention evicted before it was read is an error: a
// command's output is never passed on with its head cut off. truncatedHead
// says so on the first page; after it, a cursor that was evicted answers
// CURSOR_EXPIRED (truncatedHead there speaks of frames already read).
func (c *Client) logPage(ctx context.Context, id, pid, enc, cursor string) (logPage, error) {
	u := "/processes/" + url.PathEscape(pid) + "/logs?encoding=" + enc
	if cursor != "" {
		u += "&cursor=" + url.QueryEscape(cursor)
	}
	var page logPage
	err := c.tb(ctx, id, request{method: http.MethodGet, url: u, out: &page, retry: true})
	switch {
	case codeOf(err) == "CURSOR_EXPIRED":
		return page, fmt.Errorf("sandbox %s: a process's output was evicted before it was read: %w", id, err)
	case err != nil:
		return page, fmt.Errorf("sandbox %s: read a process's output: %w", id, err)
	case page.TruncatedHead && cursor == "":
		return page, fmt.Errorf("sandbox %s: a process's output was evicted before it was read (more than Daytona keeps)", id)
	}
	return page, nil
}

// writeFrames writes a page's frames by channel. Base64 output that comes
// back in another encoding, or does not decode, is an error: a file's
// bytes are never written changed.
func writeFrames(page logPage, enc string, stdout, stderr io.Writer) error {
	for _, f := range page.Frames {
		w := stdout
		if f.Channel == "stderr" {
			w = stderr
		}
		if w == nil {
			continue
		}
		data := []byte(f.Data)
		if enc == encBase64 {
			if got := cmp.Or(f.Encoding, page.Encoding, encBase64); got != encBase64 {
				return fmt.Errorf("asked for base64 output, got %s", got)
			}
			var err error
			if data, err = base64.StdEncoding.DecodeString(f.Data); err != nil {
				return fmt.Errorf("output asked for in base64 does not decode: %w", err)
			}
		}
		if _, err := w.Write(data); err != nil {
			return err
		}
	}
	return nil
}
