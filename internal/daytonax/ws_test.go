package daytonax

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// wsUpgrade does a WebSocket server's side of the handshake by hand: it
// hijacks the connection and answers 101 with accept ("" sends the right
// Sec-WebSocket-Accept).
func wsUpgrade(w http.ResponseWriter, r *http.Request, accept string) (net.Conn, *bufio.Reader, error) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("the server cannot hijack")
	}
	conn, brw, err := hj.Hijack()
	if err != nil {
		return nil, nil, err
	}
	if accept == "" {
		accept = wsAccept(r.Header.Get("Sec-WebSocket-Key"))
	}
	if _, err := fmt.Fprintf(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", accept); err != nil {
		conn.Close()
		return nil, nil, err
	}
	return conn, brw.Reader, nil
}

// srvFrame is a server's frame: unmasked, in the length class n needs.
func srvFrame(fin bool, op byte, p []byte) []byte {
	b0 := op
	if fin {
		b0 |= 0x80
	}
	out := []byte{b0}
	switch n := len(p); {
	case n < 126:
		out = append(out, byte(n))
	case n <= 0xFFFF:
		out = binary.BigEndian.AppendUint16(append(out, 126), uint16(n))
	default:
		out = binary.BigEndian.AppendUint64(append(out, 127), uint64(n))
	}
	return append(out, p...)
}

// srvRead reads one client frame and unmasks it; an unmasked one is an
// error, as RFC 6455 has a server treat it.
func srvRead(br *bufio.Reader) (byte, []byte, error) {
	var h [2]byte
	if _, err := io.ReadFull(br, h[:]); err != nil {
		return 0, nil, err
	}
	if h[1]&0x80 == 0 {
		return 0, nil, errors.New("an unmasked client frame")
	}
	n := uint64(h[1] & 0x7F)
	switch n {
	case 126:
		var b [2]byte
		if _, err := io.ReadFull(br, b[:]); err != nil {
			return 0, nil, err
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err := io.ReadFull(br, b[:]); err != nil {
			return 0, nil, err
		}
		n = binary.BigEndian.Uint64(b[:])
	}
	var mask [4]byte
	if _, err := io.ReadFull(br, mask[:]); err != nil {
		return 0, nil, err
	}
	p := make([]byte, n)
	if _, err := io.ReadFull(br, p); err != nil {
		return 0, nil, err
	}
	for i := range p {
		p[i] ^= mask[i%4]
	}
	return h[0] & 0x0F, p, nil
}

// wsServer serves one handshake with accept and then runs script on the
// connection, which it closes after; wait blocks until the script is done.
func wsServer(t *testing.T, accept string, script func(conn net.Conn, br *bufio.Reader) error) (srv *httptest.Server, wait func()) {
	t.Helper()
	var wg sync.WaitGroup
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "websocket" || r.Header.Get("Connection") != "Upgrade" || r.Header.Get("Sec-WebSocket-Version") != "13" || r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("handshake headers %v", r.Header)
		}
		wg.Add(1) // before the 101: the client may wait as soon as it has it
		defer wg.Done()
		conn, br, err := wsUpgrade(w, r, accept)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		if err := script(conn, br); err != nil {
			t.Errorf("server: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, wg.Wait
}

// The RFC's own example: the key's accept is fixed by the standard.
func TestWSAccept(t *testing.T) {
	if got := wsAccept("dGhlIHNhbXBsZSBub25jZQ=="); got != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Errorf("accept %q", got)
	}
}

func TestWSHandshake(t *testing.T) {
	for _, tc := range []struct {
		name, accept string
		status       int // the server answers this instead of 101
		want         string
	}{
		{"the right accept", "", 0, ""},
		{"a wrong accept refused", "bm90IGl0", 0, "handshake is not a WebSocket's"},
		{"a refusal is the server's error", "", http.StatusForbidden, "403"},
		{"a 401 keeps its status", "", http.StatusUnauthorized, "not a Daytona v2 key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, wait := wsServer(t, tc.accept, func(net.Conn, *bufio.Reader) error { return nil })
			if tc.status != 0 {
				srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { apiErr(w, tc.status, "NO", "refused") }))
				t.Cleanup(srv.Close)
			}
			ws, err := dialWS(t.Context(), newWSTransport(), srv.URL+"/processes/p1/attach", "tok")
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				ws.close()
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err %v, want %q", err, tc.want)
			}
			if tc.status != 0 && statusOf(err) != tc.status {
				t.Errorf("status %d, want %d", statusOf(err), tc.status)
			}
			wait()
		})
	}
}

