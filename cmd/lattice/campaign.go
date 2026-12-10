package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/companion"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/pool"
	"github.com/actava-ai/lattice/internal/poolctl"
)

const campaignUsage = `usage: lattice campaign <command> (lattice as a pool's orchestrator)
  run <file> [--id ID] [--admiral NAME] [--every 5s]
                                      start a campaign: units with needs, retries and budgets, run in
                                      worker pods of the file's [campaign] pool until every unit ends
  resume <id> [--every 5s]            a paused campaign starts attempts again; one no runner drives is
                                      picked up again from its log (after a restart or a stopped runner)
  status <id> [--json]                units by state, spend, cost of a unit and pace, paused or ceiling, findings
  view <id> [--once WxH [--open UNIT]]
                                      the campaign's grid: progress, failed units, findings, any unit's
                                      work; --once prints one frame of that size, --open with a unit open
  stop <id>                           stop scheduling and stop the campaign's worker pods
  pause <id>                          start no new attempts; running ones go on to their end
  scale <id> <n|+n|-n>                at most n attempts running at once (0: no ceiling of its own);
                                      +n and -n move it; lowering it ends no running attempt
  send <id> <unit> <text...>          a note for the unit's running agent: added to its steer.md, which
                                      it reads each time it updates summary.md. Units run headless
                                      (claude -p, codex exec) and read no typed input, so this is not
                                      instant, and a shell unit reads nothing
  retry <id> (<unit>... | --hollow | --failed) [--note "text"] [--force]
                                      run a failed unit, or one that ended without a result, once more;
                                      --note is added to its steer.md (a unit without a result gets a
                                      default note), --force runs a unit that left a result again; with
                                      no runner driving the campaign it starts one, as resume does.
                                      e.g. lattice campaign retry c1206-0930 --hollow
  findings <id> [--all]               the findings that stand, one a line (★ flagged high, ⚠ blocker);
                                      --all adds those superseded, retracted or dismissed, with why
  dismiss <id> <finding> <why...>     take a finding of a running campaign off its agents' board, for one
                                      judged wrong or a blocker fixed; the reason says which
  restore <id> <finding> [why...]     put a dismissed finding back on the board; <finding> is the id the
                                      board shows, such as g1zero-003/2
  ls                                  campaigns on this machine
  results <id> [unit] [--fetch]       its report and each unit's answer, brought home when it ended
                                      (--fetch reads them off the volume again); with a unit, that one's in full`

var campaignCmds = map[string]func(ctx context.Context, args []string) error{
	"run":      campaignRun,
	"resume":   campaignResume,
	"status":   campaignStatus,
	"view":     campaignView,
	"stop":     campaignStop,
	"pause":    campaignPause,
	"scale":    campaignScale,
	"send":     campaignSend,
	"retry":    campaignRetry,
	"findings": campaignFindings,
	"dismiss":  campaignDismiss,
	"restore":  campaignRestore,
	"ls":       campaignLs,
	"results":  campaignResults,
}

func cmdCampaign(args []string) error {
	if campaignCmds[args[0]] == nil {
		return campaignGroup.unknown(args)
	}
	if args[0] != "ls" && (len(args) < 2 || strings.HasPrefix(args[1], "-")) {
		what := "the campaign id"
		if args[0] == "run" {
			what = "the campaign file"
		}
		return campaignGroup.misuse(args[0], args[1:], usageWhy(what+" comes first"))
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	return campaignGroup.misuse(args[0], args[1:], campaignCmds[args[0]](ctx, args[1:]))
}

// loadCampaign reads campaign id's copy of its file.
func loadCampaign(id string) (campaign.Spec, campaign.Log, error) {
	return campaign.Load(logx.Home(), id)
}

func campaignRun(ctx context.Context, args []string) error {
	fs := quietFlags("campaign run")
	id := fs.String("id", "c"+time.Now().Format("0102-1504"), "campaign id")
	every := fs.Duration("every", 5*time.Second, "time between polls")
	owner := fs.String("admiral", "", "the admiral to report the campaign's end to (default: the grid it is started in, else main)")
	file, rest := "", args
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		file, rest = rest[0], rest[1:]
	}
	switch err := parseFlags(fs, rest); {
	case file == "":
		return usageWhy("the campaign file comes first")
	case err != nil:
		return err
	case !pool.ValidName(*id) || len(*id) > 20:
		return usageWhy(fmt.Sprintf("--id %q: want lowercase letters, digits and -, starting with a letter, at most 20 characters", *id))
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return fmt.Errorf("campaign: %w", err)
	}
	spec, err := campaign.Parse(string(b))
	if err != nil {
		return err
	}
	dir := campaign.Dir(logx.Home(), *id)
	if _, err := os.Stat(dir); err == nil {
		return fmt.Errorf("campaign %s exists: lattice campaign resume %s", *id, *id)
	}
	if *owner == "" {
		*owner = gridAdmiralHere()
	}
	if err := preflight(ctx, spec, *id, *owner); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("campaign: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "campaign.toml"), b, 0o644); err != nil {
		return fmt.Errorf("campaign: %w", err)
	}
	if err := campaign.SetOwner(logx.Home(), *id, *owner); err != nil {
		return err
	}
	fmt.Printf("campaign %s: started; watch it with lattice campaign view %s\n", *id, *id)
	return drive(ctx, *id, *every)
}

