package daytonax

// A minimal RFC 6455 WebSocket client, standard library only, for a
// toolbox process's terminal (/processes/{id}/attach). It does what an
// attach needs and no more: no extensions, no subprotocols, binary frames
// out, any data frames in.

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1" // RFC 6455 fixes SHA-1 for Sec-WebSocket-Accept; it guards nothing
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Opcodes (RFC 6455, section 5.2).
const (
	opCont   = 0x0
	opText   = 0x1
	opBinary = 0x2
	opClose  = 0x8
	opPing   = 0x9
	opPong   = 0xA
)

// wsMaxMessage caps a frame, and a message joined from fragments: a
// terminal's output comes in small frames, so a larger one is a fault.
const wsMaxMessage = 16 << 20

// wsGUID is the key suffix the server hashes into Sec-WebSocket-Accept.
const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// errWSClosed is the server's close frame: the socket ended as it should.
var errWSClosed = errors.New("websocket: closed by the server")

// newWSTransport dials WebSockets over HTTP/1.1 only: the toolbox answers
// an upgrade over HTTP/2 with a 400. An empty TLSNextProto turns HTTP/2
// off; a 101's Body is then the connection itself.
func newWSTransport() *http.Transport {
	return &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: time.Minute,
		ForceAttemptHTTP2:     false,
		TLSNextProto:          map[string]func(string, *tls.Conn) http.RoundTripper{},
	}
}

// wsConn is one client WebSocket. Reads are the caller's alone; writes
// may come from several goroutines (input, and the pong a read sends).
type wsConn struct {
	rw  io.ReadWriteCloser
	br  *bufio.Reader
	wmu sync.Mutex
}

// dialWS opens a WebSocket to u (http or https) with token as the bearer.
// An answer other than 101 is an *APIError (a 401 among them); a 101
// without the right Sec-WebSocket-Accept is refused.
func dialWS(ctx context.Context, tr http.RoundTripper, u, token string) (*wsConn, error) {
	var nonce [16]byte
	_, _ = rand.Read(nonce[:]) // crypto/rand.Read never fails (Go 1.24+)
	key := base64.StdEncoding.EncodeToString(nonce[:])
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("websocket %s: %w", pathOf(u), err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", key)
	resp, err := tr.RoundTrip(req)
	if err != nil {
		return nil, fmt.Errorf("websocket %s: %w", pathOf(u), &netError{err})
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		defer resp.Body.Close()
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10)) // the error answer is all we want from it; a short read only cuts its message
		return nil, apiError(request{method: http.MethodGet, url: u}, resp, data)
	}
	rw, ok := resp.Body.(io.ReadWriteCloser)
	if !ok {
		resp.Body.Close()
		return nil, fmt.Errorf("websocket %s: the 101 answer is not a connection", pathOf(u))
	}
	if !strings.EqualFold(resp.Header.Get("Upgrade"), "websocket") || resp.Header.Get("Sec-WebSocket-Accept") != wsAccept(key) {
		rw.Close()
		return nil, fmt.Errorf("websocket %s: the server's handshake is not a WebSocket's (Upgrade %q, a wrong Sec-WebSocket-Accept)", pathOf(u), resp.Header.Get("Upgrade"))
	}
	return &wsConn{rw: rw, br: bufio.NewReader(rw)}, nil
}

// wsAccept is the Sec-WebSocket-Accept a server answers key with.
func wsAccept(key string) string {
	h := sha1.Sum([]byte(key + wsGUID))
	return base64.StdEncoding.EncodeToString(h[:])
}

// close drops the connection; a read blocked on it returns. It is the
// end of the socket either way, so an error closing it changes nothing.
func (w *wsConn) close() { _ = w.rw.Close() }