// The toolbox refuses an upgrade over HTTP/2: a TLS server that offers
// HTTP/2 is dialed over HTTP/1.1 all the same.
func TestWSForcesHTTP1(t *testing.T) {
	done := make(chan struct{})
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		if r.ProtoMajor != 1 {
			t.Errorf("dialed over %s", r.Proto)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		conn, _, err := wsUpgrade(w, r, "")
		if err != nil {
			t.Error(err)
			return
		}
		conn.Close()
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)
	tr := newWSTransport()
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	tr.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	ws, err := dialWS(t.Context(), tr, srv.URL+"/attach", "tok")
	if err != nil {
		t.Fatal(err)
	}
	ws.close()
	<-done
}

// A session: the client's frames reach the server masked; the server's
// frames of each length class are read; a fragmented message is joined
// across a ping, which is answered with a pong; the close frame ends the
// reads and is answered.
func TestWSSession(t *testing.T) {
	long, longer := bytes.Repeat([]byte("m"), 300), bytes.Repeat([]byte("L"), 70000)
	srv, wait := wsServer(t, "", func(conn net.Conn, br *bufio.Reader) error {
		op, p, err := srvRead(br)
		if err != nil {
			return err
		}
		if op != opBinary || string(p) != "typed" {
			return fmt.Errorf("client frame %#x %q, want a binary \"typed\"", op, p)
		}
		var out []byte
		for _, f := range [][]byte{
			srvFrame(true, opBinary, []byte("short")), srvFrame(true, opBinary, long), srvFrame(true, opBinary, longer),
			srvFrame(false, opText, []byte("ab")), srvFrame(true, opPing, []byte("p1")), srvFrame(true, opCont, []byte("cd")),
			srvFrame(true, opClose, []byte{0x03, 0xE8}),
		} {
			out = append(out, f...)
		}
		if _, err := conn.Write(out); err != nil {
			return err
		}
		for _, want := range []struct {
			op byte
			p  string
		}{{opPong, "p1"}, {opClose, "\x03\xe8"}} {
			op, p, err := srvRead(br)
			if err != nil {
				return err
			}
			if op != want.op || string(p) != want.p {
				return fmt.Errorf("client frame %#x %q, want %#x %q", op, p, want.op, want.p)
			}
		}
		return nil
	})
	ws, err := dialWS(t.Context(), newWSTransport(), srv.URL+"/attach", "tok")
	if err != nil {
		t.Fatal(err)
	}
	defer ws.close()
	if err := ws.writeBinary([]byte("typed")); err != nil {
		t.Fatal(err)
	}
	for _, want := range [][]byte{[]byte("short"), long, longer, []byte("abcd")} {
		got, err := ws.readMessage()
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("message of %d bytes, %v; want %d bytes", len(got), err, len(want))
		}
	}
	if _, err := ws.readMessage(); !errors.Is(err, errWSClosed) {
		t.Errorf("err %v, want the close", err)
	}
	wait()
}

// A server that ends the socket without a close frame, or breaks the
// protocol, is an error, never the close.
func TestWSFaults(t *testing.T) {
	huge := []byte{0x82, 127, 0, 0, 0, 0, 0x40, 0, 0, 0}
	for _, tc := range []struct {
		name  string
		sent  []byte
		msgs  int
		want  string
		isEOF bool
	}{
		{"dropped between frames", srvFrame(true, opBinary, []byte("x")), 1, "", true},
		{"dropped inside a frame", srvFrame(true, opBinary, []byte("abcdef"))[:4], 0, "", true},
		{"dropped inside a fragmented message", srvFrame(false, opBinary, []byte("ab")), 0, "", true},
		{"a frame over the cap", huge, 0, "over", false},
		{"a masked frame", []byte{0x82, 0x81, 1, 2, 3, 4, 5}, 0, "masked", false},
		{"reserved bits", []byte{0xC2, 0}, 0, "reserved", false},
		{"a continuation of nothing", srvFrame(true, opCont, []byte("x")), 0, "continuation", false},
		{"a long ping", srvFrame(true, opPing, bytes.Repeat([]byte("p"), 126)), 0, "control frame", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, wait := wsServer(t, "", func(conn net.Conn, _ *bufio.Reader) error {
				_, err := conn.Write(tc.sent)
				return err
			})
			ws, err := dialWS(t.Context(), newWSTransport(), srv.URL+"/attach", "tok")
			if err != nil {
				t.Fatal(err)
			}
			defer ws.close()
			n := 0
			for ; ; n++ {
				if _, err = ws.readMessage(); err != nil {
					break
				}
			}
			if n != tc.msgs || errors.Is(err, errWSClosed) {
				t.Errorf("%d messages then %v; want %d then a fault", n, err, tc.msgs)
			}
			if tc.isEOF != errors.Is(err, io.ErrUnexpectedEOF) || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err %v; want unexpected EOF %v, containing %q", err, tc.isEOF, tc.want)
			}
			wait()
		})
	}
}
