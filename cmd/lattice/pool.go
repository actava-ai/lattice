package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"golang.org/x/term"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/pool"
	"github.com/actava-ai/lattice/internal/poolctl"
	"github.com/actava-ai/lattice/internal/prefs"
	"github.com/actava-ai/lattice/internal/termui"
)

const poolUsage = `usage: lattice pool <command> <pool> ... (agents in Modal, Daytona or E2B sandboxes)
  up <pool>                                 start the hub and put this lattice's binary on the volume
  spawn <pool> <name> [-n N] [--fake | --cmd "shell line"] [--prompt "text"]
                                            N agents (<name>-001…) in sandboxes, [pools.<pool>] per_sandbox each
  ls <pool> [--json] [--all]                status of every agent; also delivers mail between sandboxes
  watch <pool> [--every 5s]                 ls on a loop: the pool's mail router while it runs
  view <pool> [--once WxH [--open AGENT]]  the pool as a grid: what failed or is stuck, findings, any agent
  send <pool> <agent> <text...>             type a message into the agent
  peek <pool> <agent>                       print the agent's screen
  attach <pool> <agent>                     join the agent's terminal (C-b d detaches; it runs on)
  exec <pool> <agent> -- <command...>       run a command in the agent's sandbox, as root
  rm <pool> <agent...>                      stop the agents' sandboxes
  down <pool>                               stop every sandbox of the pool, hub included (files stay)
  put <pool> <local> <volume path>          copy a file onto the shared volume (under /lattice)
  get <pool> <volume path> <local>          copy a file off the shared volume
  check <pool> [--import mod ...] [--path p ...] [--write dir ...]
                                            start one worker sandbox and check what units need: the volume is
                                            writable, also by the user units run as, lattice runs, nvidia-smi
                                            on a GPU pool, each module imports, each path exists, and the
                                            units' user can write in each --write directory; prints ✓ or ✗
                                            with a fix, exits 1 on ✗`

// poolCmd runs a pool command on the open pool with the words after the
// pool's name, whose shape poolArgs has checked.
type poolCmd func(ctx context.Context, c *poolctl.Ctl, args []string) error

var poolCmds = map[string]poolCmd{
	"up":     poolUp,
	"spawn":  poolSpawn,
	"ls":     poolLs,
	"watch":  poolWatch,
	"view":   poolView,
	"send":   poolSend,
	"peek":   poolPeek,
	"attach": poolAttach,
	"exec":   poolExec,
	"rm":     poolRm,
	"down":   poolDown,
	"put":    poolPut,
	"get":    poolGet,
	"check":  poolCheck,
}

// needsHub are the commands that find an agent, which may be one a
// campaign assigned to a worker pod: only the hub's index knows where.
var needsHub = map[string]bool{"send": true, "peek": true, "attach": true, "exec": true, "rm": true}

