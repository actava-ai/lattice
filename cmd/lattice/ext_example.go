//go:build extexample

package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/actava-ai/lattice/internal/lattice"
)

// The public example extension: it fills every
// seam of the CLI so public CI compiles and tests them. Its checks refuse
// only for a home a test turns on with exampleRefuse; Open and UI record
// the *Lattice they ran for.
var example struct {
	mu     sync.Mutex
	refuse map[string]bool // home -> refuse
	opened []*lattice.Lattice
	ui     []*lattice.Lattice
	args   []string // of the last lattice example
}

func exampleRefuse(home string) {
	example.mu.Lock()
	defer example.mu.Unlock()
	if example.refuse == nil {
		example.refuse = map[string]bool{}
	}
	example.refuse[home] = true
}

func exampleRefused(home string) bool {
	example.mu.Lock()
	defer example.mu.Unlock()
	return example.refuse[home]
}

func init() {
	register(extension{
		Name: "example",
		Commands: map[string]func([]string) error{"example": func(args []string) error {
			example.mu.Lock()
			example.args = args
			example.mu.Unlock()
			fmt.Println("example", strings.Join(args, " "))
			return nil
		}},
		Docs: []cmdDoc{{name: "example", section: secMore, usage: []string{"example [args]"},
			short: "the example extension's command (build tag extexample)"}},
		Before: func(home, cmd string) error {
			if exampleRefused(home) {
				return errors.New("example: refused " + cmd)
			}
			return nil
		},
		Open: func(f *lattice.Lattice) {
			example.mu.Lock()
			example.opened = append(example.opened, f)
			example.mu.Unlock()
		},
		MCP: func(f *lattice.Lattice, admiral, agent string) error {
			if exampleRefused(f.Home) {
				return errors.New("example: no MCP server for " + admiral + "/" + agent)
			}
			return nil
		},
		Tmux: func(f *lattice.Lattice) [][]string {
			return [][]string{{"set-option", "-g", "@lattice_example", f.Exe}}
		},
		UI: func(ctx context.Context, f *lattice.Lattice) {
			example.mu.Lock()
			example.ui = append(example.ui, f)
			example.mu.Unlock()
			<-ctx.Done()
		},
	})
}
