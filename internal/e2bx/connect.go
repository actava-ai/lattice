package e2bx

// The Connect protocol's streaming framing, with the JSON codec, as envd's
// process service speaks it: each message is an envelope, one flag byte,
// a 4-byte big-endian length, then that many bytes of JSON. The stream's
// last envelope has flag 0x02 and carries {} or {"error": {...}}.

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// Envelope flags.
const (
	flagCompressed = 0x01
	flagEndStream  = 0x02
)

// maxEnvelope bounds one message: envd sends output in small chunks.
const maxEnvelope = 16 << 20

// envelope is msg framed as one Connect message.
func envelope(msg any) ([]byte, error) {
	data, err := json.Marshal(msg)
	if err != nil {
		return nil, fmt.Errorf("encode a connect message: %w", err)
	}
	out := make([]byte, 5, 5+len(data))
	binary.BigEndian.PutUint32(out[1:], uint32(len(data))) //nolint:gosec // a request is far below 4 GiB
	return append(out, data...), nil
}

// connectError is the error a Connect call ended with: {code, message}.
type connectError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *connectError) Error() string {
	if e.Message == "" {
		return "envd: " + e.Code
	}
	return "envd: " + e.Code + ": " + e.Message
}

// errStreamEnd is a stream that ended, with its end envelope, cleanly.
var errStreamEnd = errors.New("end of stream")

// readEnvelope reads one message into msg. The end-of-stream envelope is
// errStreamEnd, or the error it carries.
func readEnvelope(r io.Reader, msg any) error {
	var hdr [5]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		if errors.Is(err, io.EOF) {
			return io.ErrUnexpectedEOF // a stream ends with its end envelope
		}
		return fmt.Errorf("read a connect message: %w", err)
	}
	n := binary.BigEndian.Uint32(hdr[1:])
	if n > maxEnvelope {
		return fmt.Errorf("read a connect message: %d bytes, more than %d", n, maxEnvelope)
	}
	if hdr[0]&flagCompressed != 0 {
		return errors.New("read a connect message: compressed, and none was asked for")
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(r, data); err != nil {
		return fmt.Errorf("read a connect message: %w", err)
	}
	if hdr[0]&flagEndStream != 0 {
		var end struct {
			Error *connectError `json:"error"`
		}
		if len(data) > 0 {
			if err := json.Unmarshal(data, &end); err != nil {
				return fmt.Errorf("read the end of a connect stream: %w", err)
			}
		}
		if end.Error != nil {
			return end.Error
		}
		return errStreamEnd
	}
	if err := json.Unmarshal(data, msg); err != nil {
		return fmt.Errorf("decode a connect message: %w", err)
	}
	return nil
}
