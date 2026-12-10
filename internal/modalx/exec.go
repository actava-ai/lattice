package modalx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	modal "github.com/modal-labs/modal-client/go"

	"github.com/actava-ai/lattice/internal/pool"
)

// run runs argv in sb, streaming o.Stdin in and stdout and stderr out, and
// returns the exit code once the command and both streams are done.
func run(ctx context.Context, sb *modal.Sandbox, argv []string, o pool.ExecOpts) (int, error) {
	stdin, stdout, stderr := o.Stdin, o.Stdout, o.Stderr
	proc, err := sb.Exec(ctx, argv, &modal.SandboxExecParams{PTY: o.PTY})
	if err != nil {
		return -1, fmt.Errorf("modal: exec %s: %w", argv[0], err)
	}
	if stdin != nil {
		go func() {
			_, _ = io.Copy(proc.Stdin, stdin) // the command may exit before reading all of it
			_ = proc.Stdin.Close()            // nothing to do about a close after the command ended
		}()
	} else {
		_ = proc.Stdin.Close() // nothing to send; a close after exit is harmless
	}
	var wg sync.WaitGroup
	for _, pair := range []struct {
		w io.Writer
		r io.Reader
	}{{stdout, proc.Stdout}, {stderr, proc.Stderr}} {
		w := pair.w
		if w == nil {
			w = io.Discard
		}
		wg.Go(func() { _, _ = io.Copy(w, pair.r) }) // a broken stream ends with the command; Wait reports it
	}
	code, err := proc.Wait(ctx, nil)
	wg.Wait()
	if err != nil && !errors.Is(err, io.EOF) {
		return -1, fmt.Errorf("modal: wait for %s: %w", argv[0], err)
	}
	return code, nil
}
