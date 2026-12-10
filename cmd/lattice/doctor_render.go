package main

import (
	"encoding/json"
	"fmt"
	"io"
	"runtime"
	"slices"
	"strings"

	"github.com/actava-ai/lattice/internal/termui"
)

// How lattice doctor prints its checks: in sections, each row a
// glyph, the name and the detail, a fix on its own line, and a summary
// with the fixes numbered. --json keeps the flat list.

// doctorSections are the section titles in order, and which checks go in
// each by name; a check not named here is a Lattice one.
var doctorSections = []string{"System", "Lattice", "Agent tools", "Campaigns", "Optional"}

var doctorSectionOf = map[string]string{
	"tmux": "System", "locale": "System", "PATH": "System",
	"profiles": "Agent tools", "claude desktop": "Agent tools", "rtk": "Agent tools",
	"pools": "Campaigns", "codex": "Campaigns",
	"code graphs": "Optional",
}

// sectionOf is the section a check is shown in.
func sectionOf(name string) string {
	switch {
	case strings.HasPrefix(name, "profile "):
		return "Agent tools"
	case strings.HasPrefix(name, "optional: "):
		return "Optional"
	}
	if s, ok := doctorSectionOf[name]; ok {
		return s
	}
	return "Lattice"
}

// displayName drops the prefixes --json keeps: the section says them.
func displayName(name string) string {
	for _, p := range []string{"optional: ", "profile "} {
		if n, ok := strings.CutPrefix(name, p); ok {
			return n
		}
	}
	return name
}

var doctorLevels = map[string]termui.Level{levelOK: termui.OK, levelWarn: termui.Warn, levelFail: termui.Fail, levelInfo: termui.Info}

// doctorReport groups checks into their sections, in order.
func doctorReport(cs []doctorCheck) []termui.Section {
	secs := make([]termui.Section, len(doctorSections))
	for i, t := range doctorSections {
		secs[i].Title = t
	}
	for _, c := range cs {
		i := slices.Index(doctorSections, sectionOf(c.Name))
		secs[i].Checks = append(secs[i].Checks, termui.Check{Name: displayName(c.Name), Detail: c.Detail, Fix: c.Fix, Level: doctorLevels[c.Level]})
	}
	return secs
}

func writeDoctor(w io.Writer, cs []doctorCheck, asJSON bool) error {
	if asJSON {
		b, err := json.MarshalIndent(cs, "", "  ")
		if err != nil {
			return fmt.Errorf("doctor: %w", err)
		}
		fmt.Fprintln(w, string(b))
	} else {
		termui.New(w).WriteChecks(w, doctorReport(cs))
	}
	if slices.ContainsFunc(cs, func(c doctorCheck) bool { return c.Level == levelFail }) {
		return exitCode(1)
	}
	return nil
}

// tmuxFix is the command that installs or upgrades tmux here: Homebrew's
// on macOS; elsewhere the package manager varies, so there is none.
func tmuxFix(verb string) string {
	if runtime.GOOS == "darwin" {
		return "brew " + verb + " tmux"
	}
	return ""
}

// commandStarts are the first words of a hint that is a command to run;
// any other hint is prose, and goes in the detail.
var commandStarts = []string{"npm", "pip", "pipx", "uv", "brew", "apt", "sudo", "curl", "lattice", "export", "rtk", "kill", "cd", "go"}

// isCommand says whether a hint is a command to run.
func isCommand(hint string) bool {
	first, _, _ := strings.Cut(hint, " ")
	return slices.Contains(commandStarts, first)
}
