package e2bx

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"testing"
)

// frame is one raw envelope.
func frame(flag byte, body string) []byte {
	hdr := make([]byte, 5)
	hdr[0] = flag
	binary.BigEndian.PutUint32(hdr[1:], uint32(len(body)))
	return append(hdr, body...)
}

// An envelope is a flag byte, a big-endian length and the JSON; reading
// one back gives the message.
func TestEnvelopeRoundTrip(t *testing.T) {
	b, err := envelope(map[string]any{"process": map[string]any{"cmd": "ls"}})
	if err != nil {
		t.Fatal(err)
	}
	if b[0] != 0 || int(binary.BigEndian.Uint32(b[1:5])) != len(b)-5 {
		t.Fatalf("header % x for %d bytes", b[:5], len(b))
	}
	var got struct {
		Process struct {
			Cmd string `json:"cmd"`
		} `json:"process"`
	}
	if err := readEnvelope(bytes.NewReader(b), &got); err != nil || got.Process.Cmd != "ls" {
		t.Fatalf("read back %+v, %v", got, err)
	}
}

// The stream's end: clean, with an error, cut short, compressed, or too
// big to take.
func TestReadEnvelopeEnd(t *testing.T) {
	for _, tc := range []struct {
		name   string
		in     []byte
		is     error
		errHas string
	}{
		{"clean end", frame(flagEndStream, `{}`), errStreamEnd, ""},
		{"empty end", frame(flagEndStream, ``), errStreamEnd, ""},
		{"end with an error", frame(flagEndStream, `{"error":{"code":"deadline_exceeded","message":"process timed out"}}`), nil, "envd: deadline_exceeded: process timed out"},
		{"no end at all", nil, io.ErrUnexpectedEOF, ""},
		{"cut mid-message", frame(0, `{"event":{}}`)[:8], nil, "read a connect message"},
		{"compressed", frame(flagCompressed, `xx`), nil, "compressed"},
		{"too big", []byte{0, 0xff, 0xff, 0xff, 0xff}, nil, "more than"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var v map[string]any
			err := readEnvelope(bytes.NewReader(tc.in), &v)
			if tc.is != nil && !errors.Is(err, tc.is) {
				t.Fatalf("err %v, want %v", err, tc.is)
			}
			if tc.errHas != "" && (err == nil || !strings.Contains(err.Error(), tc.errHas)) {
				t.Fatalf("err %v, want one with %q", err, tc.errHas)
			}
			if tc.name == "end with an error" {
				if _, ok := errors.AsType[*connectError](err); !ok {
					t.Errorf("err %T, want a *connectError", err)
				}
			}
		})
	}
}

// Output arrives as base64 in protojson; it decodes to the bytes sent.
func TestProcEventData(t *testing.T) {
	var ev procEvent
	in := frame(0, `{"event":{"data":{"stdout":"aGVsbG8K"}}}`)
	if err := readEnvelope(bytes.NewReader(in), &ev); err != nil || ev.Event.Data == nil || string(ev.Event.Data.Stdout) != "hello\n" {
		t.Fatalf("event %+v, %v", ev, err)
	}
}
