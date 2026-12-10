package poolctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

// Index reads every agent's status through the hub in one exec, marks as
// lost the unfinished agents whose sandbox no longer runs, and keeps a
// copy in index.json for `lattice ls` and the overview.
func (c *Ctl) Index(ctx context.Context) ([]pool.Status, error) { return c.index(ctx, c.reloadHub) }

// IndexFresh is Index on a view of the volume reloaded now, however recent
// the last reload on this machine: Index within reloadGap of another read
// answers from the same view, which a second look must not.
func (c *Ctl) IndexFresh(ctx context.Context) ([]pool.Status, error) {
	return c.index(ctx, c.forceReloadHub)
}

func (c *Ctl) index(ctx context.Context, reload func(context.Context) error) (_ []pool.Status, err error) {
	if c.hub == "" || c.hubBin == "" {
		return nil, errors.New("pool: Index before Up")
	}
	renewed := false
	defer func() {
		if err != nil && !renewed {
			c.extendKnown(ctx) // a failed read must not let the boxes in use expire
		}
	}()
	if err := reload(ctx); err != nil {
		return nil, err
	}
	out, err := c.hubExec(ctx, c.hubBin, "pod", "index")
	if err != nil {
		return nil, err
	}
	var reply struct {
		Pods []struct {
			Box     string    `json:"box"`
			Updated time.Time `json:"updated"`
			Mem     pool.Mem  `json:"mem"`
		} `json:"pods"`
		Agents []pool.Status `json:"agents"`
	}
	if err := json.Unmarshal(out, &reply); err != nil {
		return nil, fmt.Errorf("pool: parse index: %w", err)
	}
	all := reply.Agents
	reg, err := c.Registry()
	if err != nil {
		return nil, err
	}
	sts := Mine(all, c.Cfg.Name, reg)
	running, err := c.Running(ctx)
	if err != nil {
		return nil, err
	}
	c.extendLeases(ctx, reg, running)
	renewed = true
	sts = c.carryOver(sts, reg, running)
	MarkLost(sts, reg, running)
	sts = append(sts, Silent(c.Cfg.Name, sts, reg, running, time.Now())...)
	fresh := make(map[string]bool, len(reply.Pods))
	for _, pd := range reply.Pods {
		fresh[pd.Box] = time.Since(pd.Updated) < freshPod
	}
	if dead := c.deadWorkers(reg, running, fresh, time.Now()); len(dead) > 0 {
		c.prune(ctx, dead)
	}
	pool.SortForView(sts)
	c.mu.Lock()
	c.ready = make(map[string]time.Time, len(reply.Pods))
	c.mem = make(map[string]pool.Mem, len(reply.Pods))
	for _, pd := range reply.Pods {
		c.ready[pd.Box] = pd.Updated
		c.mem[pd.Box] = pd.Mem
	}
	c.running = running
	c.last = make(map[string]string, len(sts))
	for _, st := range sts {
		c.last[st.Name] = st.Sandbox
	}
	c.mu.Unlock()
	return sts, c.saveIndex(sts)
}

// Mine keeps the statuses of this pool's agents whose box boxes.json
// still lists: pools may share a volume, and the files of removed boxes or
// a finished campaign stay there as history.
func Mine(all []pool.Status, poolName string, reg Registry) []pool.Status {
	var out []pool.Status
	for _, st := range all {
		if _, ok := reg.Boxes[st.Sandbox]; ok && st.Pool == poolName {
			out = append(out, st)
		}
	}
	return out
}

// MarkLost turns an unfinished agent whose box is not running into Lost.
func MarkLost(sts []pool.Status, reg Registry, running map[string]bool) {
	for i, st := range sts {
		if st.Finished() {
			continue
		}
		if b, ok := reg.Boxes[st.Sandbox]; ok && !running[b.ID] {
			sts[i].State = pool.Lost
		}
	}
}

// silentAfter is how old a box must be before its silence counts: a pod
// writes its first status within seconds of starting.
const silentAfter = 30 * time.Second

