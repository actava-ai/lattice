package e2bx

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/actava-ai/lattice/internal/pool"
)

// podBin is where a pod runs lattice from: local disk, fetched from the
// store at start.
const podBin = "/usr/local/bin/lattice"

// The variables a pod's start line reads the store from; it drops them
// before `lattice pod run`, so no agent inherits them.
const (
	storeURLEnv     = "LATTICE_STORE_URL"
	storeTrafficEnv = "LATTICE_STORE_TRAFFIC"
)

// run runs argv in e and fails on a non-zero exit, with its stderr.
func (p *Pool) run(ctx context.Context, e envd, argv []string, env map[string]string) error {
	var errb strings.Builder
	code, err := p.c.exec(ctx, e, argv, env, execIO{stderr: &errb})
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("%s exited %d: %s", argv[0], code, strings.TrimSpace(errb.String()))
	}
	return nil
}

// relPath is a path under /lattice as the store names it.
func relPath(p string) (string, error) {
	rel, ok := strings.CutPrefix(p, pool.Root+"/")
	if !ok || rel == "" {
		return "", fmt.Errorf("%s is not under %s", p, pool.Root)
	}
	return rel, nil
}

// fetchLine is the shell line that fetches bin from the store to dst and
// makes it executable; the store's address and tokens come from the
// environment (storeURLEnv, pool.StoreTokenEnv, storeTrafficEnv), never
// the command line.
func fetchLine(bin, dst string, traffic bool) (string, error) {
	rel, err := relPath(bin)
	if err != nil {
		return "", err
	}
	hdr := ""
	if traffic {
		hdr = ` -H "` + TrafficHeader + `: $` + storeTrafficEnv + `"`
	}
	q := url.Values{"path": {rel}}.Encode()
	return `curl -fsS --retry 5 --retry-connrefused -H "Authorization: Bearer $` + pool.StoreTokenEnv + `"` + hdr +
		` -o ` + shellQuote(dst) + ` "$` + storeURLEnv + `/v1/file?` + q + `" && chmod 755 ` + shellQuote(dst), nil
}

