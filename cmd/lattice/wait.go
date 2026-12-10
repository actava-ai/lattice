package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/mail"
	"github.com/actava-ai/lattice/internal/mcp"
	"github.com/actava-ai/lattice/internal/supervisor"
)

const waitUsage = `usage: lattice wait [--agents a,b] [--timeout 270s] [--as NAME] [--admiral NAME]`

// cmdWait is lattice_wait for a shell: block until a new report or
// message lands in the caller's mailbox. Exit 0 with the headlines, or 2
// on timeout or Ctrl-C.
func cmdWait(f *lattice.Lattice, args []string) error {
	fs := cmdFlags("wait")
	agents := fs.String("agents", "", "only wake for these agents, comma-separated")
	timeout := fs.Duration("timeout", mcp.WaitDefault, "how long to wait (max 10m)")
	as := fs.String("as", "", "wait as this agent (default: the lattice pane you run in, else the admiral)")
	adm := fs.String("admiral", "", "wait on this admiral's mailbox (default main; only from a shell outside every agent pane)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("%s", waitUsage)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return runWait(ctx, os.Stdout, f, *as, *adm, splitList(*agents), *timeout)
}

func runWait(ctx context.Context, w io.Writer, f *lattice.Lattice, as, adm string, from []string, timeout time.Duration) error {
	d, err := mcp.WaitTimeout(timeout)
	if err != nil {
		return err
	}
	if adm != "" && adm != supervisor.Main && !supervisor.Exists(f.Home, adm) {
		return fmt.Errorf("no admiral %q (lattice admiral ls)", adm)
	}
	me, err := f.Identity("")
	if as != "" {
		me, err = f.Me(as)
	}
	if err != nil {
		return err
	}
	// An agent (a leader too) waits on its own mailbox; a shell outside
	// every agent pane waits on the admiral's.
	box, readWith := mail.BoxOf(adm), "lattice reports reads reports, lattice mail inbox other messages"
	var prompts func() []string
	if me != "" {
		box, readWith, prompts = me, "lattice mail inbox reads them", f.QueuedTaker(me)
	}
	if err := mcp.CheckSenders(f, from); err != nil {
		return err
	}
	start := time.Now()
	ms := mcp.Wait(ctx, f.Mail(), mcp.WaitOpts{Box: box, From: from, Timeout: d, Prompts: prompts})
	fmt.Fprintln(w, mcp.RenderWait(ms, time.Since(start), readWith))
	if ms.Empty() {
		return exitCode(2)
	}
	return nil
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
