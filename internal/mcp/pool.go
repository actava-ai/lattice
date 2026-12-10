package mcp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/findings"
	"github.com/actava-ai/lattice/internal/pool"
	"github.com/actava-ai/lattice/internal/poolctl"
	"github.com/actava-ai/lattice/internal/prefs"
)

// The pool integration: one admiral tool for agents
// in Modal, Daytona or E2B sandboxes and the campaigns that run them. Reading a campaign's
// log needs no call to the provider; status, findings, send, peek and stop do.
func init() {
	Register(Extension{
		Name:          "pool",
		Tools:         []tool{poolToolDef},
		Call:          func(s *Server, _ string, a args) (string, error) { return s.pool(a) },
		IdentityBound: []string{"lattice_pool"}, // send and stop act on agents
		Instructions: func(text string) string {
			const row = "| Admirals |"
			return strings.Replace(text, row, "| Remote pools | `lattice_pool` (work on Modal, Daytona or E2B: run a campaign when the user asks for pods, sandboxes, Modal, Daytona, E2B or many agents; progress, failures and findings; each account's state and quota; pause, resume, scale, a note to one unit, retry a unit that failed or ended without a result; dismiss or restore a finding; check a pool's image before a campaign; stop ✱) |\n"+row, 1)
		},
		Parity: map[string]string{
			"pool":     "integration: lattice_pool status|send|peek|check; spawn, attach and view are the user's terminal",
			"campaign": "integration: lattice_pool run|resume|results|campaigns|campaign|findings|stop|pause|scale|send|retry|dismiss|restore; view is the user's terminal (lattice grid)",
			"accounts": "integration: lattice_pool accounts (what ls prints: each account's state and quota, read-only); signing in takes a browser or a secret typed by the user, never passed through an admiral, and test, unpark and rm stay the user's",
		},
	})
}

