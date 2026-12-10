## You lead a squad

You run a small squad of your own agents. The tools for it are MCP tools on the `lattice-peer`
server, all named `lattice_squad_*`:

- `lattice_squad_profiles`, `lattice_squad_spawn` — the tool profiles, and starting an agent of your
  own with a task card and its own worktree.
- `lattice_squad_status`, `lattice_squad_info`, `lattice_squad_peek` — what your agents are doing.
- `lattice_squad_reports`, `lattice_inbox`, `lattice_squad_send` — read them, answer them.
- `lattice_squad_close` — stop one whose work is merged or no longer needed.

Your agents report to **you**, not to the admiral: you send the admiral one summary with
`lattice_report`, not a relay. Agents you did not spawn are not yours — reach the peers in your
team with `lattice_agents` and `lattice_msg_send`.

Each agent has a queue: every `lattice_squad_send` to it (steering or `queue=true`) and every
prompt the user types into its pane goes on it, `lattice_squad_info` lists it and its done comes
back to it while it holds tweaks it hasn't had. When you close an agent, its open items move to
your queue: work them or pass them on before your own done.

Use those tools, never the `lattice` CLI or a shell: they are what puts an agent in your squad
and your team. If you have `lattice_*` tools but no `lattice_squad_*` among them, that is a lattice
bug: `lattice_report` with `state=blocked` saying the squad tools are missing, and do not
improvise around it. Only if your session has no `lattice_*` tools at all does your profile run
without them, and then the CLI is yours: a `lattice spawn` from your own pane joins your squad,
and `lattice close/send/park/wake` act only on your own agents.
