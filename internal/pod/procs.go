package pod

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// Procs runs agents as plain processes, each writing what it prints to a
// file that stands in for its screen: the laptop's lane. Its
// agents are headless units (claude -p), so there is nothing to type into
// and no tmux server to share with the user's own lattice.
type Procs struct {
	Dir string // where the output files go
	// Drop is environment variables an agent does not inherit: CLAUDECODE
	// would make claude -p think it runs inside the user's own session.
	Drop []string
	// Extra is environment every agent gets on top of this process's: the
	// user's accounts, kept in memory, never in a file.
	Extra map[string]string

	mu    sync.Mutex
	procs map[string]*proc
}

type proc struct {
	cmd  *exec.Cmd
	out  string
	done bool
	exit int
}

// screenTail is how much of an agent's output Read returns.
const screenTail = 16 << 10

// Boot makes the output directory.
func (p *Procs) Boot(context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.procs == nil {
		p.procs = map[string]*proc{}
	}
	if err := os.MkdirAll(p.Dir, 0o700); err != nil {
		return fmt.Errorf("procs: %w", err)
	}
	return nil
}

// Start runs argv in its own process group, so Kill ends what it started
// too. The process outlives ctx: an agent runs until it exits or is killed.
func (p *Procs) Start(_ context.Context, name, dir string, env map[string]string, argv []string) error {
	if len(argv) == 0 {
		return errors.New("procs: empty command")
	}
	out := filepath.Join(p.Dir, name+".out")
	f, err := os.OpenFile(out, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("procs: %w", err)
	}
	cmd := exec.Command(argv[0], argv[1:]...) //nolint:noctx // an agent outlives the call that starts it; Kill ends it
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, f, f
	ownGroup(cmd)
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); !slices.Contains(p.Drop, k) {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(p.Extra)) {
		cmd.Env = append(cmd.Env, k+"="+p.Extra[k])
	}
	for _, k := range slices.Sorted(maps.Keys(env)) {
		cmd.Env = append(cmd.Env, k+"="+env[k])
	}
	if err := cmd.Start(); err != nil {
		_ = f.Close()
		return fmt.Errorf("procs: start %s: %w", name, err)
	}
	pr := &proc{cmd: cmd, out: out}
	p.mu.Lock()
	p.procs[name] = pr
	p.mu.Unlock()
	go func() {
		err := cmd.Wait()
		_ = f.Close()
		code := 0
		if ee := (*exec.ExitError)(nil); errors.As(err, &ee) {
			code = ee.ExitCode() // -1 when a signal ended it
		} else if err != nil {
			code = -1
		}
		p.mu.Lock()
		pr.done, pr.exit = true, code
		p.mu.Unlock()
	}()
	return nil
}

// List is every agent started, with its process id while it runs.
func (p *Procs) List(context.Context) (map[string]PaneState, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	res := make(map[string]PaneState, len(p.procs))
	for name, pr := range p.procs {
		ps := PaneState{Dead: pr.done, Exit: pr.exit}
		if !pr.done {
			ps.Pid = pr.cmd.Process.Pid
		}
		res[name] = ps
	}
	return res, nil
}

// Read is the end of an agent's output.
func (p *Procs) Read(_ context.Context, name string) (Pane, error) {
	p.mu.Lock()
	pr, ok := p.procs[name]
	var dead bool
	var exit int
	if ok {
		dead, exit = pr.done, pr.exit
	}
	p.mu.Unlock()
	if !ok {
		return Pane{}, fmt.Errorf("procs: no agent %s", name)
	}
	text, err := tailFile(pr.out, screenTail)
	if err != nil {
		return Pane{}, err
	}
	return Pane{Text: text, Dead: dead, Exit: exit}, nil
}

// Paste fails: a headless agent reads no input.
func (p *Procs) Paste(_ context.Context, name, _ string) error {
	return fmt.Errorf("procs: %s is headless and takes no input", name)
}

// Kill ends an agent's process group and forgets it.
func (p *Procs) Kill(_ context.Context, name string) {
	p.mu.Lock()
	pr, ok := p.procs[name]
	running := ok && !pr.done // done is written under mu by the waiter
	delete(p.procs, name)
	p.mu.Unlock()
	if running && pr.cmd.Process != nil {
		killGroup(pr.cmd) // claude and the tools it ran
	}
}

// tailFile is the last n bytes of path, from a line start.
func tailFile(path string, n int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("procs: %w", err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", fmt.Errorf("procs: %w", err)
	}
	off := max(0, fi.Size()-n)
	b := make([]byte, fi.Size()-off)
	if _, err := f.ReadAt(b, off); err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("procs: %w", err)
	}
	s := string(b)
	if off > 0 {
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		}
	}
	return s, nil
}
