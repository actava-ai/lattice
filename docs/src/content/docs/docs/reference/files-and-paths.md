---
title: "Files and paths"
description: "Where Lattice keeps its logs, state, accounts and configuration."
---

| What | Where |
|---|---|
| Everything Lattice does (spawns, status changes, campaign scheduling, tmux errors, caught panics) | `~/.lattice/logs/lattice.log` (older lines in `lattice.log.1`, `.2`) |
| A campaign's log, results and findings | `~/.lattice/campaigns/<id>/` |
| Local agents | `~/.lattice/board.json` |
| The grid's Claude workspace | `~/.lattice/grid`, or `~/.lattice/grid-<name>` for another grid |
| Signed-in accounts | `~/.lattice/accounts/` |
| The Daytona key `lattice setup` keeps (`DAYTONA_API_KEY` is used over it) | `~/.lattice/daytona/key` |
| The E2B key `lattice setup` keeps (`E2B_API_KEY` is used over it) | `~/.lattice/e2b/key` |
| Your preferences and pools | `~/.config/lattice/config.toml` |
| Your tool profiles | `~/.lattice/tools.toml` |
| The Linux build sandboxes run | `~/.lattice/pools/` |
| A campaign's shared workspace | `/lattice/runs/<id>/` on the pool's Modal or Daytona volume or its E2B hub, mirrored on this machine |

## Environment variables

| Variable | Does |
|---|---|
| `LATTICE_HOME` | Moves everything under `~/.lattice` |
| `LATTICE_CONFIG` | Moves `config.toml` |
| `DAYTONA_API_KEY` | The Daytona key, used over `~/.lattice/daytona/key` |
| `E2B_API_KEY` | The E2B key, used over `~/.lattice/e2b/key` |

Each log line has a `component=` attribute:

```sh
tail -f ~/.lattice/logs/lattice.log
grep 'component=campaign' ~/.lattice/logs/lattice.log | tail
```