// podCommand is what starts a pod: its binary fetched from the store to
// local disk, then `lattice pod run` without the store's variables.
func podCommand(bin string, traffic bool) (string, error) {
	fetch, err := fetchLine(bin, podBin, traffic)
	if err != nil {
		return "", err
	}
	return fetch + " && exec env -u " + pool.StoreTokenEnv + " -u " + storeTrafficEnv + " -u " + storeURLEnv + " " + podBin + " pod run", nil
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// storeEnv is the store's address and tokens, for a start line to read.
func storeEnv(ref *pool.StoreRef) map[string]string {
	env := map[string]string{storeURLEnv: ref.URL, pool.StoreTokenEnv: ref.Token}
	if t := ref.Headers[TrafficHeader]; t != "" {
		env[storeTrafficEnv] = t
	}
	return env
}

// envSize is what env takes in a request: each name and value with its
// quotes, colon and comma, as JSON writes them, give or take escapes.
func envSize(env map[string]string) int {
	n := 0
	for k, v := range env {
		n += len(k) + len(v) + 6
	}
	return n
}

// StartPod starts a sandbox for s: a create (the cells' variables in its
// environment), then, as root, a detached start of the pod: its binary
// fetched from the hub's store, then `lattice pod run` with the spec,
// which now names the store, in its environment. The spec goes to the
// pod's process alone, not the sandbox's environment: it holds the
// store's token.
func (p *Pool) StartPod(ctx context.Context, name string, s pool.PodStart) (string, error) {
	hub, err := p.knownHub(ctx)
	if err != nil {
		return "", err
	}
	var sp pool.Spec
	if err := json.Unmarshal(s.Spec, &sp); err != nil {
		return "", fmt.Errorf("pool %s: box %s: its spec: %w", p.Cfg.Name, name, err)
	}
	sp.Store = hub.store()
	specJSON, err := json.Marshal(sp)
	if err != nil {
		return "", fmt.Errorf("pool %s: box %s: its spec: %w", p.Cfg.Name, name, err)
	}
	cmd, err := podCommand(s.Bin, sp.Store.Headers[TrafficHeader] != "")
	if err != nil {
		return "", fmt.Errorf("pool %s: box %s: %w", p.Cfg.Name, name, err)
	}
	p.mu.Lock()
	cells := maps.Clone(p.cellEnv)
	p.mu.Unlock()
	penv := maps.Clone(cells)
	if penv == nil {
		penv = map[string]string{}
	}
	maps.Copy(penv, storeEnv(sp.Store))
	penv[pool.SpecEnv] = string(specJSON)
	if n := envSize(penv); n > MaxEnv {
		return "", fmt.Errorf("pool %s: box %s: its spec and the cells' variables are %d KiB, more than the %d KiB a pod's environment holds: put fewer agents in one sandbox", p.Cfg.Name, name, n>>10, MaxEnv>>10)
	}
	cpu, mem := s.CPU, s.MemoryMiB
	if cpu <= 0 {
		cpu = p.Cfg.CPU
	}
	if mem <= 0 {
		mem = p.Cfg.Memory
	}
	return p.createAnd(ctx, spec{name: name, role: "pod", env: cells, cpu: cpu, mem: mem}, func(id string) error {
		e, err := p.envdOf(ctx, id)
		if err != nil {
			return err
		}
		if _, err := p.c.startDetached(ctx, e, []string{"sh", "-c", cmd}, penv); err != nil {
			return fmt.Errorf("pool %s: start the pod in %s: %w", p.Cfg.Name, name, err)
		}
		return nil
	})
}

// StageBinary puts the lattice binary at bin (its path under /lattice) in
// sandbox id, fetched from the hub's store: a sandbox's /lattice is its own
// disk, so a check sandbox has it only so.
func (p *Pool) StageBinary(ctx context.Context, id, bin string) error {
	hub, err := p.knownHub(ctx)
	if err != nil {
		return err
	}
	ref := hub.store()
	line, err := fetchLine(bin, bin, ref.Headers[TrafficHeader] != "")
	if err != nil {
		return fmt.Errorf("pool %s: %w", p.Cfg.Name, err)
	}
	e, err := p.envdOf(ctx, id)
	if err != nil {
		return err
	}
	if err := p.run(ctx, e, []string{"sh", "-c", `mkdir -p "$(dirname "$0")" && ` + line, bin}, storeEnv(ref)); err != nil {
		return fmt.Errorf("pool %s: fetch %s from the store: %w", p.Cfg.Name, bin, err)
	}
	return nil
}

// Refresh has pod id push what it wrote to the store and pull what others
// wrote: `lattice pod sync`, run in it as root.
func (p *Pool) Refresh(ctx context.Context, id string) error {
	e, err := p.envdOf(ctx, id)
	if err != nil {
		return err
	}
	if err := p.run(ctx, e, []string{podBin, "pod", "sync"}, nil); err != nil {
		return fmt.Errorf("pool %s: sync sandbox %s: %w", p.Cfg.Name, id, err)
	}
	return nil
}

// Put copies a local file to path in sandbox id (envd's file API, as root;
// parents are made, a file there is replaced).
func (p *Pool) Put(ctx context.Context, id, local, path string) error {
	f, err := os.Open(local)
	if err != nil {
		return fmt.Errorf("put %s: %w", local, err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return fmt.Errorf("put %s: %w", local, err)
	}
	e, err := p.envdOf(ctx, id)
	if err != nil {
		return err
	}
	if err := p.c.upload(ctx, e, path, f, fi.Size()); err != nil {
		return fmt.Errorf("put %s to %s: %w", local, path, err)
	}
	return nil
}

// Get copies path in sandbox id to a local file, whole or not at all.
func (p *Pool) Get(ctx context.Context, id, path, local string) error {
	e, err := p.envdOf(ctx, id)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(local), ".e2b-get-*")
	if err != nil {
		return fmt.Errorf("get %s: %w", path, err)
	}
	defer os.Remove(f.Name()) // gone once renamed; else the partial copy
	_, err = p.c.download(ctx, e, path, f)
	if cerr := f.Close(); err == nil && cerr != nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("get %s to %s: %w", path, local, err)
	}
	if err := os.Rename(f.Name(), local); err != nil {
		return fmt.Errorf("get %s to %s: %w", path, local, err)
	}
	return nil
}