func campaignResume(ctx context.Context, args []string) error {
	fs := quietFlags("campaign resume")
	every := fs.Duration("every", 5*time.Second, "time between polls")
	if len(args) == 0 {
		return oneID(args)
	}
	if err := parseFlags(fs, args[1:]); err != nil {
		return err
	}
	id, home := args[0], logx.Home()
	if _, _, err := loadCampaign(id); err != nil {
		return err
	}
	if campaign.RunnerAlive(home, id) { // one verb for both: a runner is there, so it was paused
		return printed(campaign.Unpause(home, id))
	}
	if err := unpause(home, id); err != nil {
		return err
	}
	return drive(ctx, id, *every)
}

// openCampaign loads campaign id and connects to its pool.
func openCampaign(ctx context.Context, id string) (campaign.Spec, campaign.Log, *poolctl.Ctl, error) {
	spec, log, err := loadCampaign(id)
	if err != nil {
		return spec, log, nil, err
	}
	cfg, err := campaignPoolConfig(spec)
	if err != nil {
		return spec, log, nil, err
	}
	c, err := poolctl.New(ctx, cfg, logx.Home())
	return spec, log, c, err
}

// podSlots is the most agents one worker pod takes: the campaign's own
// slots, else one per GPU on a pool with worker_gpu (worker_slots),
// else a ceiling that memory decides below.
func podSlots(campaignSlots int, cfg pool.Config) int {
	switch {
	case campaignSlots > 0:
		return campaignSlots
	case cfg.WorkerGPU != "":
		return cfg.WorkerSlots
	}
	return max(cfg.PerSandbox, cfg.WorkerSlots)
}

// runner builds campaign id's runner over its pool; with local, also over
// the laptop's box when the campaign or its pool allows one.
// stop ends that box and must be called when the runner is done.
func runner(ctx context.Context, id string, local bool) (r *campaign.Runner, c *poolctl.Ctl, stop func(), err error) {
	spec, log, c, err := openCampaign(ctx, id)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := needAccount(spec, signedIn()); err != nil { // before Modal is touched
		c.Close()
		return nil, nil, nil, err
	}
	bin, err := up(ctx, c)
	if err != nil {
		c.Close()
		return nil, nil, nil, err
	}
	cfg := c.Cfg
	slots, pods := podSlots(spec.Slots, cfg), spec.Pods
	if pods == 0 {
		pods = max(1, cfg.Max-1) // the hub takes one container
	}
	remote := newCampaignPool(c, id, bin)
	r = &campaign.Runner{ID: id, Spec: spec, Log: log, Pool: remote, Slots: slots, MaxPods: pods,
		PodMiB: cfg.WorkerMemory, AgentMiB: cfg.AgentMiB, MaxRunning: cfg.MaxRunning, Out: os.Stdout,
		AccountsHome: logx.Home(), OnStall: func(unit, text string) { reportStall(id, unit, text) }}
	if !c.B.Volume().Rename {
		r.UnitsLocal = pool.LocalUnits // the pod mirrors each unit's local folder to the volume
	}
	watchRunner(r, c)
	stop = func() {}
	acctEnv, err := useAccounts(ctx, r, c)
	if err != nil {
		c.Close()
		return nil, nil, nil, err
	}
	n := cfg.LocalAgents
	if spec.Local != nil {
		n = *spec.Local
	}
	if local && n != 0 && spec.UsesCodex() {
		if _, err := companion.Find(codexSpec); err != nil {
			c.Close()
			return nil, nil, nil, errors.New(`this campaign runs units on Codex and may use this machine, but codex is not installed here: npm install -g @openai/codex, or set local = "off" in the campaign`)
		}
	}
	if local && n != 0 {
		vol := volumeIO{
			put: func(ctx context.Context, tgz []byte) error { return c.PutTree(ctx, tgz, pool.Root) },
			get: func(ctx context.Context, since time.Time) ([]byte, error) { return c.PullTree(ctx, id, since) },
		}
		lane, err := startLocal(ctx, logx.Home(), id, localSlots(n), cfg.AgentMiB, cfg.LocalReserveMiB, vol, acctEnv)
		if err != nil {
			c.Close()
			return nil, nil, nil, err
		}
		r.Pool, r.LocalRoot, stop = &lanePool{remote: remote, local: lane}, lane.root, lane.stop
	}
	if err := r.Load(); err != nil {
		stop()
		c.Close()
		return nil, nil, nil, err
	}
	return r, c, stop, nil
}

