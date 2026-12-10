package daytonax

// A PTY exec: a toolbox process of kind "pty", joined over its terminal's
// WebSocket.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/pool"
)

// PTY size for an attach: ExecOpts carries none, so a fixed one, E2B's.
const ptyCols, ptyRows = 120, 40

// ptyInputChunk is the most input one frame carries; endWaitMs is how long
// a process may take, after its terminal's close frame, to show as ended.
const (
	ptyInputChunk = 32 << 10
	endWaitMs     = 5000
)

// termSize is a terminal's size, as a pty process's start and a resize
// take it.
type termSize struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

// ptyExec runs argv in sandbox id on a terminal: what o.Stdin brings is
// typed into it, its output goes to o.Stdout, and the process's exit code
// is the result once the server closes the socket. A process that ended
// before the socket opened sent nothing on it: its output is then read
// from its kept logs. The process is deleted however the exec ends, so no
// shell is left running.
func (c *Client) ptyExec(ctx context.Context, id string, argv []string, o pool.ExecOpts) (int, error) {
	req := processReq{Kind: "pty", Argv: argv, Stdin: "open", KeepLogs: "until_cleanup", Terminal: &termSize{ptyCols, ptyRows}}
	p, err := c.startProcess(ctx, id, req, 0, "")
	if err != nil {
		return -1, err
	}
	defer c.purge(ctx, id, p.ID)
	ws, err := c.attach(ctx, id, p.ID)
	if err != nil {
		return -1, err
	}
	defer ws.close()
	stop := context.AfterFunc(ctx, ws.close) // a cancel ends the read below
	defer stop()
	c.redraw(ctx, id, p.ID)
	fctx, stopInput := context.WithCancel(ctx)
	defer stopInput()
	input := make(chan error, 1)
	if o.Stdin != nil {
		go func() {
			err := feedPTY(fctx, ws, o.Stdin)
			input <- err // before the close below, so the read that fails finds it
			if err != nil && fctx.Err() == nil {
				ws.close()
			}
		}()
	}
	got, err := copyTerminal(ctx, id, ws, o.Stdout, input)
	if err != nil {
		return -1, err
	}
	code, err := c.waitOnce(ctx, id, p.ID, endWaitMs)
	if err != nil {
		return -1, err
	}
	if code == nil {
		return -1, fmt.Errorf("sandbox %s: the terminal closed while its process still runs", id)
	}
	if got > 0 || o.Stdout == nil {
		return *code, nil // what the socket brought is the output; the logs hold it again
	}
	// Read before the deferred purge deletes them; base64 keeps a
	// terminal's bytes as they are. Its channel ("pty") goes to stdout.
	p.ExitCode = code
	if _, err := c.follow(ctx, id, p, encBase64, "", o.Stdout, nil); err != nil {
		// The process ended with a known code; output that cannot be read
		// back does not change it, so it is logged, not returned.
		logx.For("daytona").Warn("read a terminal's output from its logs", "sandbox", id, "process", p.ID, "err", err)
	}
	return *code, nil
}

// attach opens process pid's terminal socket, with a new toolbox token
// once if the one kept is refused.
func (c *Client) attach(ctx context.Context, id, pid string) (*wsConn, error) {
	if err := c.underTest(); err != nil {
		return nil, err
	}
	path := "/processes/" + url.PathEscape(pid) + "/attach"
	var ws *wsConn
	err := c.withToolbox(ctx, id, func(t toolbox) error {
		var err error
		ws, err = dialWS(ctx, c.ws, t.base+path, t.token)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("sandbox %s: attach to a terminal: %w", id, err)
	}
	return ws, nil
}

// redraw sets process pid's terminal one row short and back. Output from
// before the socket opened is not sent on it; the resize makes tmux draw
// the whole screen again. A resize that fails only leaves the screen to
// fill in as it changes, so it is logged, not an error.
func (c *Client) redraw(ctx context.Context, id, pid string) {
	u := "/processes/" + url.PathEscape(pid) + "/resize"
	for _, rows := range []int{ptyRows - 1, ptyRows} {
		if err := c.tb(ctx, id, request{method: http.MethodPost, url: u, body: termSize{ptyCols, rows}}); err != nil {
			logx.For("daytona").Warn("resize a terminal to redraw it", "sandbox", id, "process", pid, "rows", rows, "err", err)
		}
	}
}

// copyTerminal writes the terminal's output to out (nil drops it) until
// the server's close frame, and says how many bytes came. A socket that
// ends without one is an error naming the sandbox, or the input's failure
// that closed it.
func copyTerminal(ctx context.Context, id string, ws *wsConn, out io.Writer, input <-chan error) (int, error) {
	got := 0
	for {
		msg, err := ws.readMessage()
		switch {
		case errors.Is(err, errWSClosed):
			return got, nil
		case err != nil && ctx.Err() != nil:
			return got, fmt.Errorf("sandbox %s: attach: %w", id, ctx.Err())
		case err != nil:
			select {
			case ierr := <-input:
				if ierr != nil {
					return got, fmt.Errorf("sandbox %s: type into the terminal: %w", id, ierr)
				}
			default:
			}
			return got, fmt.Errorf("sandbox %s: the terminal's connection ended before its process did: %w", id, err)
		}
		got += len(msg)
		if out == nil {
			continue
		}
		if _, err := out.Write(msg); err != nil {
			return got, fmt.Errorf("sandbox %s: copy the terminal's output: %w", id, err)
		}
	}
}

// feedPTY sends what r brings to the terminal as binary frames. A
// terminal has no stdin to close, so r's end ends the input alone.
func feedPTY(ctx context.Context, ws *wsConn, r io.Reader) error {
	buf := make([]byte, ptyInputChunk)
	for {
		n, rerr := r.Read(buf)
		if ctx.Err() != nil {
			return fmt.Errorf("input after the attach ended: %w", ctx.Err()) // read by no one: what a blocked read brought goes nowhere
		}
		if n > 0 {
			if err := ws.writeBinary(buf[:n]); err != nil {
				return err
			}
		}
		if errors.Is(rerr, io.EOF) {
			return nil
		}
		if rerr != nil {
			return fmt.Errorf("read stdin: %w", rerr)
		}
	}
}