var poolToolDef = tool{"lattice_pool", "Agents in Modal, Daytona or E2B sandboxes (pools) and the campaigns that run units on them. campaigns: every campaign with its progress line; campaign (name=id): its summary, its failed units and its newest findings (open first, flagged high first) (★ the ones flagged high); findings (name=campaign or pool, limit; all=true adds the withdrawn ones, with why); pools: the configured pools; accounts: every signed-in account with its state and how much of its 5-hour and weekly allowance is used, when each resets and how old that reading is (read-only: it makes no call and signs nothing in; an API key shows what lattice spent under it); status (name=pool): agents by state and the ones that need someone; send (name=pool, agent, text): type into a pool agent; peek (name=pool, agent): its screen; check (name=pool, text=\"--import mod --path /p --write /p\", optional): start one worker sandbox from the pool's image and check that the volume is writable, lattice runs, nvidia-smi works on a GPU pool, and each module imports and each path exists; ✓ or ✗ lines with the fix (a few minutes; run it before a campaign that needs more than the image's defaults, or put preflight = { imports = [...], paths = [...], writes = [...] } in [campaign] so run checks first and refuses to start on a ✗); stop (name=campaign id, confirmed=true): stop scheduling and stop its worker pods. Steer a running campaign (each takes hold at its runner's next step, within seconds): pause (name=id): no new attempts start, running ones finish; resume (name=id): starts allowed again, or a runner started when none drives it; scale (name=id, text=\"80\", \"+20\", \"-10\" or \"0\"): at most that many attempts at once, 0 for no ceiling of its own; lowering it ends no running attempt; send (name=campaign id, agent=unit, text): a note added to that unit's steer.md, which its headless agent reads when it next updates summary.md (minutes, not at once; units read no typed input; a done or shell unit cannot be steered). retry (name=id, agent=unit, \"hollow\" or \"failed\", text=note, optional): run a unit that failed or ended without a result once more, or every such unit; the note is added to its steer.md (a unit without a result gets one saying to write summary.md), and a runner is started when none drives the campaign. dismiss (name=campaign id, agent=finding id, text=why): take a finding of a running campaign off its agents' board, for one judged wrong or a blocker fixed; restore (same, text optional) puts a dismissed one back; after either, tell the user which findings and why. run (text=campaign TOML, name=id up to 20 chars, optional): start a campaign on its pool in the background; the user watches it in `lattice grid`; run with name alone resumes one whose orchestrator stopped. results (name=campaign id; agent=unit, optional): what a finished campaign found: its REPORT.md and each unit's answer in one line, or one unit's answer in full, from the copy lattice brings home when it ends; read it, never spawn an agent to fetch results. When a campaign ends you get a report from campaign-<id>: tell the user what it found. Use run, not lattice_spawn, when the user asks for pods, sandboxes, Modal, Daytona, E2B or many agents. Campaign TOML: [campaign] pool (see pools), name (a short name the user's grid shows, lowercase letters, digits and -, up to 16 characters, such as \"lr-sweep\"; always set one), model (haiku, sonnet, opus; default opus), budget_usd (required) and unit_budget_usd as quoted numbers, retries, local (units also run locally, on this machine under the user's own login, by default, while it has free memory; \"off\" keeps a campaign on its pool's sandboxes); worker pods take as many agents as their memory holds; cells work independently unless peers = \"read\" (campaign or unit: they may read each other's work to coordinate; keep it for work that needs it, since cells that read each other converge early); between the two, peers = \"finished\" lets a cell read the results and folders of units that have finished, not running ones, and \"headlines\" shows it every unit's finding headlines, without evidence or folders; blockers and a cell's own findings always show; cells run under the user's own Claude accounts, signed in with lattice accounts, and a campaign with goal units does not start without one (the user's command: ask them to run it, never handle a token); then one [unit.<group>] per kind of work with goal (what that headless Claude agent does; {i} is its number; it writes findings in $LATTICE_UNIT_DIR and may flag one with lattice pod discover --importance high) and count = \"N\" for N such units, or items = [\"A\", \"B\", ...] for one unit per item with {item} in goal as that unit's item (use items, never a list in the goal and \"yours is number {i}\": units miscount); a combining unit has needs = [\"<group>\"] and reads the others with lattice pod gather. Units run Claude. Codex (OpenAI's Codex CLI) only when the user asks for it by name, never by your choice: tool = \"codex\" on [campaign] or a unit (Codex units need an OpenAI account the user signed in with lattice accounts --codex), or tools = [\"claude\", \"codex\"] on a group to alternate its units; codex_model on [campaign] (model stays Claude's); a unit's own model is for its one tool; budgets do not cap Codex units, which report tokens, not dollars. A unit is a full Claude Code session with every permission, like a local one: its own web search and fetch, shell, files and internet, and it may install what it needs (pip, npm); its sandbox starts with bash, Node 22 and Python 3 with numpy and scipy (a pool's own image or setup may differ). Write a goal as the task and what to deliver; never tell units which tools to use or that they lack one. Keep each TOML value on one line (no multi-line strings).", obj([]string{"action"}, map[string]any{
	"action":    map[string]any{"type": "string", "enum": []string{"run", "results", "campaigns", "campaign", "findings", "pools", "accounts", "status", "send", "peek", "check", "stop", "pause", "resume", "scale", "retry", "dismiss", "restore"}},
	"name":      str("a campaign id or a pool name, as the action says"),
	"agent":     str("for send and peek: the pool agent, or with name=campaign id for send, the unit; for dismiss and restore, the finding id; for results: one unit, for its answer in full; for retry: a unit, \"hollow\" or \"failed\". A pool agent is a name status (name=pool) lists, such as gw-001; a unit id such as g1-005 is not one"),
	"text":      str("for send: what to say; for run: the campaign file (TOML); for check: --import mod, --path p and --write /p, each as often as needed; for scale: n, +n or -n; for dismiss: why; for restore: why, optional; for retry: a note for the unit's next attempt, optional"),
	"limit":     map[string]any{"type": "integer", "description": "for findings: how many, newest first (open first, flagged high first) (default 20)"},
	"all":       map[string]any{"type": "boolean", "description": "for findings: true also lists superseded, retracted and dismissed ones, with their status and why"},
	"confirmed": map[string]any{"type": "boolean", "description": "for stop: true, after the user agreed"},
})}

