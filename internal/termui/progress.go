package termui

import (
	"context"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

// A spinner is motion, so it is only for a one-shot command waiting in a
// terminal, as lattice setup's is; the grid and the dashboard stay still.

// running is set while a Progress draws: a nested one only runs its work.
var running atomic.Bool

// now is the clock Progress reads; tests pin it.
var now = time.Now

const (
	spinDelay = 300 * time.Millisecond // a wait shorter than this shows no spinner
	spinTick  = 100 * time.Millisecond
	stopHint  = 15 * time.Second // after this the line says Ctrl-C stops
)

// Task names a wait: Doing while it runs, Done once it ended well. fn may
// change Done, when how it ended changes the word.
type Task struct{ Doing, Done string }

// Progress runs fn while w shows that it is running: on a terminal, after
// spinDelay, `◐ Starting pool demo  3s` redrawn in place, ending as
// `✓ Started pool demo  4.2s` or `✗ Starting pool demo failed  12s`; not
// on a terminal it prints nothing, so a script or an agent reading the
// output gets no extra lines. fn's error
// is returned, for the caller to say. A Progress inside another only runs
// fn.
func Progress(ctx context.Context, w io.Writer, t *Task, fn func(context.Context) error) error {
	if !running.CompareAndSwap(false, true) {
		return fn(ctx)
	}
	defer running.Store(false)
	o := New(w)
	start := now()
	doing := t.Doing
	if !o.Live { // the command's own output and error say what happened
		return fn(ctx)
	}
	stop := o.spin(w, doing, start)
	defer stop() // a panic in fn still stops the spinner; stop is safe twice
	err := fn(ctx)
	stop()
	took := ""
	if d := now().Sub(start); d >= time.Second {
		took = "  " + o.Dim(endTime(d))
	}
	if err != nil {
		fmt.Fprintln(w, o.LevelGlyph(Fail)+" "+doing+" failed"+took)
	} else {
		fmt.Fprintln(w, o.LevelGlyph(OK)+" "+t.Done+took)
	}
	return err
}

// spin draws the spinner line until the returned stop is called, which
// clears it.
func (o *Out) spin(w io.Writer, doing string, start time.Time) (stop func()) {
	quit, finished := make(chan struct{}), make(chan struct{})
	var drawn atomic.Bool
	go func() {
		defer close(finished)
		select {
		case <-quit:
			return
		case <-time.After(spinDelay):
		}
		t := time.NewTicker(spinTick)
		defer t.Stop()
		for i := 0; ; i++ {
			fmt.Fprint(w, "\r\x1b[K"+o.spinLine(i, doing, now().Sub(start)))
			drawn.Store(true)
			select {
			case <-quit:
				return
			case <-t.C:
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(quit)
			<-finished
			if drawn.Load() {
				fmt.Fprint(w, "\r\x1b[K")
			}
		})
	}
}

// spinLine is one frame: the spinner, what runs, whole seconds from 1 s,
// and after stopHint how to stop it.
func (o *Out) spinLine(i int, doing string, el time.Duration) string {
	frames := []string{"◒", "◐", "◓", "◑"}
	if o.ASCII {
		frames = []string{"|", "/", "-", `\`}
	}
	line := o.OK(frames[i%len(frames)]) + " " + doing
	if el >= time.Second {
		line += "  " + o.Dim(spanOf(el))
	}
	if el >= stopHint {
		line += o.Dim(o.Sep() + "Ctrl-C stops")
	}
	return line
}

// spanOf is a running time: 3s, 1m05s.
func spanOf(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d/time.Second))
	}
	return fmt.Sprintf("%dm%02ds", int(d/time.Minute), int(d%time.Minute/time.Second))
}

// endTime is how long a finished wait took: one decimal under 10 s, whole
// seconds under a minute, then 1m05s.
func endTime(d time.Duration) string {
	if d < 10*time.Second {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return spanOf(d)
}
