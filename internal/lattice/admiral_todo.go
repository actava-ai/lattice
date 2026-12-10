package lattice

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/actava-ai/lattice/internal/supervisor"
	"github.com/actava-ai/lattice/internal/todo"
)

// AddItem records one of admiral's open items, for lattice_note
// open= and the `lattice note --open` CLI. Its context is ctx, else the one
// the agent's dir maps to, else the configured default. An open item that
// says the same (todo.Same) is returned instead of a new one. ok is false
// without a store.
func (f *Lattice) AddItem(admiral, kind, text, agent, ctx string) (it todo.Item, ok bool, err error) {
	dir := ""
	if ctx == "" {
		if ag, found := f.Store.Load().Agents[agent]; found {
			dir = WorkDir(ag)
		}
	}
	ok, err = TodoDo(func(c context.Context, st todo.Store) error {
		var err error
		if ctx == "" {
			ctx = st.Context(dir)
		}
		want := todo.Item{Admiral: admiral, Kind: kind, Ctx: ctx, Description: text, Sessions: f.sessions(admiral, agent)}
		open, err := st.Admiral(c, admiral)
		if err != nil {
			return fmt.Errorf("open items of %s: %w", admiral, err)
		}
		for _, o := range open {
			if todo.Same(o, want) {
				it = o // filing it again only made duplicates
				return nil
			}
		}
		it, err = st.Add(c, want)
		return err
	})
	return it, ok, err
}

// DoneItem completes the open item ref (lattice_note done=, `lattice note
// --done`) and logs a "done" note from admiral, with text as the outcome.
func (f *Lattice) DoneItem(admiral, agent, ref, text string) (todo.Item, error) {
	var it todo.Item
	ok, err := TodoDo(func(c context.Context, st todo.Store) error {
		var err error
		it, err = st.Done(c, ref, f.sessions(admiral, agent)...)
		return err
	})
	if err != nil {
		return it, err
	}
	if !ok {
		return it, errors.New("done= needs a todo store, which this build does not have")
	}
	line := "done " + it.Line()
	if t := strings.TrimSpace(text); t != "" {
		line += " -- " + t
	}
	return it, supervisor.AppendNoteBy(f.Home, admiral, agent, line)
}

// sessions are the contributors among names, deduplicated; a
// name that is neither an agent nor an admiral is left out.
func (f *Lattice) sessions(names ...string) []todo.Contributor {
	var cs []todo.Contributor
	agents := f.Store.Load().Agents
	for _, n := range names {
		if a, ok := agents[n]; ok {
			cs = todo.Contribute(cs, todo.Contributor{Name: a.Name, Profile: a.Profile, Session: a.SessionID})
			continue
		}
		if n != "" && supervisor.Exists(f.Home, n) {
			s, _ := supervisor.LoadOf(f.Home, n)
			cs = todo.Contribute(cs, todo.Contributor{Name: n, Profile: s.Profile, Session: s.SessionID})
		}
	}
	return cs
}
