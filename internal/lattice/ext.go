package lattice

import (
	"context"
	"errors"
	"strings"

	"github.com/actava-ai/lattice/internal/todo"
	"github.com/actava-ai/lattice/internal/waits"
)

// Extension is what a feature compiled in with a build tag adds to this
// package. It calls Register from its own
// init(); a default build registers nothing.
type Extension struct {
	Name string
	// Wake runs at the end of DeliverWake.
	Wake func(f *Lattice)
	// AdmiralBadge is extra border text per admiral name (pane option
	// @lattice_admiral_ext); a missing name shows nothing.
	AdmiralBadge func(f *Lattice) map[string]string
	// Todo opens the store for admiral open items and agent queues;
	// the first extension that sets it is used.
	Todo func() (todo.Store, error)
	// Waits adds items to the "waits on you" list, e.g. open
	// threads with their next step.
	Waits func(f *Lattice) []waits.Item
	// ThreadAction applies resume, pause or letgo (with a one-line reason)
	// to the thread id from the w view; the first extension that
	// sets it is used.
	ThreadAction func(f *Lattice, id, action, reason string) error
}

var exts []Extension

// Register adds an extension. Call it from init(); every registered
// extension's hooks run, in registration order.
func Register(e Extension) {
	if e.Name == "" {
		panic("lattice.Register: extension has no name")
	}
	for _, x := range exts {
		if x.Name == e.Name {
			panic("lattice.Register: extension " + e.Name + " registered twice")
		}
	}
	exts = append(exts, e)
}

func extWake(f *Lattice) {
	for _, e := range exts {
		if e.Wake != nil {
			e.Wake(f)
		}
	}
}

// extAdmiralBadge joins every extension's badge for an admiral with a space.
func extAdmiralBadge(f *Lattice) map[string]string {
	var out map[string]string
	for _, e := range exts {
		if e.AdmiralBadge == nil {
			continue
		}
		for a, s := range e.AdmiralBadge(f) {
			if s == "" {
				continue
			}
			if out == nil {
				out = map[string]string{}
			}
			out[a] = strings.TrimSpace(out[a] + " " + s)
		}
	}
	return out
}

// TodoDo runs fn on the registered todo store; without one it is
// ok false with no error.
func TodoDo(fn func(ctx context.Context, s todo.Store) error) (ok bool, err error) {
	for _, e := range exts {
		if e.Todo != nil {
			return todo.Do(e.Todo, fn)
		}
	}
	return false, nil
}

// Thread actions the w view sends to Extension.ThreadAction.
const (
	ThreadResume = "resume"
	ThreadPause  = "pause"
	ThreadLetGo  = "letgo"
)

// ErrNoThreads is ThreadAction in a build with no threads extension.
var ErrNoThreads = errors.New("thread actions need a threads extension, which this build does not have")

// ThreadAction runs the registered extension's thread action.
func (f *Lattice) ThreadAction(id, action, reason string) error {
	for _, e := range exts {
		if e.ThreadAction != nil {
			return e.ThreadAction(f, id, action, reason)
		}
	}
	return ErrNoThreads
}
