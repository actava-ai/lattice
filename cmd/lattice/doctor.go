package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/board"
	"github.com/actava-ai/lattice/internal/companion"
	"github.com/actava-ai/lattice/internal/conf"
	"github.com/actava-ai/lattice/internal/graph"
	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/logo"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/park"
	"github.com/actava-ai/lattice/internal/prefs"
	"github.com/actava-ai/lattice/internal/proc"
	"github.com/actava-ai/lattice/internal/setup"
	"github.com/actava-ai/lattice/internal/summary"
	"github.com/actava-ai/lattice/internal/tools"
	"github.com/actava-ai/lattice/internal/watch"
)

// minTmux is the oldest tmux lattice runs on: display-popup -b/-T (the
// changes, keys and peek popups) came in tmux 3.3.
var minTmux = [2]int{3, 3}

const (
	levelOK   = "ok"
	levelWarn = "warn"
	levelFail = "fail"
	levelInfo = "info"
)

type doctorCheck struct {
	Name   string `json:"name"`
	Level  string `json:"level"`
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

// doctorEnv is what lattice doctor reads from the machine, so tests can replace it.
type doctorEnv struct {
	home, userHome, exe string
	getenv              func(string) string
	tmuxVersion         func() (string, error)
	look                func(cmd string) error                // nil: as spawn looks (lattice.CheckCommand)
	orphans             func() ([]lattice.Orphan, error)      // nil: not checked
	companions          func(*prefs.Prefs) []companion.Status // nil: not checked
}

func cmdDoctor(args []string) error {
	fs := cmdFlags("doctor")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return errors.New("usage: lattice doctor [--json]")
	}
	env := machineEnv()
	env.orphans = func() ([]lattice.Orphan, error) {
		f, err := lattice.Open()
		if err != nil {
			return nil, err
		}
		return f.Orphans()
	}
	env.companions = companionStatuses
	return writeDoctor(os.Stdout, doctor(env), *asJSON)
}

// machineEnv is this machine as lattice doctor and lattice setup read it.
func machineEnv() doctorEnv {
	userHome, _ := os.UserHomeDir()
	exe, _ := os.Executable()
	return doctorEnv{home: logx.Home(), userHome: userHome, exe: exe, getenv: os.Getenv, tmuxVersion: tmuxVersion}
}

// tmuxVersion runs `tmux -V`, which prints the version without starting a server.
func tmuxVersion() (string, error) {
	if _, err := exec.LookPath("tmux"); err != nil {
		return "", err
	}
	out, err := exec.Command("tmux", "-V").Output()
	return strings.TrimSpace(string(out)), err
}

func doctor(env doctorEnv) []doctorCheck {
	cs := []doctorCheck{checkTmux(env.tmuxVersion), checkLocale(env.getenv), checkLocalBin(env), checkBoard(env), checkWatcher(env.home, time.Now())}
	if env.orphans != nil {
		cs = append(cs, checkOrphans(env.orphans))
	}
	pr, c := checkConfig(env)
	cs = append(cs, c)
	userTools, profiles, c := checkTools(env, pr)
	cs = append(cs, c)
	if profiles == nil {
		cs = append(cs, doctorCheck{Name: "profiles", Level: levelWarn, Detail: "not checked: tools.toml does not load"})
	} else {
		cs = append(cs, checkProfiles(env, pr, userTools, profiles)...)
	}
	if env.companions != nil {
		cs = append(cs, checkCompanions(env.companions(pr))...)
	}
	if c, ok := checkCodex(env); ok {
		cs = append(cs, c)
	}
	if c, ok := checkPools(env, pr); ok {
		cs = append(cs, c)
	}
	if c, ok := checkDesktop(env.userHome, env.getenv); ok && env.userHome != "" {
		cs = append(cs, c)
	}
	now := time.Now()
	if c, ok := checkGraphs(graph.List(env.home), graph.Reads(env.home, now.Add(-graphReadsWindow)), env.userHome, now); ok {
		cs = append(cs, c)
	}
	if c, ok := checkRules(env.home); ok {
		cs = append(cs, c)
	}
	look := env.look
	if look == nil {
		look = func(cmd string) error { _, err := exec.LookPath(cmd); return err }
	}
	if c, ok := checkRTK(env.userHome, look); ok {
		cs = append(cs, c)
	}
	return cs
}

