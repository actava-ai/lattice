package main

// cmdDoc is one command's help: the single source for its line on
// lattice --help, its own --help and the admiral parity check.
// Its flags come from the command's own flag set, so they are not here.
type cmdDoc struct {
	name    string
	section string   // heading it is listed under on lattice --help
	short   string   // its line there
	usage   []string // synopsis lines, each after "lattice "
	about   string   // what it does, one paragraph
	// subs are its subcommands: a synopsis after "lattice <name> " and what
	// it does. A group with a usage text of its own (pool, campaign,
	// accounts, pod) has subsFrom instead.
	subs     [][2]string
	subsFrom string
	examples [][2]string // a command line and what it does
	// flags: the command parses its flags before it does anything else, so
	// asking it for help is safe and lists its real flags. Set it only for a
	// handler whose first work is cmdFlags and Parse: help runs it with
	// --help alone (TestHelpProbeHasNoSideEffects holds this).
	flags bool
}

// Sections of lattice --help, in the order a new user needs them. More is
// one line of names; secAll is listed only by lattice help --all.
const (
	secStart     = "Start"
	secAgents    = "Agents"
	secCampaigns = "Campaigns"
	secCode      = "Code"
	secMore      = "More"
	secAll       = "Used by agents and by lattice itself"
)

var helpSections = []string{secStart, secAgents, secCampaigns, secCode, secMore, secAll}

// topExamples end lattice --help.
var topExamples = [][2]string{
	{"lattice", "open the grid"},
	{`lattice spawn docs claude . "tidy the README"`, "start an agent in this repo"},
	{"lattice campaign status <id>", "how a campaign is doing"},
	{"lattice doctor", "find what is broken and how to fix it"},
}

const docsURL = "https://lattice.actava.ai/docs"

// cmdDocs is every command lattice --help can name. The first part is the
// commands a new user meets; help_docs_more.go has the rest.
var cmdDocs = append(startDocs, moreDocs...)