// drive runs the campaign's loop until it finishes, is stopped, or ctx
// ends (the campaign then waits, its pods running, for a resume).
func drive(ctx context.Context, id string, every time.Duration) error {
	release, err := campaign.HoldRunner(logx.Home(), id) // one runner a campaign: resume knows one is there
	if err != nil {
		return err
	}
	defer release()
	r, c, stop, err := runner(ctx, id, true)
	if err != nil {
		startFailed(id, err)
		return err
	}
	defer c.Close()
	defer stop()
	if c.B.Volume().Relay { // a new hub's store starts empty: the earlier hour's results go back first
		if n, err := restoreOnHub(ctx, c, logx.Home(), id); err != nil {
			fmt.Fprintln(os.Stderr, "lattice campaign: put the results that came home back on the hub:", err)
		} else if n > 0 {
			fmt.Printf("campaign %s: %d files from earlier results put back on the pool's hub\n", id, n)
		}
	}
	hub, known := c.HubStarted()
	startHour(r, c.Cfg, hub, known, os.Stdout)
	for {
		done, err := r.Step(ctx)
		if err != nil && ctx.Err() == nil {
			fmt.Fprintln(os.Stderr, "lattice campaign:", err)
		}
		if done {
			err := r.Finish(context.WithoutCancel(ctx))
			endCampaign(context.WithoutCancel(ctx), c, r)
			return err
		}
		select {
		case <-ctx.Done():
			fmt.Printf("campaign %s: left running; lattice campaign resume %s\n", id, id)
			return nil
		case <-time.After(every):
		}
	}
}

// startFailed records that campaign id's runner could not start, and why,
// so the campaign reads "runner stopped" rather than running with nothing
// driving it. An id with no campaign gets nothing.
func startFailed(id string, cause error) {
	dir := campaign.Dir(logx.Home(), id)
	if _, err := os.Stat(filepath.Join(dir, "campaign.toml")); err != nil {
		return
	}
	log := campaign.Log{Path: filepath.Join(dir, "state.jsonl")}
	if err := log.Append(campaign.Event{At: time.Now().UTC(), Ev: campaign.EvEnded, Note: cause.Error()}); err != nil {
		fmt.Fprintln(os.Stderr, "lattice campaign:", err)
	}
}

// campaignPool is poolctl seen by the runner: boxes by name, the
// binary bound, workers named after the campaign.
type campaignPool struct {
	c   *poolctl.Ctl
	id  string
	bin string

	// What Publish puts on the volume and from where; the
	// laptop's mirror of the campaign's feed is under root.
	root    string
	putFile func(ctx context.Context, data []byte, path string) error
	putNew  func(ctx context.Context, tgz []byte, dir string) error // leaves files already there alone
	units   []byte                                                  // the units file last put on the volume
	pushed  map[string]fileSig                                      // the change records last put there
}

func (p *campaignPool) Index(ctx context.Context) ([]pool.Status, error) { return p.c.Index(ctx) }
func (p *campaignPool) IndexFresh(ctx context.Context) ([]pool.Status, error) {
	return p.c.IndexFresh(ctx)
}
func (p *campaignPool) Ready() map[string]time.Time { return p.c.Ready() }
func (p *campaignPool) Live(box string) bool        { return p.c.Live(box) }
func (p *campaignPool) RouteMail(ctx context.Context) error {
	_, err := p.c.RouteMail(ctx)
	return err
}

func (p *campaignPool) Workers() map[string]int {
	reg, err := p.c.Registry()
	if err != nil {
		return nil
	}
	out := map[string]int{}
	for name, b := range reg.Workers(p.id) {
		out[name] = b.Slots
	}
	return out
}

func (p *campaignPool) StartWorkers(ctx context.Context, first, n, slots, agentMiB int) ([]string, error) {
	return p.c.StartWorkers(ctx, p.bin, p.id, first, n, slots, agentMiB)
}

func (p *campaignPool) Mem() map[string]pool.Mem { return p.c.Mem() }

// Sync refreshes the busy worker pods' view of the volume.
func (p *campaignPool) Sync(ctx context.Context, boxes []string) error {
	_, err := p.c.Refresh(ctx, boxes)
	return err
}

func (p *campaignPool) Assign(ctx context.Context, box string, agents []pool.Agent, reload bool) error {
	reg, err := p.c.Registry()
	if err != nil {
		return err
	}
	b, ok := reg.Boxes[box]
	if !ok {
		return fmt.Errorf("assign: no box %s", box)
	}
	if reload {
		if err := p.c.ReloadBox(ctx, b.ID); err != nil {
			return fmt.Errorf("assign to %s: %w (the units wait for the next round)", box, err)
		}
	}
	return p.c.Assign(ctx, b.ID, agents)
}

func (p *campaignPool) RemoveBoxes(ctx context.Context, boxes []string) (int, error) {
	return p.c.RemoveBoxes(ctx, boxes)
}

func campaignStop(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return oneID(args)
	}
	r, c, _, err := runner(ctx, args[0], false) // the running campaign's process ends its own local box
	if err != nil {
		return err
	}
	defer c.Close()
	if err := r.Log.Append(campaign.Event{At: time.Now().UTC(), Ev: campaign.EvStopped}); err != nil {
		return err
	}
	r.State().Apply(campaign.Event{Ev: campaign.EvStopped})
	return r.Finish(ctx)
}