// companionStatuses checks every companion CLI as lattice would run it: the
// summary one is the [summary] command the config names (nil pr: defaults).
func companionStatuses(pr *prefs.Prefs) []companion.Status {
	var out []companion.Status
	for _, s := range companion.Registered() {
		if s.Name == summary.CLISpec.Name {
			s = summary.SpecFor(pr.Summary().Command)
		}
		out = append(out, companion.Check(s))
	}
	return out
}

// checkCompanions is the "optional tools" block: one line per
// companion CLI, ok or info, never a failure. A missing one names the
// feature that is off and how to get it; lattice never installs it.
func checkCompanions(sts []companion.Status) []doctorCheck {
	var cs []doctorCheck
	for _, st := range sts {
		c := doctorCheck{Name: "optional: " + st.Spec.Name, Level: levelOK}
		var e *companion.Error
		switch {
		case st.Err == nil:
			c.Detail = st.Path
			if st.Version != "" {
				c.Detail += " " + st.Version
			}
			if st.Source != "PATH" {
				c.Detail += " (from " + st.Source + ")"
			}
		case errors.As(st.Err, &e) && errors.Is(e.Err, companion.ErrOff):
			c.Level, c.Detail = levelInfo, "off by "+st.Source+": "+st.Spec.Feature+" is off"
		default:
			c.Level, c.Detail = levelInfo, st.Err.Error()+": "+st.Spec.Feature+" is off"
			if isCommand(st.Spec.Hint) {
				c.Fix = st.Spec.Hint
			} else if st.Spec.Hint != "" {
				c.Detail += "; " + st.Spec.Hint
			}
		}
		cs = append(cs, c)
	}
	return cs
}

// graphReadsWindow is how far back doctor counts graph reads.
const graphReadsWindow = 7 * 24 * time.Hour

// checkGraphs lists the code graphs lattice keeps with their
// age, and the graph reads of the last week by use; ok is false
// when there are none.
func checkGraphs(sts []graph.Stamp, reads map[string]int, userHome string, now time.Time) (doctorCheck, bool) {
	if len(sts) == 0 {
		return doctorCheck{}, false
	}
	var parts []string
	for _, st := range sts {
		root := st.Root
		if userHome != "" {
			if rel, ok := strings.CutPrefix(root, userHome+"/"); ok {
				root = "~/" + rel
			}
		}
		parts = append(parts, fmt.Sprintf("%s %s old", root, now.Sub(st.BuiltAt).Round(time.Minute)))
	}
	sort.Strings(parts)
	detail := strings.Join(parts, ", ")
	uses, total := make([]string, 0, len(reads)), 0
	for u, n := range reads {
		uses = append(uses, fmt.Sprintf("%s %d", u, n))
		total += n
	}
	sort.Strings(uses)
	detail += fmt.Sprintf("; %d reads in 7 days", total)
	if total > 0 {
		detail += " (" + strings.Join(uses, ", ") + ")"
	}
	return doctorCheck{Name: "code graphs", Level: levelInfo, Detail: detail}, true
}

var tmuxVersionRe = regexp.MustCompile(`^tmux (?:next-)?(\d+)\.(\d+)`)

func checkTmux(version func() (string, error)) doctorCheck {
	need := fmt.Sprintf("%d.%d", minTmux[0], minTmux[1])
	c := doctorCheck{Name: "tmux"}
	v, err := version()
	if err != nil || v == "" {
		c.Level, c.Detail, c.Fix = levelFail, "not found on PATH; install tmux "+need+" or newer", tmuxFix("install")
		return c
	}
	m := tmuxVersionRe.FindStringSubmatch(v)
	if m == nil {
		c.Level, c.Detail = levelWarn, fmt.Sprintf("%q: can't read the version; lattice needs %s or newer", v, need)
		return c
	}
	maj, _ := strconv.Atoi(m[1])
	mnr, _ := strconv.Atoi(m[2])
	if maj < minTmux[0] || maj == minTmux[0] && mnr < minTmux[1] {
		c.Level, c.Detail, c.Fix = levelFail, fmt.Sprintf("%s is too old; lattice needs %s or newer", v, need), tmuxFix("upgrade")
		return c
	}
	c.Level, c.Detail = levelOK, fmt.Sprintf("%s (lattice needs %s or newer)", v, need)
	return c
}

// checkLocale warns only: lattice runs tmux with -u, but the agents'
// panes inherit the locale, and a tool may draw its screen in ASCII under it.
func checkLocale(getenv func(string) string) doctorCheck {
	c := doctorCheck{Name: "locale"}
	name, val := logo.Locale(getenv)
	if logo.UTF8(val) {
		c.Level, c.Detail = levelOK, name+"="+val
		return c
	}
	if val == "" {
		val = "(unset)"
	}
	c.Level = levelWarn
	c.Detail = name + "=" + val + " is not UTF-8; lattice forces tmux to UTF-8, but the agents' panes inherit this. Add to your shell profile:"
	c.Fix = "export " + name + "=C.UTF-8"
	return c
}

