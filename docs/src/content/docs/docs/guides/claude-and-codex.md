---
title: "Claude and Codex"
description: "Run campaign units on Codex as well as Claude, and compare them on the same units."
---

Goal units run Claude Code. A campaign can put units on [Codex CLI](https://github.com/openai/codex) instead, only where the file says so:

```toml
[campaign]
pool = "science"
model = "opus"              # Claude's model (default: opus)
codex_model = "gpt-5.5"     # Codex's model (default: Codex's own)
budget_usd = "20"

[unit.fit]
count = "100"
tools = ["claude", "codex"] # alternate: fit-001 Claude, fit-002 Codex, …
goal = "Fit model {i} and write summary.md with its score."

[unit.synth]
tool = "codex"              # this unit on Codex; tool = "codex" on [campaign] makes it the default
needs = ["fit"]
goal = "Compare every fit and write the report."
```

A Codex unit runs `codex exec` with no sandbox of its own (the box is the sandbox, as Claude's units run with bypassPermissions) and without your Codex config. It reports tokens, not dollars, so `budget_usd` and `unit_budget_usd` do not cap it. In the grid its line starts with `codex ·`.

A campaign that uses Codex gets Codex installed in its sandbox image; on this machine it needs `npm install -g @openai/codex`. Its units sign in with the OpenAI accounts you added ([Accounts](/docs/guides/accounts/#openai-accounts-for-codex)).

From the grid, you can also just ask:

> Run the same 50 units with half on Claude and half on Codex.