// poolTimeout bounds one Modal-backed call of the tool.
const poolTimeout = 90 * time.Second

var poolActions = map[string]func(s *Server, a args) (string, error){
	"run":       poolRun,
	"results":   poolResults,
	"campaigns": poolCampaigns,
	"campaign":  poolCampaign,
	"findings":  poolFindings,
	"pools":     poolPools,
	"accounts":  poolAccounts,
	"status":    poolStatus,
	"send":      poolSend,
	"peek":      poolPeek,
	"check":     poolCheck,
	"stop":      poolStop,
	"pause":     poolPause,
	"resume":    poolResume,
	"scale":     poolScale,
	"retry":     poolRetry,
	"dismiss":   poolDismiss,
	"restore":   poolRestore,
}

func (s *Server) pool(a args) (string, error) {
	f, ok := poolActions[a.Action]
	if !ok {
		return "", fmt.Errorf("action: one of run, results, campaigns, campaign, findings, pools, accounts, status, send, peek, check, stop, pause, resume, scale, retry, dismiss, restore")
	}
	return f(s, a)
}

// withPool connects to pool name and runs fn on it with the hub up.
func withPool(home, name string, fn func(ctx context.Context, c *poolctl.Ctl) (string, error)) (string, error) {
	return withPoolFor(home, name, poolTimeout, fn)
}

// withPoolFor is withPool bounded by timeout.
func withPoolFor(home, name string, timeout time.Duration, fn func(ctx context.Context, c *poolctl.Ctl) (string, error)) (string, error) {
	p, err := prefs.Load()
	if err != nil {
		return "", err
	}
	cfg, err := p.Pool(name)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c, err := poolctl.New(ctx, cfg, home)
	if err != nil {
		return "", err
	}
	defer c.Close()
	bin, err := poolctl.LocalBinary(home)
	if err != nil {
		return "", err
	}
	if _, err := c.Up(ctx, bin); err != nil {
		return "", err
	}
	return fn(ctx, c)
}

