<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/img/lattice-on-ink.svg">
    <img src="docs/img/lattice.svg" height="128" alt="lattice">
  </picture>
</p>

<h3 align="center">The agent harness for scientific discovery</h3>

<p align="center">
  Spawn 1,000+ coding agents on the subscriptions you already have, on your machine and in Modal, Daytona or E2B sandboxes,<br>
  so they can search a problem in a thousand directions at once.
</p>

<p align="center">
  <a href="https://lattice.actava.ai/docs/get-started/install/"><img src="https://img.shields.io/badge/platform-linux%20%7C%20macOS-informational" alt="platforms"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-informational" alt="license"></a>
  <a href="https://lattice.actava.ai/docs/"><img src="https://img.shields.io/badge/docs-lattice.actava.ai-informational" alt="docs"></a>
</p>

<p align="center">
  Read the <a href="https://lattice.actava.ai/docs/">docs</a>, or start with <a href="#install">Install</a> and the <a href="#quickstart">Quickstart</a>.
</p>

![Replay of a real lattice campaign: one Claude Code session launches a 6-round weight-space programming search on Qwen3-1.7B, 60 agents on Modal H100s; the dashboard fills with units and findings, a reviewer agent writes each next round's briefs, and the run ends on AIME 2024 to 2026 scores for the best edited models](docs/img/wsp.gif)

Lattice turns one request to your own Claude Code into agents: a few side by side on this machine, or a campaign of thousands spread over sandboxes on your own Modal, Daytona or E2B account and balanced across every Claude and ChatGPT subscription or API key you sign in. Every agent shows up in one live grid, and every unit leaves a one-line answer and its findings for the next round to build on.

## How it works

Your own Claude Code is the admiral: it asks lattice for agents or a campaign. Lattice runs local agents in tmux panes, sends campaign units to this machine first and then to worker pods in your cloud account, and every unit writes to one shared workspace that the next round reads.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/img/architecture-on-ink.svg">
  <img src="docs/img/architecture.svg" alt="Lattice architecture: on this machine, the admiral (your Claude Code) calls lattice over MCP; lattice runs local agents in Claude Code, Codex, Copilot, Antigravity, Vibe, Pi or Hermes, shows them in the grid, and starts worker pods on Modal, Daytona or E2B; every unit reads and writes the shared workspace">
</picture>

More: [Architecture](https://lattice.actava.ai/docs/concepts/architecture/).

## Install

You need macOS or Linux, tmux 3.3+ and Claude Code. On macOS: `brew install tmux`.

```sh
curl -fsSL https://raw.githubusercontent.com/actava-ai/lattice/main/install.sh | sh
npm install -g @anthropic-ai/claude-code && claude   # sign in to Claude, then /exit
lattice doctor        # one line per check, with the fix for anything missing
```

The script puts the latest release for your OS and architecture in `~/.local/bin`, and the Linux build that campaigns run in their sandboxes in `~/.lattice/pools`, after checking both against the release's `SHA256SUMS`. It needs no sudo and doesn't touch your shell's rc files.

From source, with [Go](https://go.dev/dl/) 1.26+:

```sh
git clone https://github.com/actava-ai/lattice.git && cd lattice
make install          # builds lattice and links it into ~/.local/bin
```

The first `lattice` walks you through a short setup. Details: [Install](https://lattice.actava.ai/docs/get-started/install/).

## Quickstart

```sh
lattice               # opens the grid: your Claude on the left, the dashboard on the right
```

Type into the Claude on the left:

> Start two agents in ~/src/api: one adds rate limiting to /login, one writes tests for it.

Every agent shows up in the **local agents** cell on the right. Press `Enter` on it to see each agent, `p` to peek at one's screen. More: [Quickstart](https://lattice.actava.ai/docs/get-started/quickstart/).

## Run a campaign

A campaign runs hundreds or thousands of units on this machine and in sandboxes on your own cloud account:

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/img/providers-on-ink.svg">
  <img src="docs/img/providers.svg" height="40" alt="Modal, Daytona, E2B">
</picture>

Sign in your accounts and choose a provider once:

```sh
lattice accounts add work             # a Claude subscription; repeat for each account you have
lattice setup campaigns               # Modal (signs in with modal setup), Daytona or E2B (a pasted key)
```

The install line also puts the Linux build that sandboxes run in `~/.lattice/pools`. A source build makes it with `make pool-binary`, again after each update.

Setup writes a pool like this one; a Daytona pool adds `provider = "daytona"`, an E2B pool `provider = "e2b"` and its plan:

```toml
# ~/.config/lattice/config.toml
[pools.science]
profile = "claude"
max = "100"                           # sandboxes at once: your account's limit
```

Then ask the Claude on the left in plain words:

> Run a campaign on the science pool: 500 units, each testing one candidate from ~/screen/candidates.csv against the assay notes, then one unit that ranks them.

The grid opens it: a cell per unit, live spend, and findings as units record them. `lattice campaign results <id>` shows the report and each unit's answer. Step by step: [First campaign](https://lattice.actava.ai/docs/get-started/first-campaign/).

## Everyday commands

| Command | Does |
|---|---|
| `lattice` | Open a new grid; each terminal gets its own |
| `lattice grid --resume` | Back to the grid you used last, as you left it |
| `lattice ls` | Your local agents and their status |
| `lattice campaign ls`, `lattice campaign results <id>` | Your campaigns; one campaign's report and answers |
| `lattice accounts ls` | Your accounts, their load, state and quota |
| `lattice doctor` | Check the setup |
| `tmux -L lattice kill-server` | Stop the grid and every local agent |

Every command and key: [Commands](https://lattice.actava.ai/docs/reference/commands/), [The grid](https://lattice.actava.ai/docs/guides/the-grid/).

## Learn more

The docs live at **[lattice.actava.ai/docs](https://lattice.actava.ai/docs/)**:

- **Concepts:** [Architecture](https://lattice.actava.ai/docs/concepts/architecture/), [Scalability](https://lattice.actava.ai/docs/concepts/scalability/) (load balancing across accounts), [Composability](https://lattice.actava.ai/docs/concepts/composability/) (harnesses, models, workflows), [Context](https://lattice.actava.ai/docs/concepts/context/) (cards and context modes), [Cost](https://lattice.actava.ai/docs/concepts/cost/)
- **Guides:** [Accounts](https://lattice.actava.ai/docs/guides/accounts/), [Modal pools](https://lattice.actava.ai/docs/guides/modal-pools/), [Daytona pools](https://lattice.actava.ai/docs/guides/daytona-pools/), [E2B pools](https://lattice.actava.ai/docs/guides/e2b-pools/), [Campaign files](https://lattice.actava.ai/docs/guides/campaign-files/), [Claude and Codex](https://lattice.actava.ai/docs/guides/claude-and-codex/)
- **Help:** [Troubleshooting](https://lattice.actava.ai/docs/help/troubleshooting/)
- **Examples:** [Weight-space programming](https://lattice.actava.ai/docs/examples/weight-space-programming/), [Analyze a Perturb-seq screen](https://lattice.actava.ai/docs/examples/one-agent-per-perturbation/), and [Run a protein design campaign](https://lattice.actava.ai/docs/examples/kras-protein-design/)
- **Blog:** [Compression is intelligence, search brings superintelligence](https://www.actava.ai/news/research-search-brings-superintelligence), the research story behind lattice, with the atlas, the KRAS protein design campaign and weight-space programming
- **Research:** [research-examples/](research-examples/), studies run with Lattice, with their writeups
- **Changes:** [CHANGELOG.md](CHANGELOG.md)

The docs' source is in [`docs/`](docs/): `cd docs && npm install && npm run dev` serves them locally.

## Update

Run the install line again: it replaces the binary with the latest release. A source build updates from its checkout:

```sh
cd lattice && git pull && make install && make pool-binary
```

## Contributing

`make build`, `make test`, `make lint`; see [CONTRIBUTING.md](CONTRIBUTING.md).

## License

MIT, see [LICENSE](LICENSE). ACTAVA lattice is built on [fleet](https://github.com/sturlabragason/fleet) by Sturla Bragason, whose copyright notice the license keeps.
