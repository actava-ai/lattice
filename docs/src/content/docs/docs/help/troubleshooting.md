---
title: "Troubleshooting"
description: "First checks and the common problems, with their fixes."
---

## First checks

```sh
lattice doctor                  # tmux, Claude Code, config, Modal credentials or Daytona or E2B key, sandbox binary
lattice ls                      # local agents and their status
lattice campaign ls             # campaigns on this machine
lattice campaign status <id>    # one campaign's units, spend and findings
tmux -L lattice ls              # is Lattice's tmux server running?
```

`lattice doctor` ends with what to run, failures first:

```
✗ 1 problem, 1 warning
  1. npm install -g @anthropic-ai/claude-code
  2. export PATH="$HOME/.local/bin:$PATH"
```

Logs and state: [Files and paths](/docs/reference/files-and-paths/).

## Common problems

**Colours are wrong or the dashboard header is a red band (macOS Terminal).** macOS Terminal has no 24-bit colour, and Claude Code tells tmux every terminal does. Lattice takes that back before you attach, so run `lattice grid` again (not `tmux attach`). A terminal with 24-bit colour (iTerm2, Ghostty, WezTerm, kitty) avoids it.

**The dashboard is empty.** It shows this session's campaigns only; `lattice campaign ls` lists older ones and `lattice grid <id>` opens one. The local agents' cell appears once their status has been read, which can take a few seconds while other Lattice processes hold the board.

**The grid's Claude has no Lattice tools.** Check that it runs in its grid's workspace, `~/.lattice/grid` for grid 1 or `~/.lattice/grid-<name>` for another (the pane's border says so), and that you accepted the project's MCP server. `lattice grid` sets that workspace up again each time it starts.

**A campaign doesn't start on Modal, Daytona or E2B.** Run `lattice doctor`: it names a missing Modal sign-in, Daytona or E2B key, sandbox binary or Claude account. "no Claude account signed in" means you have not run `lattice accounts add <name>` yet. After an update of a source build run `make pool-binary` again (a release install brings the Linux build with it): a campaign puts the newest Linux build on the volume.

**Daytona refuses the key (401), or says it cannot create sandboxes.** A key from Daytona's older platform (`app.daytona.io`) gets a 401: make a new one at `app.daytona.com/dashboard/keys`. The key needs sandbox, volume, image and limits permissions (`read:sandboxes`, `write:sandboxes`, `delete:sandboxes`, `read:volumes`, `write:volumes`, `read:images`, `write:images`, `delete:images`, `read:limits`, and `read:secrets` for a pool with secrets). `lattice setup campaigns` checks a key and keeps a new one; if `DAYTONA_API_KEY` is set, it is used over the kept key ([Daytona pools](/docs/guides/daytona-pools/#when-the-key-fails)).

**E2B refuses the key.** Make a new one at `console.e2b.dev/?tab=keys` and run `lattice setup campaigns` again; it checks a key and keeps a new one. If `E2B_API_KEY` is set, it is used over the kept key ([E2B pools](/docs/guides/e2b-pools/#when-the-key-fails)).

**A campaign on E2B Hobby stopped at 55 minutes.** It reads `stopped: E2B Hobby hour`. E2B Hobby ends every sandbox an hour after it starts, so the campaign stopped starting units, stopped what still ran at 58 minutes and brought home what was done. The stopped units are pending again without using a retry: `lattice campaign resume <id>` runs them in a new hour, after putting the earlier hour's results back on the new hub from this machine ([E2B pools](/docs/guides/e2b-pools/#a-campaign-on-hobby)).

**Units fail at once.** `lattice campaign results <id> <unit>` shows the unit's output, ending with what Claude last said. A sign-in failure (401) means an account's token is wrong, and a usage limit means that account is spent; `lattice accounts ls` shows which account each rests, `lattice accounts test` checks each.

**Every unit of a round fails on the same missing module, path or GPU.** The pool's image lacks it. `lattice pool check <pool> --import <module> --path <path>` starts one sandbox and shows a ✓ or ✗ with the fix for each; add `preflight = { imports = [...], paths = [...] }` to `[campaign]` so the campaign checks before it starts.

**Units fail with `permission denied` on a directory that exists.** Units run as the user `agent`, and root made the directory (in the pool's setup, or with `lattice pool put`). `lattice pool check <pool> --write <dir>` creates and removes a file there as `agent` and shows `✓ agent can write <dir>` or a ✗ with the fix: create the directory or `chown` it to `agent` in the pool's setup, or, for a directory on the volume, `chown` it once from a running sandbox. Add `writes = ["<dir>"]` to the campaign's `preflight` so it checks before it starts.

**A campaign you asked for never shows up.** Its preflight failed, so it did not start. Whoever started it has a report, `campaign <id> did not start: preflight failed`, with each ✗ and its fix; the grid's Claude tells you the same when you ask about that campaign. Fix the pool, then start the campaign again under the same name.

**The check says the units' user cannot write.** Units run as the user `agent`, not as root. `lattice pool check` writes a file under `/lattice/runs` as that user: a ✗ there means the image has no `su` or replaced that user, or the volume does not keep the folder's permissions. The line's fix says which to look at.

**A campaign says "runner stopped".** Units are left but no process drives the campaign: its runner was killed (a closed terminal, `timeout`) or its start failed, and `lattice campaign status <id>` says why. Its worker sandboxes keep running; `lattice campaign resume <id>` picks it up again, or `lattice campaign stop <id>` ends it.

**A local agent shows the wrong status.** Status is read from the agent's screen. `lattice peek <name>` shows what Lattice sees.

**An agent exits at once.** The command was not found or failed. Agents start through `bash -lc`, so aliases don't apply and `PATH` comes from your login shell. `lattice peek <name>` shows the error.

**Start over.** `tmux -L lattice kill-server` stops every local agent and the grid. Campaigns on Modal, Daytona or E2B keep running until `lattice campaign stop <id>`.
