---
title: "Commands"
description: "Every lattice command you run from a shell, by area."
---

The grid's Claude runs most of these for you; they all work from any shell.

## The grid and local agents

| Command | Does |
|---|---|
| `lattice` | Open a new grid, starting afresh like `claude`; each terminal gets its own |
| `lattice grid --resume` | Back to the grid you used last as you left it, like `claude -c` |
| `lattice grid --list`, `lattice grid --name NAME` | The grids that are up; open or reopen one by name (`-r` keeps it as it is) |
| `lattice grid <id>` | Open the grid on one campaign, an older one too |
| `lattice ls` | Your local agents and their status |
| `lattice peek <name>` | What Lattice sees on an agent's screen |
| `tmux -L lattice kill-server` | Stop the grid and every local agent |

## Setup and checks

| Command | Does |
|---|---|
| `lattice setup` | The first-run wizard, at any time |
| `lattice setup claude`, `agents`, `campaigns`, `accounts` | One part of it |
| `lattice setup --check` | The checklist without questions; exit 1 when a required item is missing |
| `lattice doctor` | Every check in sections, the command that fixes anything missing on its own line, and a summary with those commands numbered; `--json` for scripts |

## Accounts

| Command | Does |
|---|---|
| `lattice accounts add <name>` | Sign in a Claude subscription (`--api-key`, `--paste`, `--stdin` for keys and tokens) |
| `lattice accounts add <name> --codex` | Sign in a ChatGPT login (`--device-auth`, `--api-key`, `--auth-json <file>`) |
| `lattice accounts ls [--json]` | Each account's kind, units running, cap and state, with the fix, and how much of its quota is used |
| `lattice accounts test [name]` | A one-line call under each account, which also reads its quota |
| `lattice accounts rm <name>` | Forget an account |

`--max <n>` on `add` caps how many units one account runs at once.

## Pools

| Command | Does |
|---|---|
| `lattice pool check <pool> --import <module> --path <path> --write <dir>` | Start one sandbox from the pool's image and check modules, paths, directories your units write in, the GPU and that Lattice runs there |
| `lattice pool spawn <pool> ...` | Start one agent in a sandbox of the pool |

## Campaigns

| Command | Does |
|---|---|
| `lattice campaign run <file> [--id ID]` | Start a campaign; the grid opens it as it starts |
| `lattice campaign status <id>` | Units by state, spend, the cost of a unit and the pace, findings |
| `lattice campaign findings <id> [--all]` | The findings that still stand, flagged ones first; `--all` adds the rest |
| `lattice campaign dismiss <id> <finding> "why"` | Take a finding of a running campaign off its agents' board, for one that is wrong or a blocker that is fixed |
| `lattice campaign restore <id> <finding> ["why"]` | Put a finding you dismissed back on the board; `<finding>` is the id the board shows, such as `g1zero-003/2` |
| `lattice campaign results <id> [unit]` | Its report and each unit's answer, brought home when it ended |
| `lattice campaign stop <id>` | Stop scheduling and stop its worker sandboxes |
| `lattice campaign pause <id>` | Start no new units; running ones finish |
| `lattice campaign resume <id>` | Start units again after a pause, or pick it up from its log after a restart |
| `lattice campaign scale <id> <n\|+n\|-n>` | Run at most n units at once (0: no limit of its own); running ones finish |
| `lattice campaign send <id> <unit> <text>` | Leave a running unit a note; its agent reads it when it next updates its summary |
| `lattice campaign retry <id> <unit>...` | Run a failed unit, or one that ended without a result, once more; `--hollow` or `--failed` takes every such unit, `--note "text"` leaves its next attempt a note |
| `lattice campaign ls` | Every campaign on this machine |

## Inside a unit

A campaign unit's agent uses these from inside its box:

| Command | Does |
|---|---|
| `lattice pod discover "<text>"` | Record a finding (`--importance high` flags it) |
| `lattice pod board` | The blockers other units filed |