// Silent is a Lost status for each agent of a fixed box that ended, or
// never came up, without its pod writing any status at all.
func Silent(poolName string, sts []pool.Status, reg Registry, running map[string]bool, now time.Time) []pool.Status {
	reported := map[string]bool{}
	for _, st := range sts {
		reported[st.Sandbox] = true
	}
	var out []pool.Status
	for box, b := range reg.Boxes {
		if running[b.ID] || reported[box] || now.Sub(b.Created) < silentAfter {
			continue
		}
		for _, a := range b.Agents {
			out = append(out, pool.Status{Name: a, Pool: poolName, Sandbox: box, State: pool.Lost, Since: b.Created, Updated: now, Line: "the sandbox ended before its pod wrote a status"})
		}
	}
	return out
}

func (c *Ctl) saveIndex(sts []pool.Status) error {
	b, err := json.MarshalIndent(sts, "", "  ")
	if err != nil {
		return fmt.Errorf("encode index: %w", err)
	}
	if err := os.MkdirAll(c.Dir, 0o755); err != nil {
		return fmt.Errorf("make %s: %w", c.Dir, err)
	}
	p := filepath.Join(c.Dir, "index.json")
	if err := os.WriteFile(p+".tmp", b, 0o644); err != nil {
		return fmt.Errorf("write index: %w", err)
	}
	if err := os.Rename(p+".tmp", p); err != nil {
		return fmt.Errorf("write index: %w", err)
	}
	return nil
}

// RouteMail reloads the volume in each sandbox that has unread mail, so
// its pod sees messages other sandboxes wrote. It returns the agents
// whose sandboxes were reloaded; on a volume that needs no refresh, none.
func (c *Ctl) RouteMail(ctx context.Context) ([]string, error) {
	if !c.B.Volume().NeedsRefresh {
		return nil, nil
	}
	out, err := c.hubExec(ctx, c.hubBin, "pod", "pending")
	if err != nil {
		return nil, err
	}
	reg, err := c.Registry()
	if err != nil {
		return nil, err
	}
	var done []string
	reloaded := map[string]bool{}
	for agent := range strings.FieldsSeq(string(out)) {
		_, b, ok := reg.BoxOf(agent)
		if !ok || reloaded[b.ID] {
			continue
		}
		if err := c.B.Refresh(ctx, b.ID); err != nil {
			return done, err
		}
		reloaded[b.ID] = true
		done = append(done, agent)
	}
	return done, nil
}

// boxID is the sandbox running agent: from boxes.json for a fixed agent,
// else from the last index (an agent assigned to a worker pod).
func (c *Ctl) boxID(agent string) (string, error) {
	if strings.TrimSpace(agent) == "" {
		return "", noAgent(c.Cfg.Name, agent, nil)
	}
	reg, err := c.Registry()
	if err != nil {
		return "", err
	}
	if _, b, ok := reg.BoxOf(agent); ok {
		return b.ID, nil
	}
	c.mu.Lock()
	box, ok := c.last[agent]
	c.mu.Unlock()
	if _, listed := reg.Boxes[box]; !listed {
		ok = false // not seen, or said (Know) to be in a pod boxes.json no longer lists: the index decides
	}
	reindex := c.reindex
	if reindex == nil {
		reindex = func(ctx context.Context) error { _, err := c.Index(ctx); return err }
	}
	for try := 0; !ok && try < 2; try++ { // a miss refreshes the index, twice: one read can be torn
		if err := reindex(context.Background()); err != nil { //nolint:contextcheck // a lookup refreshes the index on a miss
			return "", err
		}
		c.mu.Lock()
		box, ok = c.last[agent]
		c.mu.Unlock()
	}
	if b, found := reg.Boxes[box]; ok && found {
		return b.ID, nil
	}
	return "", noAgent(c.Cfg.Name, agent, c.knownAgents(reg))
}