// readMessage is the next data message's payload, its fragments joined.
// It answers a ping with a pong and skips a pong. The server's close
// frame is errWSClosed (answered with a close frame); a connection that
// ends without one, or breaks the protocol, is another error.
func (w *wsConn) readMessage() ([]byte, error) {
	var msg []byte
	inMsg := false
	for {
		fin, op, p, err := w.readFrame()
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF // EOF before a close frame is a drop
			}
			return nil, err
		}
		switch op {
		case opPing:
			if err := w.write(opPong, p); err != nil {
				return nil, fmt.Errorf("websocket: answer a ping: %w", err)
			}
			continue
		case opPong:
			continue
		case opClose:
			// Echo the status code, as RFC 6455 asks; the server may have
			// closed already, so a failed reply changes nothing.
			_ = w.write(opClose, p[:min(len(p), 2)])
			return nil, errWSClosed
		case opText, opBinary:
			if inMsg {
				return nil, errors.New("websocket: a new message inside a fragmented one")
			}
			msg, inMsg = p, true
		case opCont:
			if !inMsg {
				return nil, errors.New("websocket: a continuation frame with no message to continue")
			}
			if len(msg)+len(p) > wsMaxMessage {
				return nil, fmt.Errorf("websocket: a message over %d bytes", wsMaxMessage)
			}
			msg = append(msg, p...)
		default:
			return nil, fmt.Errorf("websocket: unknown opcode %#x", op)
		}
		if fin {
			return msg, nil
		}
	}
}

// readFrame reads one frame (RFC 6455, section 5.2). A server's frames are never
// masked and, with no extension agreed, set no reserved bits; a control
// frame is whole and at most 125 bytes.
func (w *wsConn) readFrame() (fin bool, op byte, payload []byte, err error) {
	var h [2]byte
	if _, err := io.ReadFull(w.br, h[:]); err != nil {
		return false, 0, nil, err
	}
	fin, op = h[0]&0x80 != 0, h[0]&0x0F
	if h[0]&0x70 != 0 {
		return false, 0, nil, errors.New("websocket: a frame with reserved bits set")
	}
	if h[1]&0x80 != 0 {
		return false, 0, nil, errors.New("websocket: a masked frame from the server")
	}
	n := uint64(h[1] & 0x7F)
	switch n {
	case 126:
		var b [2]byte
		if _, err := io.ReadFull(w.br, b[:]); err != nil {
			return false, 0, nil, unexpected(err)
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err := io.ReadFull(w.br, b[:]); err != nil {
			return false, 0, nil, unexpected(err)
		}
		n = binary.BigEndian.Uint64(b[:])
	}
	if op >= opClose && (!fin || n > 125) {
		return false, 0, nil, fmt.Errorf("websocket: a control frame (opcode %#x) fragmented or over 125 bytes", op)
	}
	if n > wsMaxMessage {
		return false, 0, nil, fmt.Errorf("websocket: a frame of %d bytes, over %d", n, wsMaxMessage)
	}
	payload = make([]byte, n)
	if _, err := io.ReadFull(w.br, payload); err != nil {
		return false, 0, nil, unexpected(err)
	}
	return fin, op, payload, nil
}

// unexpected is err with an EOF inside a frame said as such.
func unexpected(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// writeBinary sends p as one binary frame.
func (w *wsConn) writeBinary(p []byte) error { return w.write(opBinary, p) }

// write sends one whole frame, masked as a client's must be (RFC 6455,
// section 5.3), in a single write so frames from two goroutines never
// interleave.
func (w *wsConn) write(op byte, p []byte) error {
	buf := make([]byte, 0, 14+len(p))
	buf = append(buf, 0x80|op)
	switch n := len(p); {
	case n < 126:
		buf = append(buf, 0x80|byte(n))
	case n <= 0xFFFF:
		buf = append(buf, 0x80|126)
		buf = binary.BigEndian.AppendUint16(buf, uint16(n))
	default:
		buf = append(buf, 0x80|127)
		buf = binary.BigEndian.AppendUint64(buf, uint64(n))
	}
	var mask [4]byte
	_, _ = rand.Read(mask[:]) // crypto/rand.Read never fails (Go 1.24+)
	buf = append(buf, mask[:]...)
	for i, b := range p {
		buf = append(buf, b^mask[i%4])
	}
	w.wmu.Lock()
	defer w.wmu.Unlock()
	if _, err := w.rw.Write(buf); err != nil {
		return fmt.Errorf("websocket: write a frame: %w", err)
	}
	return nil
}
