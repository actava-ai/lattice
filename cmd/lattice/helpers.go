package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/supervisor"
	"github.com/actava-ai/lattice/internal/sysx"
	"github.com/actava-ai/lattice/internal/todo"
)

// cutFlag removes every name from args and reports whether it was there.
func cutFlag(args []string, name string) ([]string, bool) {
	out := slices.DeleteFunc(slices.Clone(args), func(a string) bool { return a == name })
	return out, len(out) != len(args)
}

// attachTmux replaces lattice with `tmux attach`-like args on the lattice socket.
func attachTmux(args ...string) error {
	tm, err := exec.LookPath("tmux")
	if err != nil {
		return err
	}
	env := []string{}
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "TMUX=") {
			env = append(env, e)
		}
	}
	return sysx.Exec(tm, append([]string{"tmux", "-L", lattice.Socket}, args...), env)
}

func cmdNote(f *lattice.Lattice, args []string) error {
	fs := cmdFlags("note")
	agent := fs.String("agent", "", "agent the note is about")
	adm := fs.String("admiral", supervisor.Main, "admiral the note is from")
	pin := fs.Bool("pin", false, "a standing rule: lattice_brief always shows it (unpin by deleting its line from ~/.lattice/pinned.log)")
	open := fs.String("open", "", "also an open item in the todo store: "+strings.Join(todo.AdmiralKinds, ", "))
	itemCtx := fs.String("ctx", "", "the open item's context (default: the agent's dir, else the configured one)")
	done := fs.String("done", "", "close the open item with this id; the text, if any, is the outcome")
	if err := fs.Parse(args); err != nil {
		return err
	}
	text := strings.Join(fs.Args(), " ")
	if *done != "" {
		it, err := f.DoneItem(*adm, *agent, *done, text)
		if err != nil {
			return fmt.Errorf("close %s: %w", *done, err)
		}
		fmt.Println("closed task [" + it.ID() + "] " + it.Description)
		return nil
	}
	if strings.TrimSpace(text) == "" {
		return errors.New(`usage: lattice note [--agent NAME] [--pin] [--open KIND [--ctx CTX]] "text" | lattice note --done ID ["outcome"]`)
	}
	if err := todo.CheckOpen(*open); err != nil {
		return err
	}
	add := supervisor.AppendNoteBy
	if *pin {
		add = supervisor.AppendPinnedBy
	}
	if err := add(f.Home, *adm, *agent, text); err != nil {
		return err
	}
	if *open == "" {
		confirm("", "Noted")
		return nil
	}
	if k, rest := todo.Kind(text); k != "" {
		text = rest
	}
	it, ok, err := f.AddItem(*adm, *open, text, *agent, *itemCtx)
	switch {
	case err != nil:
		return fmt.Errorf("noted, but not added to the todo store: %w", err)
	case !ok:
		fmt.Println("noted; no todo store in this build, so it is in the notes only")
	default:
		fmt.Printf("noted; open task [%s] (lattice note --done %s closes it)\n", it.ID(), it.ID())
	}
	return nil
}