var startDocs = []cmdDoc{
	{name: "grid", section: secStart,
		short: "your Claude Code beside a live dashboard (plain lattice opens it)",
		usage: []string{"grid [campaign-id | --pool NAME] [--name NAME | -n NAME] [--resume | -r] [--no-attach]", "grid --list"},
		about: gridAbout(),
		examples: [][2]string{
			{"lattice grid -r", "back to the grid you used last, as you left it"},
			{"lattice grid sweep --name second", "a second grid, open on campaign sweep"},
		}},
	{name: "setup", section: secStart, flags: true,
		short: "check this machine, sign in, set up campaigns",
		usage: []string{"setup [claude | agents | campaigns | accounts] [--check]"},
		about: "The first-run wizard: plain lattice starts it when something the grid needs is missing, the lattice home is new or the wizard is new since it last ran. It asks one question at a time: quick or full setup, the checks (Claude Code signed in, tested with one Haiku reply), your coding agents, the default one and its permissions, Modal, Daytona or E2B for campaigns and their accounts, a review of what it writes to config.toml, then the grid. A step asks only that part again; --check prints the checklist and exits 1 when a required item fails.",
		examples: [][2]string{
			{"lattice setup campaigns", "set up Modal, Daytona or E2B for campaigns"},
			{"lattice setup --check", "print the checklist and change nothing"},
		}},
	{name: "doctor", section: secStart, flags: true,
		short: "check tmux, config, agent tools and companions",
		usage: []string{"doctor [--json]"},
		about: "Pre-flight check: the tmux version, a UTF-8 locale, ~/.local/bin on PATH, config.toml and tools.toml parse, the command of the admiral's profile and of each profile you define is found, and the optional companions. Checks in sections, the command that fixes a missing one on its own line, and a summary with those commands numbered; exits 1 when a check fails."},

	{name: "spawn", section: secAgents, flags: true,
		short: "start an agent in a directory",
		usage: []string{`spawn [flags] <name> <profile> [dir] ["prompt"]`, "spawn --fake [--driver acp] <name> [dir]"},
		about: "Start an agent running a tool profile in dir. In a git repo the agent gets its own worktree, <repo>.wt/<name> on branch lattice/<name> (worktree = false in config.toml turns it off; --no-worktree for one spawn). --goal, --check and --result give it a task card: when it reports done lattice runs the check in its dir and tells the admiral pass or fail. --effort sizes the worker playbook. --model runs any model the profile's tool offers (lattice models <profile> lists them). --driver acp runs the tool's ACP server under lattice instead of its screen. --leader lets it spawn a squad of its own whose agents report to it; --interactive is an agent the user talks to directly, never closed for being done. When max_working agents are busy the spawn is queued and starts when a slot frees.",
		examples: [][2]string{
			{`lattice spawn docs claude . "tidy the README"`, "an agent in this repo, on a worktree of its own"},
			{"lattice spawn --fake a1", "a fake agent, to try lattice without spending tokens"},
		}},
	{name: "ls", section: secAgents,
		short: "list the agents and what each is doing",
		usage: []string{"ls [--json]"},
		about: "The agents: profile, driver (acp or tmux), status, how long in it, pane and last line; WHERE once an agent runs off this machine. --json prints an array, each agent with \"schema\": 1."},
	{name: "peek", section: secAgents, flags: true,
		short: "print an agent's screen, or a short summary of it",
		usage: []string{"peek <name> [--raw] [-n 200]", "peek --summary <name>"},
		about: "The agent's pane text, -n lines of history. --summary asks a cheap model for about 5 lines instead: what it is doing, what it waits for, any error (cached per screen; [summary] in config.toml)."},
	{name: "send", section: secAgents,
		short:    "type a message into an agent",
		usage:    []string{`send [--force] [--resume] [--now|--queue] <name> "text"`},
		about:    "Types the text into the agent and presses Enter. Refused while you are typing in that pane (keys there in the last 30 s, unsubmitted text in its box); --force types it anyway. --resume brings back an agent closed in the last 24 h (its last session and card). Text to a working ACP agent steers its running turn and says how; --queue holds it until the turn ends; --now cancels the running turn and sends the held prompts and the text at once. Everything after the name is the text, --help included.",
		examples: [][2]string{{`lattice send docs "also fix the links"`, "type into agent docs"}}},
	{name: "info", section: secAgents,
		short: "one agent's facts: driver, status, git, session, spend",
		usage: []string{"info <name>"},
		about: "One agent's facts: driver (and ACP server), the lattice version that started it, status, git, session and spend."},
	{name: "park", section: secAgents,
		short: "stop an idle agent's process to free memory, keep its session",
		usage: []string{"park <name>"},
		about: "Stops an idle agent's process to free memory and keeps it on the board as parked, with its session id. Refused while it works, waits, or sits on a prompt. lattice wake brings it back."},
	{name: "wake", section: secAgents,
		short: "resume a parked agent",
		usage: []string{"wake <name> [--force]"},
		about: "Resumes a parked agent: the same session, dir and name. --force wakes it even while memory is still low."},
	{name: "close", section: secAgents,
		short: "stop an agent and take it off the board",
		usage: []string{"close <name> [--squad]"},
		about: "Stops an agent and removes it from the board. --squad: a leader's agents go with it; without it they keep running and report to the admiral."},
	{name: "adopt", section: secAgents, flags: true,
		short:    "take on a session started outside lattice as an agent",
		usage:    []string{"adopt [--name N] [--dir D] [--force] [--driver tmux|acp] [profile] <id | words...>"},
		about:    "Resumes an existing Copilot or Claude session, started outside lattice, as an agent: by ID, a unique ID prefix (8 or more characters) or words from lattice sessions.",
		examples: [][2]string{{"lattice adopt claude fix flaky test", "the newest Claude session whose title has those words"}}},
	{name: "takeover", section: secAgents,
		short: "move an agent between lattice's ACP host and the tool's screen",
		usage: []string{"takeover <name> [--acp]"},
		about: "Moves an idle ACP agent's session into the tool's own screen: parked, then woken on tmux in the same wall slot (Ctrl-T in its pane does it). --acp hands a tmux agent back to lattice's ACP host."},

	{name: "campaign", section: secCampaigns, subsFrom: campaignUsage,
		short: "run units of work on a pool, with retries and budgets",
		about: "Lattice as a pool's orchestrator: units with needs, retries and budgets from a file, run in worker pods until every unit ends. The state is an append-only log that resume replays."},
	{name: "pool", section: secCampaigns, subsFrom: poolUsage,
		short: "agents in Modal, Daytona or E2B sandboxes",
		about: "Agents in Modal, Daytona or E2B sandboxes over a shared workspace, read back through the pool's hub; no local process per agent."},
	{name: "accounts", section: secCampaigns, subsFrom: accountsUsage,
		short: "the Claude and Codex accounts campaign units run under",
		about: "The accounts campaign cells spread over, to share rate limits. Cells spread over the accounts by load; a rate limit slows one account, a usage limit rests it until it resets. With none signed in, a campaign with goal units does not start, and ls and test show this machine's own Claude login."},
	{name: "spend", section: secCampaigns, flags: true,
		short: "what each agent has cost so far",
		usage: []string{"spend [--today | --since D] [--json]"},
		about: "What each agent has cost so far and the lattice total, read from the agents' own session files (AI credits for Copilot, tokens for Claude); no model is called. --today: spend per profile since midnight and the Copilot month, in raw units; --since 7d: the same summed over whole days (40 at most)."},

	{name: "merge", section: secCode, flags: true,
		short: "rebase this branch onto main, check it and merge it",
		usage: []string{"merge [-C dir] [--dry-run [--json]] [--check CMD] [--retries N]"},
		about: "Rebases this worktree's branch onto main, runs the checks, merges into the local main checkout and runs them again. Conflicts in the append-only docs keep both sides in the file's order; any other conflict aborts the rebase and exits 1, naming the files and the other worktree. Stops first if the branch's new ADR number is on main or another agent's claim. The check and the docs come from .lattice/repo.toml. --dry-run prints the order it would take. Never pushes, never removes the worktree."},
	{name: "touching", section: secCode, flags: true,
		short:    "the files other worktrees of this repo change",
		usage:    []string{"touching [-C dir] [--json] [--all] [--graph] [file...]"},
		about:    "Files other worktrees of this repo change; with files, only the overlaps (exit 0 none, 1 overlap, 2 error). Agents' uncommitted result files don't count; worktrees whose work is already in main are left out unless --all. With files and a fresh code graph (or --graph) it also lists worktrees changing code one call or reference away and which branch merges first; --graph=false turns that off.",
		examples: [][2]string{{"lattice touching internal/lattice/spawn.go", "who else changes that file"}}},
	{name: "worktrees", section: secCode, flags: true,
		short: "the repo's leftover worktrees; prune the merged ones",
		usage: []string{"worktrees [--repo DIR] [--json] [--prune]"},
		about: "The repo's leftover worktrees under <repo>.wt/: size, merged (in main by ancestry or equal patch), dirty, and which agent holds each. --prune removes the merged, clean ones no live or parked agent holds, copying untracked result files to ~/.lattice/results/<repo>/<worktree>/ first."},
	{name: "branches", section: secCode, flags: true,
		short: "the repo's lattice/ branches on origin",
		usage: []string{"branches [--repo DIR] [--json] [--prune]"},
		about: "The repo's lattice/ branches on origin, merged or not, and the agent on each. --prune deletes the merged ones (by ancestry or equal patch) no live, parked or recently closed agent is on."},
	{name: "graph", section: secCode, flags: true,
		short: "build or refresh the repo's code graph",
		usage: []string{"graph [-C dir] [--force] [--path] [--json]"},
		about: "Builds or refreshes the repo's code graph (graphify, optional) under ~/.lattice/graphs; --path prints its directory for GRAPHIFY_OUT. Agents get it automatically; it is rebuilt after lattice merge unless [integrations.graphify] build = \"manual\"."},
}

// gridAbout is the grid's paragraph, from the text its usage errors show.
func gridAbout() string {
	_, about := splitUsage(gridUsage)
	return about
}
