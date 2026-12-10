package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/actava-ai/lattice/internal/lattice"
)

func TestExtensionsCompose(t *testing.T) {
	oldE, oldC, oldD := exts, extCmds, cmdDocs
	exts, extCmds = nil, map[string]func([]string) error{}
	t.Cleanup(func() { exts, extCmds, cmdDocs = oldE, oldC, oldD })
	var opened []string
	nop := func([]string) error { return nil }
	register(extension{Name: "a", Commands: map[string]func([]string) error{"xa": nop},
		Docs:   []cmdDoc{{name: "xa"}},
		Before: func(_, cmd string) error { return nil },
		Open:   func(*lattice.Lattice) { opened = append(opened, "a") },
		MCP:    func(*lattice.Lattice, string, string) error { return nil }})
	register(extension{Name: "b", Commands: map[string]func([]string) error{"xb": nop},
		Docs:   []cmdDoc{{name: "xb"}},
		Before: func(_, cmd string) error { return errors.New("b refuses " + cmd) },
		Open:   func(*lattice.Lattice) { opened = append(opened, "b") },
		MCP:    func(*lattice.Lattice, string, string) error { return errors.New("b: no") }})
	if extCmds["xa"] == nil || extCmds["xb"] == nil || cmdDocs[len(cmdDocs)-2].name != "xa" || cmdDocs[len(cmdDocs)-1].name != "xb" {
		t.Fatal("commands or help not merged")
	}
	if err := extBefore("/h", "spawn"); err == nil || err.Error() != "b refuses spawn" {
		t.Fatalf("before %v", err)
	}
	runExtOpen(&lattice.Lattice{})
	if strings.Join(opened, "") != "ab" {
		t.Fatalf("opened %v", opened)
	}
	if err := extMCP(&lattice.Lattice{}, "main", ""); err == nil {
		t.Fatal("b's MCP refusal lost")
	}
	defer func() {
		if recover() == nil {
			t.Fatal("a command registered twice did not panic")
		}
	}()
	register(extension{Name: "c", Commands: map[string]func([]string) error{"xa": nop}})
}
