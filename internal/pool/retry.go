package pool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"syscall"
	"time"
)

// Reading a file the laptop replaces whole: on a volume that
// cannot rename, a read that meets the file mid-replace fails with ESTALE
// or gets a torn copy that does not parse (about 9% of such reads on a
// Daytona bucket). Tried again a moment later it reads whole.

// readTries and readWait are how often, and how far apart, ReadRetry tries.
var (
	readTries = 5
	readWait  = 200 * time.Millisecond
)

// ReadRetry runs read until it succeeds, fails for another reason, or has
// been tried readTries times, or ctx ends.
func ReadRetry(ctx context.Context, read func() error) error {
	var err error
	for i := range readTries {
		if err = read(); err == nil || !Torn(err) {
			return err
		}
		if i == readTries-1 {
			break
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("read retry: %w", ctx.Err())
		case <-time.After(readWait):
		}
	}
	return err
}

// Torn says whether err is a read that met a file being replaced: ESTALE,
// or JSON cut short or garbled.
func Torn(err error) bool {
	_, syn := errors.AsType[*json.SyntaxError](err)
	return syn || errors.Is(err, syscall.ESTALE) || errors.Is(err, io.ErrUnexpectedEOF)
}