func cmdPool(args []string) error {
	if poolCmds[args[0]] == nil {
		return poolGroup.unknown(args)
	}
	if err := poolArgs(args[0], args[1:]); err != nil {
		return poolGroup.misuse(args[0], args[1:], err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	c, err := openPool(ctx, args[1])
	if err != nil {
		return err
	}
	defer c.Close()
	if needsHub[args[0]] {
		if _, err := up(ctx, c); err != nil {
			return err
		}
		// send, peek, attach and exec look their one agent up; rm stops
		// the sandboxes boxes.json gives its agents, and looks nothing up.
		if args[0] != "rm" {
			if box, ok := campaign.RunningPod(logx.Home(), args[1], args[2]); ok {
				c.Know(args[2], box)
			}
		}
	}
	err = poolCmds[args[0]](ctx, c, args[2:])
	if errors.Is(err, poolctl.ErrNoAgent) {
		return fmt.Errorf("%w\nlattice pool ls %s lists its agents", withAgentWhy(err), args[1])
	}
	return poolGroup.misuse(args[0], args[2:], err)
}

// openPool opens a pool by name; the package's tests put a refusal here,
// so none of them can reach Modal through a pool command.
var openPool = prefsPool

// prefsPool is the pool of that name from the user's prefs, opened on Modal.
func prefsPool(ctx context.Context, name string) (*poolctl.Ctl, error) {
	p, err := prefs.Load()
	if err != nil {
		return nil, err
	}
	cfg, err := p.Pool(name)
	if err != nil {
		return nil, err
	}
	return poolctl.New(ctx, cfg, logx.Home())
}

// upQuiet is Up with the binary this laptop ships.
func upQuiet(ctx context.Context, c *poolctl.Ctl) (string, error) {
	local, err := poolctl.LocalBinary(logx.Home())
	if err != nil {
		return "", err
	}
	return c.Up(ctx, local)
}

// up is upQuiet for a command a person waits on: a progress line on
// stderr while the hub starts, which can take a while.
func up(ctx context.Context, c *poolctl.Ctl) (string, error) {
	var bin string
	err := termui.Progress(ctx, os.Stderr, &termui.Task{Doing: "Starting pool " + c.Cfg.Name, Done: "Started pool " + c.Cfg.Name}, func(ctx context.Context) error {
		var err error
		bin, err = upQuiet(ctx, c)
		return err
	})
	return bin, err
}

func poolUp(ctx context.Context, c *poolctl.Ctl, _ []string) error {
	t0 := time.Now()
	bin, err := up(ctx, c)
	if err != nil {
		return err
	}
	writeNotes(os.Stdout, c)
	fmt.Printf("pool %s up in %s: hub running, %s, binary %s\n", c.Cfg.Name, time.Since(t0).Round(time.Millisecond), filesAt(c), bin)
	return nil
}

// writeNotes prints what the pool's provider lowered to fit its account.
func writeNotes(w io.Writer, c *poolctl.Ctl) {
	for _, n := range c.Notes {
		fmt.Fprintf(w, "pool %s: %s\n", c.Cfg.Name, n)
	}
}

func poolSpawn(ctx context.Context, c *poolctl.Ctl, args []string) error {
	o, err := spawnArgs(args)
	if err != nil {
		return err
	}
	bin, err := up(ctx, c)
	if err != nil {
		return err
	}
	var agents []pool.Agent
	for _, a := range pool.Expand(o.name, o.n) {
		argv, set := agentArgv(c.Cfg.Profile, a, o.fake, o.cmd)
		agents = append(agents, pool.Agent{Name: a, Argv: argv, Patterns: set, Prompt: o.prompt})
	}
	t0 := time.Now()
	boxes, err := c.Spawn(ctx, bin, o.name, agents, c.Cfg.PerSandbox)
	started := 0
	for _, b := range boxes {
		started += len(b.Agents)
	}
	if started < len(agents) {
		fmt.Printf("started %d of %d agents in %d sandboxes in %s\n", started, len(agents), len(boxes), time.Since(t0).Round(time.Millisecond))
	} else {
		fmt.Printf("started %d agents in %d sandboxes in %s\n", started, len(boxes), time.Since(t0).Round(time.Millisecond))
	}
	return err
}

// agentArgv is what an agent runs, and the status pattern set its screen
// is read with: the fake agent, a shell line (read by screen changes
// alone), or the pool's profile (claude in bypass mode: the sandbox is the
// boundary).
func agentArgv(profile, name string, fake bool, cmd string) ([]string, string) {
	switch {
	case cmd != "":
		return []string{"bash", "-lc", cmd}, ""
	case fake || profile == "fake":
		return []string{"lattice", "fakeagent", name}, "fake"
	}
	return []string{"claude", "--permission-mode", "bypassPermissions"}, "claude"
}

func poolIndex(ctx context.Context, c *poolctl.Ctl) ([]pool.Status, error) {
	if _, err := up(ctx, c); err != nil {
		return nil, err
	}
	sts, err := c.Index(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := c.RouteMail(ctx); err != nil {
		return sts, fmt.Errorf("route mail: %w", err)
	}
	return sts, nil
}

func poolLs(ctx context.Context, c *poolctl.Ctl, args []string) error {
	asJSON, all, err := lsArgs(args)
	if err != nil {
		return err
	}
	sts, err := poolIndex(ctx, c)
	if err != nil {
		return err
	}
	if asJSON {
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"schema": 1, "summary": pool.Summarize(c.Cfg.Name, sts), "agents": sts})
	}
	printPool(c.Cfg.Name, sts, all)
	return nil
}

func printPool(name string, sts []pool.Status, all bool) {
	s := pool.Summarize(name, sts)
	var parts []string
	for _, st := range []string{pool.Starting, pool.Working, pool.Idle, pool.Waiting, pool.Error, pool.Done, pool.Failed, pool.Lost} {
		if s.States[st] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", s.States[st], st))
		}
	}
	fmt.Printf("pool %s: %d agents  %s\n", name, s.Agents, strings.Join(parts, " · "))
	w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tSTATE\tFOR\tSANDBOX\tLAST LINE")
	for i, st := range sts {
		if i == 40 && !all {
			fmt.Fprintf(w, "… %d more (--all)\t\t\t\t\n", len(sts)-i)
			break
		}
		line := st.Line
		if len(line) > 60 {
			line = line[:59] + "…"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", st.Name, st.State, time.Since(st.Since).Round(time.Second), st.Sandbox, line)
	}
	_ = w.Flush() // stdout write errors have nowhere better to go
}

func poolWatch(ctx context.Context, c *poolctl.Ctl, args []string) error {
	every, err := watchArgs(args)
	if err != nil {
		return err
	}
	for {
		sts, err := poolIndex(ctx, c)
		if err != nil && ctx.Err() == nil {
			fmt.Fprintln(os.Stderr, "lattice pool watch:", err)
		}
		if sts != nil {
			s := pool.Summarize(c.Cfg.Name, sts)
			fmt.Printf("%s  %d agents  %v\n", time.Now().Format("15:04:05"), s.Agents, s.States)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(every):
		}
	}
}

func poolSend(ctx context.Context, c *poolctl.Ctl, args []string) error {
	return c.Send(ctx, "user", args[0], strings.Join(args[1:], " "))
}

func poolPeek(ctx context.Context, c *poolctl.Ctl, args []string) error {
	s, err := c.Peek(ctx, args[0])
	if err != nil {
		return err
	}
	fmt.Print(s)
	return nil
}

func poolAttach(ctx context.Context, c *poolctl.Ctl, args []string) error {
	fd := int(os.Stdin.Fd())
	if term.IsTerminal(fd) {
		old, err := term.MakeRaw(fd)
		if err != nil {
			return fmt.Errorf("attach: raw terminal: %w", err)
		}
		defer func() { _ = term.Restore(fd, old) }() // nothing else to do if the terminal is gone
	}
	_, err := c.Attach(ctx, args[0], os.Stdin, os.Stdout)
	return err
}

func poolRm(ctx context.Context, c *poolctl.Ctl, args []string) error {
	boxes, err := c.Remove(ctx, args)
	fmt.Printf("stopped %d sandboxes: %s\n", len(boxes), strings.Join(boxes, " "))
	return err
}

func poolDown(ctx context.Context, c *poolctl.Ctl, _ []string) error {
	n, err := c.Down(ctx)
	if c.B.Volume().Relay {
		fmt.Printf("pool %s down: %d sandboxes stopped; the files under /lattice went with the hub\n", c.Cfg.Name, n)
	} else {
		fmt.Printf("pool %s down: %d sandboxes stopped; volume %s kept\n", c.Cfg.Name, n, c.Cfg.Volume)
	}
	return err
}

// filesAt says where the pool's /lattice lives: its volume, or on a
// provider with none, the hub.
func filesAt(c *poolctl.Ctl) string {
	if c.B.Volume().Relay {
		return "files on the hub"
	}
	return "volume " + c.Cfg.Volume
}

func poolPut(ctx context.Context, c *poolctl.Ctl, args []string) error {
	if _, err := up(ctx, c); err != nil {
		return err
	}
	return c.Put(ctx, args[0], args[1])
}

func poolGet(ctx context.Context, c *poolctl.Ctl, args []string) error {
	if _, err := up(ctx, c); err != nil {
		return err
	}
	return c.Get(ctx, args[0], args[1])
}

func poolExec(ctx context.Context, c *poolctl.Ctl, args []string) error {
	code, err := c.Exec(ctx, args[0], args[2:], os.Stdout, os.Stderr)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("exit %d", code)
	}
	return nil
}
