//go:build extexample

package lattice

import (
	"sync"
	"sync/atomic"
)

// The public example extension: it fills every
// seam of this package so public CI compiles and tests them. It stays inert
// for a *Lattice until a test turns it on with exampleOn, and keeps its state
// beside the Lattice, keyed by the pointer, as a real extension does.
type exampleState struct {
	wakes atomic.Int32
	badge map[string]string
}

var exampleStates sync.Map // *Lattice -> *exampleState

func exampleOn(f *Lattice) *exampleState {
	v, _ := exampleStates.LoadOrStore(f, &exampleState{})
	return v.(*exampleState)
}

func exampleOf(f *Lattice) *exampleState {
	if v, ok := exampleStates.Load(f); ok {
		return v.(*exampleState)
	}
	return nil
}

func init() {
	Register(Extension{
		Name: "example",
		Wake: func(f *Lattice) {
			if st := exampleOf(f); st != nil {
				st.wakes.Add(1)
			}
		},
		AdmiralBadge: func(f *Lattice) map[string]string {
			if st := exampleOf(f); st != nil {
				return st.badge
			}
			return nil
		},
	})
}
