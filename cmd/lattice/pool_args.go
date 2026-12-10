package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// What a pool command may be given is checked here, on the words alone,
// before the pool is opened: a wrong call is told at once, with nothing
// started on Modal for it.

// poolArgs checks the shape of a command's arguments, the pool's name
// first, before any Modal call.
func poolArgs(sub string, args []string) error {
	switch {
	case len(args) == 0 || strings.HasPrefix(args[0], "-"):
		return usageWhy("the pool's name comes first")
	case needsHub[sub] && len(args) < 2:
		return usageWhy("name the agent after the pool")
	case needsHub[sub] && strings.TrimSpace(args[1]) == "":
		// A script's lookup that found nothing.
		return usageWhy("the agent's name is empty")
	case sub == "exec" && (len(args) < 4 || args[2] != "--"):
		return usageWhy(`put "--" between the agent and the command`)
	case len(flagsIn(poolGroup.lines(sub))) > 0 && badFlag(args, poolGroup.lines(sub)) != "":
		return errUsage // misuse names the flag
	}
	if shape := poolShape[sub]; shape != nil {
		return shape(args[1:])
	}
	return nil
}

// poolShape checks a command's words after the pool's name. exec and rm
// take any words after their agent.
var poolShape = map[string]func(args []string) error{
	"up":     noWords,
	"down":   noWords,
	"spawn":  func(args []string) error { _, err := spawnArgs(args); return err },
	"ls":     func(args []string) error { _, _, err := lsArgs(args); return err },
	"watch":  func(args []string) error { _, err := watchArgs(args); return err },
	"view":   func(args []string) error { _, _, _, err := poolViewArgs(args); return err },
	"check":  func(args []string) error { _, err := checkArgs(args); return err },
	"send":   sendShape,
	"peek":   oneAgent,
	"attach": oneAgent,
	"put": func(args []string) error {
		return copyShape(args, 1, "give the local file, then where on the volume it goes")
	},
	"get": func(args []string) error {
		return copyShape(args, 0, "give the volume path, then where to save it here")
	},
}

// noWords refuses any word after the pool's name.
func noWords(args []string) error {
	if len(args) > 0 {
		return extraArg(args[0])
	}
	return nil
}

// oneAgent refuses a word after the agent.
func oneAgent(args []string) error {
	if len(args) > 1 {
		return extraArg(args[1])
	}
	return nil
}

// sendShape wants text after the agent.
func sendShape(args []string) error {
	if len(args) < 2 {
		return usageWhy("give the text to send after the agent")
	}
	return nil
}

// copyShape wants two paths, the one at index vol under the shared
// volume's root; missing says what to give when there are fewer.
func copyShape(args []string, vol int, missing string) error {
	switch {
	case len(args) < 2:
		return usageWhy(missing)
	case len(args) > 2:
		return extraArg(args[2])
	case !strings.HasPrefix(args[vol], pool.Root+"/"):
		return usageWhy(fmt.Sprintf("the volume path starts with %s/, which %q does not", pool.Root, args[vol]))
	}
	return nil
}

// spawnOpts is what `lattice pool spawn <pool>` was given.
type spawnOpts struct {
	name        string
	n           int
	fake        bool
	cmd, prompt string
}

func spawnArgs(args []string) (spawnOpts, error) {
	var o spawnOpts
	fs := quietFlags("pool spawn")
	fs.IntVar(&o.n, "n", 1, "how many agents")
	fs.BoolVar(&o.fake, "fake", false, "run lattice's fake agent (no tokens)")
	fs.StringVar(&o.cmd, "cmd", "", "run this shell line instead of the pool's profile")
	fs.StringVar(&o.prompt, "prompt", "", "first prompt, typed once the agent's screen settles")
	rest := args
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		o.name, rest = rest[0], rest[1:]
	}
	switch err := parseFlags(fs, rest); {
	case o.name == "":
		return o, usageWhy("name the agents after the pool")
	case err != nil:
		return o, err
	case !pool.ValidName(o.name):
		return o, usageWhy(fmt.Sprintf("the agents' name %q: want lowercase letters, digits and -, starting with a letter", o.name))
	case o.n < 1:
		return o, usageWhy("-n is how many agents to start, 1 or more")
	}
	return o, nil
}

func lsArgs(args []string) (asJSON, all bool, err error) {
	fs := quietFlags("pool ls")
	fs.BoolVar(&asJSON, "json", false, "print JSON")
	fs.BoolVar(&all, "all", false, "list every agent, not the first 40")
	err = parseFlags(fs, args) // first: it sets what is returned
	return asJSON, all, err
}

func watchArgs(args []string) (time.Duration, error) {
	fs := quietFlags("pool watch")
	every := fs.Duration("every", 5*time.Second, "time between polls")
	err := parseFlags(fs, args) // first: it sets what is returned
	return *every, err
}

// poolViewArgs reads view's flags; no word may be left over.
func poolViewArgs(args []string) (w, h int, once bool, err error) {
	rest, w, h, once, err := viewFlags(args)
	if err == nil && len(rest) > 0 {
		err = extraArg(rest[0])
	}
	return w, h, once, err
}
