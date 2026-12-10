package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/actava-ai/lattice/internal/suggest"
)

// Usage errors that teach: a guessed subcommand or flag gets the closest
// valid one, and a misused subcommand gets its own usage lines and one
// example instead of the whole command's text.

// errUsage marks a subcommand called with the wrong arguments; its group
// turns it into a message with that subcommand's usage and an example.
var errUsage = errors.New("wrong arguments")

// usageWhy is errUsage with what was wrong.
func usageWhy(why string) error {
	return fmt.Errorf("%w: %s", errUsage, why)
}

// extraArg is the usage error for a word a command has no place for.
func extraArg(word string) error {
	return usageWhy(fmt.Sprintf("%q is one argument too many", word))
}

// oneID is the usage error of a campaign command that takes the campaign's
// id alone and got none or more.
func oneID(args []string) error {
	if len(args) == 0 {
		return usageWhy("the campaign id comes first")
	}
	return extraArg(args[1])
}

// quietFlags is a flag set whose parse errors print nothing of their own:
// the group's usage error says what was wrong instead.
func quietFlags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

// parseFlags parses args, which may hold only fs's flags, and says what
// was wrong as a usage error: a flag fs does not have, a flag without its
// value or with one it cannot read, or a word left over.
func parseFlags(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		return usageWhy(flagWhy(err.Error()))
	}
	if fs.NArg() > 0 {
		return extraArg(fs.Arg(0))
	}
	return nil
}

// The flag package's own words for a parse error, which name every flag
// with one dash.
var (
	flagUnknownRE = regexp.MustCompile(`^flag provided but not defined: -(\S+)$`)
	flagNoValueRE = regexp.MustCompile(`^flag needs an argument: -(\S+)$`)
	flagValueRE   = regexp.MustCompile(`^invalid (?:boolean )?value "(.*)" for flag -(\S+): `)
)

// flagWhy says a flag parse error's message in the words the usage lines use.
func flagWhy(msg string) string {
	dashed := func(name string) string {
		if len(name) == 1 {
			return "-" + name
		}
		return "--" + name
	}
	if m := flagUnknownRE.FindStringSubmatch(msg); m != nil {
		return "unknown flag " + dashed(m[1])
	}
	if m := flagNoValueRE.FindStringSubmatch(msg); m != nil {
		return dashed(m[1]) + " needs a value"
	}
	if m := flagValueRE.FindStringSubmatch(msg); m != nil {
		return fmt.Sprintf("%s does not take %q", dashed(m[2]), m[1])
	}
	return msg
}

// group is a command with subcommands that share one usage text.
type group struct {
	name     string
	usage    string
	subs     []string
	examples map[string]string // one example line per subcommand
}

func newGroup[F any](name, usage string, cmds map[string]F, examples map[string]string) group {
	return group{name: name, usage: usage, subs: slices.Sorted(maps.Keys(cmds)), examples: examples}
}

var (
	poolGroup     = newGroup("pool", poolUsage, poolCmds, poolExamples)
	campaignGroup = newGroup("campaign", campaignUsage, campaignCmds, campaignExamples)
	accountsGroup = newGroup("accounts", accountsUsage, accountsCmds, accountsExamples)
)

// helpAsked reports a help flag before any "--", or help as the subcommand.
func helpAsked(args []string) bool {
	if len(args) > 0 && args[0] == "help" {
		return true
	}
	for _, a := range args {
		switch a {
		case "--":
			return false
		case "-h", "-help", "--help":
			return true
		}
	}
	return false
}

// unknown is the error for args whose first word is no subcommand: the
// closest one and its example, not the whole usage. There is a first word:
// the group on its own is help (groupHelp).
func (g group) unknown(args []string) error {
	msg := fmt.Sprintf("unknown %s command %q", g.name, args[0])
	if s := suggest.Closest(args[0], g.subs); s != "" {
		msg += "; did you mean " + s + "?"
		if ex := g.examples[s]; ex != "" {
			msg += "\nexample: " + ex
		}
	}
	return errors.New(msg + "\nRun lattice " + g.name + " --help for its commands.")
}

// misuse turns errUsage from subcommand sub, run with args, into what was
// wrong, sub's usage lines and an example; any other error passes through.
func (g group) misuse(sub string, args []string, err error) error {
	if !errors.Is(err, errUsage) {
		return err
	}
	lines := g.lines(sub)
	var b strings.Builder
	if bad := badFlag(args, lines); bad != "" {
		fmt.Fprintf(&b, "%s %s: %s", g.name, sub, bad)
	} else {
		fmt.Fprintf(&b, "%s %s: %v", g.name, sub, err)
	}
	b.WriteString("\nusage:")
	for _, l := range lines {
		b.WriteString("\n" + l)
	}
	if ex := g.examples[sub]; ex != "" {
		b.WriteString("\nexample: " + ex)
	}
	fmt.Fprintf(&b, "\n(lattice %s --help lists every command)", g.name)
	return errors.New(b.String())
}

// lines are sub's entries in the usage text: each line that starts with
// it, and the more-indented lines that continue it.
func (g group) lines(sub string) []string {
	var out []string
	in := false
	for l := range strings.Lines(g.usage) {
		l = strings.TrimRight(l, "\n")
		switch {
		case strings.HasPrefix(l, "  "+sub+" ") || l == "  "+sub:
			in = true
		case in && strings.HasPrefix(l, "   "):
		default:
			in = false
			continue
		}
		out = append(out, l)
	}
	return out
}

