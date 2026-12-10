---
title: "Campaign file"
description: "Every key of a campaign file's [campaign] and [unit.x] sections."
---

A campaign file is TOML with one `[campaign]` section and one `[unit.<name>]` section per unit or group. Only `pool` and one unit are required. Each value stays on one line, an array too. A guided walk-through: [Campaign files](/docs/guides/campaign-files/).

## `[campaign]`

| Key | Default | Does |
|---|---|---|
| `pool` | required | The `[pools.<name>]` section in `~/.config/lattice/config.toml` it runs on |
| `name` | the campaign's id | A short name the grid shows: lowercase letters, digits and `-`, up to 16 characters (`lr-sweep`) |
| `model` | `opus` | `claude --model` for goal units |
| `codex_model` | Codex's own | Codex's model, for Codex units |
| `tool` | `claude` | `codex` makes Codex the default for every unit |
| `retries` | | Default retries for every unit |
| `on_fail` | `stop` | `skip`: a failed unit's dependents run anyway |
| `budget_usd` | none | Stop starting units past this (spent, plus running units at their cap) |
| `unit_budget_usd` | none | Cap per goal-unit attempt |
| `slots` | the pool's `per_sandbox` | Agents per worker sandbox |
| `pods` | the pool's `max`, less the hub | Worker sandboxes at most |
| `local` | `auto` | Units on this machine too: `auto`, `off` or a count |
| `peers` | `independent` | What units see of their peers while they run: `independent`, `headlines`, `finished` or `read` ([Context](/docs/concepts/context/#context-modes)) |
| `preflight` | none | `{ imports = [...], paths = [...], writes = [...] }`: check the pool before any unit starts ([Modal pools](/docs/guides/modal-pools/#check-a-pool-before-a-campaign)) |
| `unit_time`, `unit_time_max` | none | Soft and hard time limits for every unit ([Watching a run](/docs/guides/watching-a-run/)) |
| `pause_on_fail`, `pause_on_fail_rate`, `fail_burst` | none, none, 5 | When to pause or report on failures ([Watching a run](/docs/guides/watching-a-run/)) |

## `[unit.<name>]`

| Key | Does |
|---|---|
| `goal` | The goal of a goal unit: a headless agent works it |
| `cmd` | A shell line, for a `cmd` unit |
| `count` | Repeat the unit as a group, `<name>-001` and on; `{i}` in `goal` or `cmd` is the number |
| `items` | One unit per item; `{item}` is the item, `{i}` still its number. `count`, when given too, must agree. The grid names such a unit by its number and item (`020 ledger`) |
| `needs` | Units or groups that must finish first |
| `tool`, `tools` | `codex` for this unit, or a list to alternate (`["claude", "codex"]`) |
| `peers` | This unit's own context mode |
| `unit_time`, `unit_time_max` | This unit's own time limits |

## In a unit's environment

| Name | What |
|---|---|
| `$LATTICE_UNIT_DIR` | The unit's folder; `summary.md` there is its answer |
