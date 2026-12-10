package poolctl

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"path"
	"strings"
	"sync"

	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/pool"
)

// `lattice pool check`: what a campaign's units need of a
// pool's image, looked for in one worker sandbox before the campaign fans
// out, so a missing driver or module fails one check, not a round of units.

// Check is one check's outcome; Fix says what to change when it failed.
type Check struct {
	Name   string
	OK     bool
	Detail string // the command's last line of output, when it failed
	Fix    string
}

// probe is one check to run: argv in the sandbox, as root unless it
// changes user itself.
type probe struct {
	name string
	argv []string
	fix  string
}

// execFn runs argv in the check sandbox: its exit code and its output.
type execFn func(ctx context.Context, argv []string) (int, string, error)

// CheckSandbox is the one sandbox a check runs in, and what its volume
// allows: the pool's provider (its pool.Backend), or a test's.
type CheckSandbox interface {
	StartCheck(ctx context.Context) (id string, err error)
	Exec(ctx context.Context, id string, argv []string, o pool.ExecOpts) (int, error)
	Terminate(ctx context.Context, id string) error
	Volume() pool.VolumeTraits
}

// binaryStager is a check sandbox that gets the lattice binary at its
// path under /lattice only when asked: on a relay pool (E2B) a sandbox's
// /lattice is its own disk, and the binary is in the hub's store.
type binaryStager interface {
	StageBinary(ctx context.Context, id, bin string) error
}

// asAgent is argv that runs script as the user units run as. The check
// sandbox's own user is root, which can write and import what that user
// cannot.
func asAgent(script string) []string {
	return []string{"su", "-s", "/bin/sh", pool.AgentUser, "-c", script}
}

// agentWrites is the check that the units' user can write where units keep
// their work. A pod opens that folder to the user when it starts
// (pod.prepare: mkdir, chmod 1777); the check does the same as root, then
// creates and removes a file there as the user. A volume without modes (a
// Daytona volume) refuses the chmod and lets anyone write, so there the
// folder is only made. The volume's top folder is root's and is not
// opened, so the check is not made there.
func agentWrites(vol pool.VolumeTraits) probe {
	runs := path.Join(pool.Root, "runs")
	open := ` && chmod 1777 "$0"`
	if !vol.Chmod {
		open = ""
	}
	script := `mkdir -p "$0"` + open + ` && exec su -s /bin/sh "$1" -c "f=$0/.lattice-check-\$\$ && printf ok >\$f && rm -f \$f"`
	return probe{runs + " is writable by the units' user (" + pool.AgentUser + ")", []string{"sh", "-c", script, runs, pool.AgentUser},
		"units run as the user " + pool.AgentUser + ", and it could not write the folder pods keep units' work in: the image needs `su` and must keep that user; on \"permission denied\" the volume does not keep the folder's mode, so give the pool a volume of its own"}
}

// agentWritesIn is the check that the units' user can create and remove a
// file in dir, a directory the campaign's units write to outside their own
// folders (a shared data folder, say). A directory root made, in the image
// or on the volume, exists and still refuses that user. dir is a
// Preflight's, validated, so it is safe in the shell line.
func agentWritesIn(dir string) probe {
	script := `f=` + dir + `/.lattice-check-$$ && printf ok >"$f" && rm -f "$f"`
	return probe{pool.AgentUser + " can write " + dir, asAgent(script),
		"units run as the user " + pool.AgentUser + ", and it cannot write there: create the directory, or chown it to " + pool.AgentUser + ", in the pool's setup (RUN mkdir -p " + dir + " && chown " + pool.AgentUser + " " + dir + "); a directory on the volume (under " + pool.Root + ") is not the image's: chown it there once from a running sandbox, lattice pool exec <pool> <agent> -- chown " + pool.AgentUser + " " + dir}
}

// probes are the checks for a pool's worker sandbox: the volume (which
// allows what vol says), as root and as the units' user, the lattice
// binary at bin, the GPU when it has one, then what pf asks for. Imports
// run as the units' user, whose Python the units run, and so do the
// writes; a path is only looked for. A file is written with printf, not
// touch: a volume without modes refuses touch's change of times.
func probes(bin string, gpu bool, pf pool.Preflight, vol pool.VolumeTraits) []probe {
	ps := []probe{
		{pool.Root + " is writable", []string{"sh", "-c", `f="$0/.lattice-check-$$" && printf ok >"$f" && rm -f "$f"`, pool.Root},
			"the pool's volume is not writable in its sandboxes, even for root: check the volume with the pool's provider, or give the pool a volume of its own"},
		agentWrites(vol),
		{"the lattice binary runs", []string{"sh", "-c", `cp "$0" /usr/local/bin/lattice && chmod 755 /usr/local/bin/lattice && /usr/local/bin/lattice version`, bin},
			"a pod copies lattice to /usr/local/bin and runs it there: the image needs a writable /usr/local/bin and a linux/amd64 system"},
	}
	if gpu {
		ps = append(ps, probe{"nvidia-smi works", []string{"nvidia-smi"},
			"the sandbox has no working GPU: check the pool's worker_gpu (or gpu) type and that the image does not hide the driver"})
	}
	for _, m := range pf.Imports {
		ps = append(ps, probe{"python imports " + m, asAgent("python3 -c 'import " + m + "'"),
			"install it in the pool's image: add its pip install to the pool's setup, for the agent user's python3"})
	}
	for _, p := range pf.Paths {
		ps = append(ps, probe{p + " exists", []string{"test", "-e", p},
			"put it in the image (the pool's setup) or on the volume (lattice pool put)"})
	}
	for _, d := range pf.Writes {
		ps = append(ps, agentWritesIn(d))
	}
	return ps
}