// Know records that agent runs in box, as a campaign's log has it, so
// finding its sandbox needs no index: the hub's index misses a running
// agent whenever the hub's view of the volume is behind. A box that
// boxes.json does not list is still no agent.
func (c *Ctl) Know(agent, box string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.last == nil {
		c.last = map[string]string{}
	}
	c.last[agent] = box
}

// Send puts text in the agent's inbox from inside its own sandbox, so the
// pod delivers it on its next tick without a volume reload.
func (c *Ctl) Send(ctx context.Context, from, agent, text string) error {
	id, err := c.boxID(agent)
	if err != nil {
		return err
	}
	var errb strings.Builder
	argv := podEnv(c.B.Volume(), []string{"lattice", "pod", "mail", "--from", from, agent, text})
	code, err := c.B.Exec(ctx, id, argv, pool.ExecOpts{Stderr: &errb})
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("pool: send to %s: exit %d: %s", agent, code, strings.TrimSpace(errb.String()))
	}
	return nil
}

// Note appends text to the file at path in agent's sandbox, whose folder
// must already exist (it is the agent's own; a folder made here would be
// root's). A headless agent reads no typed input, so a campaign steers its
// units with a file they are told to read.
func (c *Ctl) Note(ctx context.Context, agent, path, text string) error {
	id, err := c.boxID(agent)
	if err != nil {
		return err
	}
	path, vol := noteTarget(c.B.Volume(), path)
	var errb strings.Builder
	script := appendScript(vol, `d=$(dirname "$1"); [ -d "$d" ] || { echo "no folder $d yet" >&2; exit 3; }; `)
	code, err := c.B.Exec(ctx, id, []string{"sh", "-c", script, "note", path}, pool.ExecOpts{Stdin: strings.NewReader(text), Stderr: &errb})
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("pool: note to %s: exit %d: %s", agent, code, strings.TrimSpace(errb.String()))
	}
	return nil
}