func checkLocalBin(env doctorEnv) doctorCheck {
	dir := filepath.Join(env.userHome, ".local", "bin")
	c := doctorCheck{Name: "PATH"}
	if slices.ContainsFunc(filepath.SplitList(env.getenv("PATH")), func(d string) bool { return d != "" && filepath.Clean(d) == dir }) {
		c.Level, c.Detail = levelOK, "~/.local/bin is on PATH"
		return c
	}
	c.Level, c.Detail = levelWarn, "~/.local/bin is not on PATH, so lattice and the agent CLIs there won't run from a shell; add to your shell profile:"
	c.Fix = `export PATH="$HOME/.local/bin:$PATH"`
	return c
}

// tildePath shows a path under the user's home as ~/...
func tildePath(env doctorEnv, p string) string {
	if env.userHome != "" && strings.HasPrefix(p, env.userHome+string(filepath.Separator)) {
		return "~" + p[len(env.userHome):]
	}
	return p
}

// checkBoard fails when board.json or closed.json does not read: lattice
// refuses to write over it, so every spawn, close and refresh errors until
// the file is fixed or moved aside.
func checkBoard(env doctorEnv) doctorCheck {
	c := doctorCheck{Name: "board"}
	if err := board.NewStore(env.home).Check(); err != nil {
		c.Level, c.Detail = levelFail, err.Error()+"; repair the file from its .broken copy, or move it aside to start empty"
		return c
	}
	c.Level, c.Detail = levelOK, "board.json and closed.json read"
	return c
}

// checkWatcher warns when a watcher left a heartbeat but is not keeping the
// board fresh: dead, hung, or every refresh failing or panicking.
// The overview refreshes for itself meanwhile, so it is a warning only.
func checkWatcher(home string, now time.Time) doctorCheck {
	c := doctorCheck{Name: "watcher"}
	b, ok := watch.ReadBeat(home)
	switch {
	case !ok:
		c.Level, c.Detail = levelOK, "none running (lattice grid starts one)"
	case watch.Live(home, now):
		c.Level, c.Detail = levelOK, fmt.Sprintf("pid %d, last refresh %s ago", b.PID, now.Sub(b.OK).Round(time.Second))
	default:
		c.Level = levelWarn
		c.Detail = fmt.Sprintf("pid %d is not keeping the board fresh (heartbeat %s ago, last good refresh %s ago); ~/.lattice/logs/lattice.log says why (component=watch), and lattice grid restarts it", b.PID, now.Sub(b.At).Round(time.Second), now.Sub(b.OK).Round(time.Second))
		c.Fix = "lattice grid"
	}
	return c
}

// checkOrphans warns about agent processes that outlived their agent's
// pane, with the documents a LibreOffice one holds.
// It only reports: the watcher reaps what is safe to reap.
func checkOrphans(list func() ([]lattice.Orphan, error)) doctorCheck {
	c := doctorCheck{Name: "orphans"}
	orph, err := list()
	switch {
	case err != nil:
		c.Level, c.Detail = levelWarn, "not checked: "+err.Error()
	case len(orph) == 0:
		c.Level, c.Detail = levelOK, "no agent processes outlived their pane"
	default:
		var mem uint64
		var ps, kill, office []string
		for _, o := range orph {
			mem += o.Mem
			left := ""
			switch {
			case o.GUI:
				left = ", a desktop app left alone"
			case o.Spared:
				left = ", a daemon left alone"
			}
			if len(o.Docs) > 0 {
				left += ", documents open: " + strings.Join(o.Docs, ", ")
			}
			ps = append(ps, fmt.Sprintf("%s pid %d (%s, %s%s)", o.Agent, o.PID, o.Comm, park.Bytes(o.Mem), left))
			switch {
			case proc.Office(o.Comm):
				office = append(office, strconv.Itoa(o.PID))
			case o.GUI: // the user's window: nothing to fix
			default:
				kill = append(kill, strconv.Itoa(o.PID))
			}
		}
		c.Level = levelWarn
		c.Detail = fmt.Sprintf("%d leftover agent process(es), %s: %s", len(orph), park.Bytes(mem), strings.Join(ps, "; "))
		if len(kill) > 0 {
			c.Detail += "; the watcher reaps non-daemons within a few minutes (lattice grid starts it), or kill them now"
			c.Fix = "kill " + strings.Join(kill, " ")
		}
		if len(office) > 0 {
			c.Detail += "; LibreOffice (pid " + strings.Join(office, ", ") + ") runs every open document in one process: close the documents first, then quit it"
		}
	}
	return c
}

