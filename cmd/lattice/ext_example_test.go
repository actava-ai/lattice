//go:build extexample

package main

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/lattice"
)

func TestExampleExtCommand(t *testing.T) {
	if err := run([]string{"example", "a", "b"}); err != nil {
		t.Fatal(err)
	}
	example.mu.Lock()
	defer example.mu.Unlock()
	if !slices.Equal(example.args, []string{"a", "b"}) {
		t.Fatalf("args %v", example.args)
	}
}

func TestExampleExtUsage(t *testing.T) {
	out := captureOut(t, func() error { return run([]string{"help", "--all"}) })
	if !strings.Contains(out, "  example ") {
		t.Fatalf("lattice help --all lacks the example command:\n%s", out)
	}
}

func TestExampleExtBefore(t *testing.T) {
	home := t.TempDir()
	if err := extBefore(home, "spawn"); err != nil {
		t.Fatal(err)
	}
	exampleRefuse(home)
	if err := extBefore(home, "spawn"); err == nil || !strings.Contains(err.Error(), "refused spawn") {
		t.Fatalf("err %v", err)
	}
}

func TestExampleExtOpen(t *testing.T) {
	f := &lattice.Lattice{Home: t.TempDir()}
	runExtOpen(f)
	example.mu.Lock()
	defer example.mu.Unlock()
	if !slices.Contains(example.opened, f) {
		t.Fatal("Open did not run")
	}
}

func TestExampleExtMCP(t *testing.T) {
	f := &lattice.Lattice{Home: t.TempDir()}
	if err := extMCP(f, "main", ""); err != nil {
		t.Fatal(err)
	}
	exampleRefuse(f.Home)
	if err := extMCP(f, "main", "a1"); err == nil || !strings.Contains(err.Error(), "main/a1") {
		t.Fatalf("err %v", err)
	}
}

func TestExampleExtUI(t *testing.T) {
	f := &lattice.Lattice{Home: t.TempDir()}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	runExtUI(ctx, f)
	for i := 0; i < 100; i++ {
		example.mu.Lock()
		ok := slices.Contains(example.ui, f)
		example.mu.Unlock()
		if ok {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("UI did not run")
}

func TestExampleExtTmux(t *testing.T) {
	f := &lattice.Lattice{Exe: "/bin/true"}
	want := []string{"set-option", "-g", "@lattice_example", "/bin/true"}
	if got := extTmux(f); len(got) != 1 || !slices.Equal(got[0], want) {
		t.Fatalf("extTmux %v", got)
	}
	for _, c := range tmuxCommands(f) {
		if slices.Equal(c, want) {
			t.Fatal("tmuxCommands is not pure: it has the extension's command")
		}
	}
}