// Peek returns the agent's screen.
func (c *Ctl) Peek(ctx context.Context, agent string) (string, error) {
	id, err := c.boxID(agent)
	if err != nil {
		return "", err
	}
	var out, errb strings.Builder
	code, err := c.B.Exec(ctx, id, []string{"tmux", "-S", pool.Socket, "capture-pane", "-p", "-J", "-t", "=" + agent + ":"}, pool.ExecOpts{Stdout: &out, Stderr: &errb})
	if err != nil {
		return "", err
	}
	if code != 0 {
		return "", fmt.Errorf("pool: peek %s: %s", agent, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

// StopAgent ends one agent in sandbox id by closing its tmux session; the
// pod then records it as failed. Other agents in the sandbox run on.
func (c *Ctl) StopAgent(ctx context.Context, id, agent string) error {
	var errb strings.Builder
	code, err := c.B.Exec(ctx, id, []string{"tmux", "-S", pool.Socket, "kill-session", "-t", "=" + agent}, pool.ExecOpts{Stderr: &errb})
	if err != nil {
		return err
	}
	if code != 0 && !strings.Contains(errb.String(), "can't find session") {
		return fmt.Errorf("pool: stop %s: %s", agent, strings.TrimSpace(errb.String()))
	}
	return nil
}

// Attach joins the agent's tmux session over a PTY exec. The tmux detach
// key (C-b d) ends it; the agent runs on.
func (c *Ctl) Attach(ctx context.Context, agent string, in io.Reader, out io.Writer) (int, error) {
	id, err := c.boxID(agent)
	if err != nil {
		return -1, err
	}
	argv := []string{"env", "TERM=xterm-256color", "tmux", "-S", pool.Socket, "attach-session", "-t", "=" + agent}
	return c.B.Exec(ctx, id, argv, pool.ExecOpts{PTY: true, Stdin: in, Stdout: out})
}

// Remove terminates the boxes running these agents that still run and
// drops them from boxes.json. A box shared with other agents goes too.
func (c *Ctl) Remove(ctx context.Context, agents []string) ([]string, error) {
	reg, err := c.Registry()
	if err != nil {
		return nil, err
	}
	running, err := c.B.Running(ctx)
	if err != nil {
		return nil, err
	}
	var stopped, removed []string
	for _, a := range agents {
		name, b, ok := reg.BoxOf(a)
		if !ok {
			continue
		}
		if running[b.ID] {
			if err := c.B.Terminate(ctx, b.ID); err != nil {
				return stopped, err
			}
			stopped = append(stopped, name)
		}
		removed = append(removed, name)
	}
	_, err = c.dropBoxes(ctx, removed)
	return stopped, err
}

// Down terminates every running sandbox of the pool, the hub included,
// and empties boxes.json. The volume and its files stay.
func (c *Ctl) Down(ctx context.Context) (int, error) {
	running, err := c.Running(ctx)
	if err != nil {
		return 0, err
	}
	n, err := c.terminate(ctx, slices.Collect(maps.Keys(running)))
	if serr := c.resetRegistry(ctx); serr != nil {
		err = errors.Join(err, serr)
	}
	c.hub, c.bin, c.hubBin = "", "", ""
	return n, err
}

// StopIdleHub stops the pool's hub when no other sandbox of the pool
// runs: nothing is using the volume through it, and the next campaign or
// command starts a new one. Other sandboxes, a teammate's on a shared
// workspace included, keep it up. Pods stopped a moment ago take a few
// seconds to end, so it looks again for up to wait. It reports whether it
// stopped one.
func (c *Ctl) StopIdleHub(ctx context.Context, wait time.Duration) (bool, error) {
	deadline := time.Now().Add(wait)
	for {
		hubs, busy, err := c.B.Idle(ctx)
		if err != nil || len(hubs) == 0 {
			return false, err
		}
		if !busy {
			return c.stopHubs(ctx, hubs)
		}
		if time.Now().After(deadline) {
			return false, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
}

func (c *Ctl) stopHubs(ctx context.Context, hubs []string) (bool, error) {
	n, err := c.terminate(ctx, hubs)
	c.hub, c.bin, c.hubBin = "", "", ""
	return n > 0, err
}

// Wait polls the index until every listed agent has finished or ctx ends,
// calling seen after each poll.
func (c *Ctl) Wait(ctx context.Context, every time.Duration, seen func([]pool.Status) bool) error {
	for {
		sts, err := c.Index(ctx)
		if err != nil {
			return err
		}
		if seen(sts) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(every):
		}
	}
}

// Put copies a local file onto the volume through the hub.
func (c *Ctl) Put(ctx context.Context, local, path string) error {
	return c.B.Put(ctx, c.hub, local, path)
}

// Get copies a file off the volume through the hub, after a reload so it
// is the latest committed copy.
func (c *Ctl) Get(ctx context.Context, path, local string) error {
	if err := c.reloadHub(ctx); err != nil {
		return err
	}
	return c.B.Get(ctx, c.hub, path, local)
}

// Exec runs argv in the agent's sandbox, as root, and returns its exit code.
func (c *Ctl) Exec(ctx context.Context, agent string, argv []string, stdout, stderr io.Writer) (int, error) {
	id, err := c.boxID(agent)
	if err != nil {
		return -1, err
	}
	return c.B.Exec(ctx, id, argv, pool.ExecOpts{Stdout: stdout, Stderr: stderr})
}

// carryOver keeps the last statuses of a running box whose pod file was
// missing from this read: a read can land between a pod's write and its
// rename (seen once in 400 reads at 50 boxes, S2), and a running box has
// not lost its agents.
func (c *Ctl) carryOver(sts []pool.Status, reg Registry, running map[string]bool) []pool.Status {
	byBox := map[string][]pool.Status{}
	for _, st := range sts {
		byBox[st.Sandbox] = append(byBox[st.Sandbox], st)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for box, prev := range c.byBox {
		if b, ok := reg.Boxes[box]; ok && running[b.ID] && len(byBox[box]) == 0 {
			sts = append(sts, prev...)
			byBox[box] = prev
		}
	}
	c.byBox = byBox
	return sts
}
