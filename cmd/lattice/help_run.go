package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/actava-ai/lattice/internal/suggest"
)

// flagNote is what the last flag set made with cmdFlags met that stopped
// its parse: a request for help, or a flag it could not read.
type flagNote struct {
	fs  *flag.FlagSet
	msg string // the flag package's message; "" for help
}

// lastFlags is set when a cmdFlags flag set stops on -h, --help or a bad
// flag; run turns it into the command's help or a one-line hint.
var lastFlags *flagNote

// cmdFlags is the flag set every command parses its flags with. It prints
// nothing itself: help and a bad flag are left to run, which prints them
// one way for every command.
func cmdFlags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	var buf bytes.Buffer
	fs.SetOutput(&buf)
	fs.Usage = func() {
		// The flag package writes a bad flag's message before it calls
		// Usage, and nothing for -h or --help.
		lastFlags = &flagNote{fs: fs, msg: strings.TrimSpace(buf.String())}
		buf.Reset()
	}
	return fs
}

// isHelpFlag is -h, -help or --help.
func isHelpFlag(a string) bool { return a == "-h" || a == "-help" || a == "--help" }

// helpFirst reports -h or --help where the flag parser would read a flag:
// before the first word that is not a flag and before "--". After those it
// is the command's own text (lattice send docs --help sends "--help").
func helpFirst(args []string) bool {
	for _, a := range args {
		switch {
		case a == "--" || !strings.HasPrefix(a, "-"):
			return false
		case isHelpFlag(a):
			return true
		}
	}
	return false
}

// docFor is the help of command name; kill is close's hidden alias.
func docFor(name string) (cmdDoc, bool) {
	if name == "kill" {
		name = "close"
	}
	i := slices.IndexFunc(cmdDocs, func(d cmdDoc) bool { return d.name == name })
	if i < 0 {
		return cmdDoc{}, false
	}
	return cmdDocs[i], true
}

// cmdHelp is lattice help [--all | <command>].
func cmdHelp(args []string) error {
	p := newHelpPrinter(os.Stdout)
	switch {
	case len(args) == 0 || isHelpFlag(args[0]):
		writeTopHelp(p, false)
	case args[0] == "--all" || args[0] == "-a":
		writeTopHelp(p, true)
	case groupHelp(os.Stdout, args[0], append(slices.Clone(args[1:]), "--help")):
	default:
		return showCmdHelp(args[0])
	}
	return nil
}

// showCmdHelp prints command name's help. A command that parses its flags
// first is asked for its help, so the flags listed are the ones it reads.
func showCmdHelp(name string) error {
	d, ok := docFor(name)
	if !ok && extCmds[name] != nil {
		d, ok = cmdDoc{name: name, usage: []string{name + " ..."}}, true // an extension that registered no help
	}
	if !ok {
		return unknownCommand(name)
	}
	var fs *flag.FlagSet
	if d.flags {
		lastFlags = nil
		probeFlags(name)
		if n := lastFlags; n != nil && n.msg == "" {
			fs = n.fs
		}
		lastFlags = nil
	}
	writeCmdHelp(newHelpPrinter(os.Stdout), d, fs)
	return nil
}

// probeFlags runs command name with --help alone. Its flag set stops at
// once and leaves itself in lastFlags; nothing else of the command runs.
func probeFlags(name string) {
	args := []string{"--help"}
	if h := statelessCmds[name]; h != nil {
		_ = h(args) // the flag set's ErrHelp; lastFlags holds what help needs
		return
	}
	if h := latticeCmds[name]; h != nil {
		f, err := openLattice()
		if err != nil {
			return // help without flags beats no help
		}
		_ = h(f, args) // as above
	}
}

// flagOutcome turns a command's error from a stopped flag parse into its
// help (-h, --help after a flag's value) or a hint naming the bad flag,
// the closest good one, the usage line and where the help is.
func flagOutcome(name string, err error) error {
	n := lastFlags
	lastFlags = nil
	if n == nil || err == nil {
		return err
	}
	d, _ := docFor(name)
	if n.msg == "" {
		writeCmdHelp(newHelpPrinter(os.Stdout), d, n.fs)
		return nil
	}
	hint := badFlagHint(name, d, n)
	if _, ok := errors.AsType[exitCode](err); ok {
		fmt.Fprintln(os.Stderr, "lattice: "+hint)
		return err
	}
	return errors.New(hint)
}

func badFlagHint(name string, d cmdDoc, n *flagNote) string {
	why := flagWhy(n.msg)
	if m := flagUnknownRE.FindStringSubmatch(n.msg); m != nil {
		var names []string
		n.fs.VisitAll(func(fl *flag.Flag) { names = append(names, fl.Name) })
		if c := suggest.Closest(m[1], names); c != "" {
			why += ". Did you mean " + dashed(c) + "?"
		}
	}
	var b strings.Builder
	b.WriteString(name + ": " + why)
	if len(d.usage) > 0 {
		b.WriteString("\nUsage: lattice " + d.usage[0])
	}
	b.WriteString("\nRun lattice " + name + " --help for its flags.")
	return b.String()
}

func dashed(name string) string {
	if len(name) == 1 {
		return "-" + name
	}
	return "--" + name
}

// unknownCommand is the error for a command lattice does not have: the
// closest one and where the list is, never the list itself.
func unknownCommand(name string) error {
	msg := fmt.Sprintf("unknown command %q", name)
	if c := suggest.Closest(name, commandNames()); c != "" {
		msg += ". Did you mean " + c + "?"
	}
	return hintError{msg, seeHelp}
}

// errNoCommand is plain lattice where no one can open the grid: a script
// or a pipe.
var errNoCommand = hintError{"no command given (plain lattice opens the grid in a terminal)", seeHelp}

// hintError is what went wrong, then on its own line the command that
// helps.
type hintError struct{ what, hint string }

func (e hintError) Error() string { return e.what + "\n" + e.hint }

// seeHelp ends a hint: where the commands are listed.
const seeHelp = "Run lattice --help for the commands."

// groupHelp prints the help of a group with a usage text of its own when
// its args ask for it, as lattice pool --help, lattice campaign run -h or
// lattice help pool do, and reports whether it did. A group does nothing
// on its own, so lattice campaign alone asks for it too.
func groupHelp(out io.Writer, cmd string, rest []string) bool {
	g, ok := groups[cmd]
	if !ok || len(rest) > 0 && !helpAsked(rest) {
		return false
	}
	d, _ := docFor(cmd)
	p := newHelpPrinter(out)
	if len(rest) > 0 && slices.Contains(g.subs, rest[0]) {
		writeSubHelp(p, d, rest[0], g.examples[rest[0]])
		return true
	}
	writeCmdHelp(p, d, nil)
	return true
}

// groups are the commands whose subcommands share one usage text.
var groups = map[string]group{
	"pool":     poolGroup,
	"campaign": campaignGroup,
	"accounts": accountsGroup,
}