func checkConfig(env doctorEnv) (*prefs.Prefs, doctorCheck) {
	path := prefs.Path()
	c := doctorCheck{Name: "config.toml"}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		c.Level, c.Detail = levelOK, "none at "+tildePath(env, path)+"; using defaults"
		return nil, c
	}
	pr, err := prefs.Load()
	if err != nil {
		c.Level, c.Detail = levelFail, err.Error()+"; fix the file (examples/config.toml.example shows every setting)"
		return nil, c
	}
	c.Level, c.Detail = levelOK, tildePath(env, path)+" parses"
	return pr, c
}

// checkTools returns the profile names ~/.lattice/tools.toml defines and the
// loaded profiles (nil when they don't load).
func checkTools(env doctorEnv, pr *prefs.Prefs) ([]string, map[string]tools.Profile, doctorCheck) {
	path := tools.Path(env.home)
	c := doctorCheck{Name: "tools.toml"}
	doc, err := conf.ParseFile(path)
	if err != nil {
		c.Level, c.Detail, c.Fix = levelFail, tildePath(env, path)+": "+err.Error()+"; fix the file, then check what loads:", "lattice profiles"
		return nil, nil, c
	}
	ps, err := tools.LoadWith(env.home, pr.ToolsDoc())
	if err != nil {
		c.Level, c.Detail, c.Fix = levelFail, err.Error()+"; fix the file, then check what loads:", "lattice profiles"
		return nil, nil, c
	}
	var names []string
	for n := range doc {
		if n != "" {
			names = append(names, n)
		}
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		c.Level, c.Detail = levelOK, "none at "+tildePath(env, path)+"; built-in profiles only"
	} else {
		c.Level, c.Detail = levelOK, tildePath(env, path)+" parses"
	}
	return names, ps, c
}

// checkProfiles checks the command of every profile the user defines (in
// tools.toml or a [profile.<name>] in config.toml) and of claude, as a
// spawn would with lattice.CheckCommand. claude's is a fail, since the
// grid's left pane runs it; another is a warn.
func checkProfiles(env doctorEnv, pr *prefs.Prefs, userTools []string, ps map[string]tools.Profile) []doctorCheck {
	f := &lattice.Lattice{Home: env.home, Exe: env.exe, Profiles: ps, Prefs: pr, LookCmd: env.look}
	admiral := "claude" // the grid's left pane
	names := append([]string{admiral}, userTools...)
	for n := range pr.ToolsDoc() {
		names = append(names, n)
	}
	slices.Sort(names[1:])
	var cs []doctorCheck
	seen := map[string]bool{}
	for _, n := range names {
		if seen[n] {
			continue
		}
		seen[n] = true
		cs = append(cs, checkProfile(f, n, ps, n == admiral))
	}
	return cs
}

// checkProfile checks one profile's command as a spawn would; admiral is
// the grid's claude, run on the tool's own screen, whose miss is a fail.
func checkProfile(f *lattice.Lattice, n string, ps map[string]tools.Profile, admiral bool) doctorCheck {
	c := doctorCheck{Name: "profile " + n}
	p, ok := ps[n]
	if !ok {
		// tools.LoadWith drops it: a local-only section with no command.
		c.Level, c.Detail = levelWarn, "config.toml [profile."+n+"] sets no command and is no tool profile, so lattice ignores it; set its command, or fix the name:"
		c.Fix = "lattice profiles"
		return c
	}
	driver, role := f.DefaultDriver(n), ""
	if admiral {
		driver, role = prefs.DriverTmux, ", the grid's"
	}
	if err := f.CheckCommand(n, p, driver); err != nil {
		c.Level, c.Detail = levelWarn, strings.TrimPrefix(err.Error(), "profile "+n+": ")+" (driver "+driver+role+"); install it, or set its command in tools.toml"
		if admiral {
			c.Level, c.Fix = levelFail, setup.ClaudeInstall
		}
		return c
	}
	cmd := p.Command
	if driver == prefs.DriverACP && len(p.ACPCommand) > 0 {
		cmd = p.ACPCommand[0]
	}
	c.Level, c.Detail = levelOK, strings.ReplaceAll(cmd, "{lattice}", "lattice")+" found (driver "+driver+role+")"
	return c
}