func poolCampaigns(s *Server, _ args) (string, error) {
	ids, err := campaign.List(s.F.Home)
	if err != nil {
		return "", err
	}
	if len(ids) == 0 {
		return "no campaigns yet: start one with lattice_pool action=run", nil
	}
	// Newest first, each with when its log last changed.
	slices.SortStableFunc(ids, func(a, b string) int {
		return campaign.Updated(s.F.Home, b).Compare(campaign.Updated(s.F.Home, a))
	})
	var b strings.Builder
	for _, id := range ids {
		spec, st, err := campaign.Current(s.F.Home, id)
		if err != nil {
			fmt.Fprintf(&b, "%s: unreadable: %v\n", id, err)
			continue
		}
		at := campaign.Updated(s.F.Home, id).Format("2006-01-02 15:04")
		fmt.Fprintf(&b, "%s (pool %s, updated %s): %s\n", id, spec.Pool, at, campaign.Summarize(spec, st).Line())
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

func poolCampaign(s *Server, a args) (string, error) {
	if a.Name == "" {
		return "", errors.New("name: the campaign id")
	}
	spec, st, err := campaign.Current(s.F.Home, a.Name)
	if err != nil {
		// A campaign its preflight refused has no directory to read: say
		// that it did not start and why, not that its file is missing.
		if why := campaign.Refusal(s.F.Home, a.Name); why != "" {
			return why, nil
		}
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s (pool %s): %s\n", a.Name, spec.Pool, campaign.Summarize(spec, st).Line())
	failed := 0
	for _, u := range spec.Units {
		if us := st.Units[u.ID]; us.State == campaign.Failed && failed < 10 {
			fmt.Fprintf(&b, "failed %s after %d attempts: %s\n", u.ID, us.Attempts, us.Note)
			failed++
		}
	}
	feed, err := withPool(s.F.Home, spec.Pool, func(ctx context.Context, c *poolctl.Ctl) (string, error) {
		ds, err := c.Feed(ctx, a.Name, 0) // every record: a change may sit anywhere in the feed
		return findingsText(st, ds, false, 10), err
	})
	if err != nil {
		fmt.Fprintf(&b, "findings: not read (%v)\n", err)
	} else {
		b.WriteString(campaignHint(feed))
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

// findingsText is the campaign's folded findings as lines: the
// ones that stand, or with all those withdrawn too, the first limit of them.
// A line keeps the shape agents read since before the fold and only gains
// its id and, once withdrawn, its status and why.
func findingsText(st *campaign.State, ds []pool.Discovery, all bool, limit int) string {
	var b strings.Builder
	n := 0
	fl := campaign.FoldFeed(st, ds)
	for _, f := range fl {
		if f.Status != findings.Open && !all {
			continue
		}
		if limit > 0 && n >= limit {
			break
		}
		n++
		mark := "·"
		if f.Status == findings.Open && f.Importance == pool.High {
			mark = "★ flagged:"
		}
		fmt.Fprintf(&b, "%s %s %s: %s", mark, f.At.Local().Format("15:04"), f.Who(), f.Headline)
		if f.Evidence != "" {
			fmt.Fprintf(&b, " (%s)", f.Evidence)
		}
		fmt.Fprintf(&b, " · id %s%s\n", f.Short, findings.Withdrawn(f))
	}
	if b.Len() == 0 {
		if len(fl) > 0 {
			return fmt.Sprintf("no open findings (%d withdrawn; all=true lists them)\n", len(fl))
		}
		return "no findings yet\n"
	}
	return b.String()
}

// campaignHint words findingsText for the campaign action: all=true is an
// argument of the findings action only, which keeps its own wording.
func campaignHint(text string) string {
	return strings.Replace(text, "; all=true lists them", "; findings all=true lists them", 1)
}

func poolFindings(s *Server, a args) (string, error) {
	if a.Name == "" {
		return "", errors.New("name: a campaign id or a pool")
	}
	poolName, st := a.Name, &campaign.State{}
	if spec, cur, err := campaign.Current(s.F.Home, a.Name); err == nil {
		poolName, st = spec.Pool, cur
	}
	n := a.Limit
	if n <= 0 {
		n = 20
	}
	return withPool(s.F.Home, poolName, func(ctx context.Context, c *poolctl.Ctl) (string, error) {
		ds, err := c.Feed(ctx, a.Name, 0)
		return strings.TrimRight(findingsText(st, ds, a.All, n), "\n"), err
	})
}

func poolPools(_ *Server, _ args) (string, error) {
	p, err := prefs.Load()
	if err != nil {
		return "", err
	}
	names := p.PoolNames()
	if len(names) == 0 {
		return "no [pools.<name>] in config.toml; a pool with no section runs on the defaults (claude, 1 CPU, 100 sandboxes)", nil
	}
	var b strings.Builder
	for _, n := range names {
		cfg, err := p.Pool(n)
		if err != nil {
			fmt.Fprintf(&b, "%s: %v\n", n, err)
			continue
		}
		fmt.Fprintf(&b, "%s: profile %s, %g CPU, %d MiB, %d per sandbox, max %d sandboxes, secrets %v\n", n, cfg.Profile, cfg.CPU, cfg.Memory, cfg.PerSandbox, cfg.Max, cfg.Secrets)
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

func poolStatus(s *Server, a args) (string, error) {
	if a.Name == "" {
		return "", errors.New("name: the pool")
	}
	return withPool(s.F.Home, a.Name, func(ctx context.Context, c *poolctl.Ctl) (string, error) {
		sts, err := c.Index(ctx)
		if err != nil {
			return "", err
		}
		sum := pool.Summarize(a.Name, sts)
		var b strings.Builder
		fmt.Fprintf(&b, "pool %s: %d agents %v, $%.2f\n", a.Name, sum.Agents, sum.States, sum.SpendUSD)
		shown := 0
		for _, st := range sts {
			if st.NeedsYou() && shown < 20 {
				fmt.Fprintf(&b, "%s %s: %s\n", st.Name, st.State, st.Line)
				shown++
			}
		}
		return strings.TrimRight(b.String(), "\n"), nil
	})
}

func poolSend(s *Server, a args) (string, error) {
	if a.Name == "" || a.Agent == "" || a.Text == "" {
		return "", errors.New("name (a campaign id, or a pool), agent (that campaign's unit, or the pool agent) and text are required")
	}
	if _, _, err := campaign.Load(s.F.Home, a.Name); err == nil {
		return steerUnit(s, a)
	}
	return withPool(s.F.Home, a.Name, func(ctx context.Context, c *poolctl.Ctl) (string, error) {
		if _, err := c.Index(ctx); err != nil {
			return "", err
		}
		knowAgent(c, s.F.Home, a.Agent)
		return "sent to " + a.Agent, agentHint(a.Name, c.Send(ctx, "admiral", a.Agent, a.Text))
	})
}

// knowAgent tells c the pod of its pool that a campaign here has agent
// running in, by the campaign's log, so finding it does not depend on the
// index just read having seen it.
func knowAgent(c *poolctl.Ctl, home, agent string) {
	if box, ok := campaign.RunningPod(home, c.Cfg.Name, agent); ok {
		c.Know(agent, box)
	}
}

// agentHint adds, to a pool's no-such-agent error, where its agent names
// come from: a guessed name is often a campaign unit's id.
func agentHint(poolName string, err error) error {
	if errors.Is(err, poolctl.ErrNoAgent) {
		return fmt.Errorf("%w (action=status name=%s lists the pool's agents; a campaign unit takes send with name=the campaign id)", err, poolName)
	}
	return err
}

func poolPeek(s *Server, a args) (string, error) {
	if a.Name == "" || a.Agent == "" {
		return "", errors.New("name (pool) and agent are required")
	}
	return withPool(s.F.Home, a.Name, func(ctx context.Context, c *poolctl.Ctl) (string, error) {
		if _, err := c.Index(ctx); err != nil {
			return "", err
		}
		knowAgent(c, s.F.Home, a.Agent)
		out, err := c.Peek(ctx, a.Agent)
		return strings.TrimRight(out, "\n "), agentHint(a.Name, err)
	})
}

func poolStop(s *Server, a args) (string, error) {
	if a.Name == "" {
		return "", errors.New("name: the campaign id")
	}
	if !a.Confirmed {
		return "", errors.New("stopping a campaign ends its running units: ask the user, then call again with confirmed=true")
	}
	spec, log, err := campaign.Load(s.F.Home, a.Name)
	if err != nil {
		return "", err
	}
	if err := log.Append(campaign.Event{At: time.Now().UTC(), Ev: campaign.EvStopped}); err != nil {
		return "", err
	}
	return withPool(s.F.Home, spec.Pool, func(ctx context.Context, c *poolctl.Ctl) (string, error) {
		reg, err := c.Registry()
		if err != nil {
			return "", err
		}
		var boxes []string
		for name := range reg.Workers(a.Name) {
			boxes = append(boxes, name)
		}
		n, err := c.RemoveBoxes(ctx, boxes)
		return fmt.Sprintf("campaign %s stopped; %d worker pods stopped. A runner still attached ends on its next step.", a.Name, n), err
	})
}