var flagRE = regexp.MustCompile(`(?:^|[\s\[|(])(--?[a-z][a-z0-9-]*)`)

// flagsIn is every flag the usage lines name, by its name without dashes,
// to the flag as written.
func flagsIn(lines []string) map[string]string {
	out := map[string]string{}
	for _, l := range lines {
		for _, m := range flagRE.FindAllStringSubmatch(l, -1) {
			out[strings.TrimLeft(m[1], "-")] = m[1]
		}
	}
	return out
}

// valueFlagRE is a flag as a synopsis writes one that takes a value: the
// flag, then a placeholder in capitals, a number or a quoted word
// (`--id ID`, `--every 5s`, `--note "text"`), or a word and "..."
// (`--import mod ...`). Prose after a flag starts in lower case.
var valueFlagRE = regexp.MustCompile(`(?:^|[\s\[|(])--?([a-z][a-z0-9-]*) (?:[A-Z0-9"]|\S+ \.\.\.)`)

// valueFlags is the flags, by name without dashes, that the usage lines
// show taking a value.
func valueFlags(lines []string) map[string]bool {
	out := map[string]bool{}
	for _, l := range lines {
		for _, m := range valueFlagRE.FindAllStringSubmatch(l, -1) {
			out[m[1]] = true
		}
	}
	return out
}

// badFlag names the first flag in args, before any "--", that the usage
// lines do not, with the closest one they do; "" when they name them all.
// What is not a flag: the value after a flag that takes one (--prompt
// "- do x"), words with a space in them (a prompt, a note), and a negative
// number (scale's -10).
func badFlag(args, lines []string) string {
	known, valued := flagsIn(lines), valueFlags(lines)
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		name, _, set := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !strings.HasPrefix(a, "-") || name == "" || name[0] >= '0' && name[0] <= '9' || strings.ContainsAny(a, " \t\n") {
			continue
		}
		if known[name] != "" {
			if valued[name] && !set {
				i++ // its value, whatever that starts with
			}
			continue
		}
		msg := "unknown flag " + a
		if c := suggest.Closest(name, slices.Collect(maps.Keys(known))); c != "" {
			msg += "; did you mean " + known[c] + "?"
		}
		return msg
	}
	return ""
}

// flagMisuse is the usage error of a command without subcommands: the
// closest flag to one its usage does not name, else why, then the usage
// and an example.
func flagMisuse(cmd, usage, example, why string, args []string) error {
	if bad := badFlag(args, strings.Split(usage, "\n")); bad != "" {
		why = bad
	}
	return fmt.Errorf("%s: %s\n%s\nexample: %s", cmd, why, usage, example)
}

// commandNames is every top-level command, for a mistyped one.
func commandNames() []string {
	names := slices.Concat(slices.Collect(maps.Keys(statelessCmds)), slices.Collect(maps.Keys(extCmds)), slices.Collect(maps.Keys(latticeCmds)), []string{"help"})
	return slices.DeleteFunc(names, func(k string) bool { return strings.HasPrefix(k, "-") })
}

var poolExamples = map[string]string{
	"up":     "lattice pool up gpu",
	"spawn":  "lattice pool spawn gpu probe -n 4 --fake",
	"ls":     "lattice pool ls gpu --json",
	"watch":  "lattice pool watch gpu --every 10s",
	"view":   "lattice pool view gpu --once 120x40",
	"send":   `lattice pool send gpu probe-001 "check the logs"   (an agent from lattice pool ls gpu)`,
	"peek":   "lattice pool peek gpu probe-001   (an agent from lattice pool ls gpu)",
	"attach": "lattice pool attach gpu probe-001",
	"exec":   "lattice pool exec gpu probe-001 -- nvidia-smi   (an agent from lattice pool ls gpu)",
	"rm":     "lattice pool rm gpu probe-001 probe-002",
	"down":   "lattice pool down gpu",
	"put":    "lattice pool put gpu ./data.csv /lattice/data/data.csv",
	"get":    "lattice pool get gpu /lattice/runs/sweep/REPORT.md ./REPORT.md",
	"check":  "lattice pool check gpu --import torch --path /lattice/data --write /lattice/data",
}

var campaignExamples = map[string]string{
	"run":      "lattice campaign run sweep.toml --id sweep",
	"resume":   "lattice campaign resume sweep",
	"status":   "lattice campaign status sweep --json",
	"view":     "lattice campaign view sweep --once 120x40",
	"stop":     "lattice campaign stop sweep",
	"pause":    "lattice campaign pause sweep",
	"scale":    "lattice campaign scale sweep +10",
	"send":     `lattice campaign send sweep g1-005 "try per-head scaling instead"   (a unit id, as status lists it)`,
	"findings": "lattice campaign findings sweep --all",
	"dismiss":  `lattice campaign dismiss sweep g1-003/2 "fixed in the image"`,
	"restore":  "lattice campaign restore sweep g1-003/2",
	"ls":       "lattice campaign ls",
	"results":  "lattice campaign results sweep g1-005",
	"retry":    `lattice campaign retry sweep --hollow --note "write summary.md before you stop"`,
}

var accountsExamples = map[string]string{
	"add":    "lattice accounts add work --paste",
	"ls":     "lattice accounts ls",
	"test":   "lattice accounts test work",
	"unpark": "lattice accounts unpark work",
	"rm":     "lattice accounts rm work",
}