// runChecks runs each probe through exec, in order; one that cannot run
// at all counts as failed.
func runChecks(ctx context.Context, exec execFn, ps []probe) []Check {
	out := make([]Check, 0, len(ps))
	for _, p := range ps {
		code, text, err := exec(ctx, p.argv)
		c := Check{Name: p.name, OK: err == nil && code == 0}
		if !c.OK {
			c.Fix = p.fix
			c.Detail = lastLine(text)
			if err != nil {
				c.Detail = err.Error()
			}
		}
		out = append(out, c)
	}
	return out
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	l := strings.TrimSpace(lines[len(lines)-1])
	if len(l) > 200 {
		l = l[:199] + "…"
	}
	return l
}

// Check starts one sandbox shaped as the pool's worker pods, runs the
// checks for pf in it with the lattice binary at bin (Up's), and stops it.
func (c *Ctl) Check(ctx context.Context, bin string, pf pool.Preflight) ([]Check, error) {
	if err := pf.Validate(); err != nil {
		return nil, err
	}
	var sb CheckSandbox = c.B
	if c.Sandbox != nil {
		sb = c.Sandbox
	}
	id, err := sb.StartCheck(ctx)
	if err != nil {
		return nil, fmt.Errorf("pool %s: start a check sandbox: %w", c.Cfg.Name, err)
	}
	defer func() {
		if err := sb.Terminate(context.WithoutCancel(ctx), id); err != nil {
			logx.For("pool").Warn("stop the check sandbox", "pool", c.Cfg.Name, "id", id, "err", err)
		}
	}()
	if st, ok := sb.(binaryStager); ok {
		if err := st.StageBinary(ctx, id, bin); err != nil {
			return nil, err
		}
	}
	exec := func(ctx context.Context, argv []string) (int, string, error) {
		var out lockedBuf
		code, err := sb.Exec(ctx, id, argv, pool.ExecOpts{Stdout: &out, Stderr: &out})
		return code, out.String(), err
	}
	gpu := c.Cfg.WorkerGPU != "" || c.Cfg.GPU != ""
	return runChecks(ctx, exec, probes(bin, gpu, pf, sb.Volume())), nil
}

// lockedBuf takes stdout and stderr, which are copied at once.
type lockedBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// WriteChecks prints one ✓ or ✗ line a check, a failed one with what it
// printed and its fix. It reports whether every check passed.
func WriteChecks(w io.Writer, cs []Check) bool {
	ok := true
	for _, c := range cs {
		if c.OK {
			fmt.Fprintf(w, "✓ %s\n", c.Name)
			continue
		}
		ok = false
		fmt.Fprintf(w, "✗ %s", c.Name)
		if c.Detail != "" {
			fmt.Fprintf(w, ": %s", c.Detail)
		}
		fmt.Fprintf(w, "\n    fix: %s\n", c.Fix)
	}
	return ok
}

// ErrCheckFailed is a check run with at least one ✗.
var ErrCheckFailed = errors.New("pool check: a check failed")

// ParseCheckArgs reads check's flags: --import mod, --path p and --write
// dir, each as often as needed.
func ParseCheckArgs(args []string) (pool.Preflight, error) {
	var pf pool.Preflight
	fs := flag.NewFlagSet("pool check", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Func("import", "a Python module the units import", func(v string) error { pf.Imports = append(pf.Imports, v); return nil })
	fs.Func("path", "a path the units need", func(v string) error { pf.Paths = append(pf.Paths, v); return nil })
	fs.Func("write", "a directory the units write in", func(v string) error { pf.Writes = append(pf.Writes, v); return nil })
	if err := fs.Parse(args); err != nil {
		return pf, fmt.Errorf("pool check: %w", err)
	}
	if fs.NArg() > 0 {
		return pf, fmt.Errorf("pool check: unexpected %q", fs.Arg(0))
	}
	return pf, pf.Validate()
}
