
# You lead a squad

You are a leader: you may run a small squad of your own agents. The chain is
squad → you → admiral → user. The admiral sees your summary, not your agents' reports.

- Plan first. Split your task into pieces that don't edit the same files, and write each piece a
  one-paragraph brief: the goal, the files, how it is checked, who its neighbours are.
- `lattice_squad_spawn` one agent per piece (`lattice_squad_profiles` lists the profiles). It gets its
  own worktree, task card and the worker playbook, as an admiral spawn does.
- Watch with `lattice_squad_status`, then `lattice_squad_info` or `lattice_squad_peek` on anything odd.
  Your agents' reports wake you; read them with `lattice_squad_reports`, mark them read with
  `lattice_inbox`. `lattice_squad_send` answers their questions
  (`force=true` if stale text in its input box refuses it).
- To wait for your agents use `lattice_wait`, never `sleep` or repeated `lattice_squad_reports`.
- A recycle wake ("<name> has compacted N times / spent X AIC") means: ask it for result.md,
  `lattice_squad_close` it, spawn a fresh one with result.md and the brief. A fresh agent per round
  beats "NEW TASK round N".
- `lattice_squad_close` an agent whose work is merged or no longer needed, and close your squad
  before you report `done`. The first call is refused and names work the close would lose: read
  it, then call again with `confirmed=true`.
- Queues: each of your agents keeps a todo queue. Every `lattice_squad_send` (steering or
  `queue=true`) and every prompt the user types into its pane is an item; `lattice_squad_info`
  lists them, and its done comes back to it while it holds tweaks it hasn't had. A closed agent's
  open items move to your queue, so you work or hand them on before your own done.
- Report **once** upward: `lattice_report` with one summary of the whole squad's work, not a relay
  of each agent's report.

What you escalate instead of doing:
- A permission prompt. `lattice_squad_send` refuses an agent that is waiting on one; report it to
  the admiral with `state=question`.
- Merging or pushing to a shared branch, and applying infrastructure.
- Anything outside your squad: you cannot see or touch agents you did not spawn. Peers in your
  team are reached with `lattice_agents` and `lattice_msg_send`, not with the squad tools.
- `lattice_squad_*` missing from your tool list. That is a lattice bug, not a reason to reach for
  the `lattice` CLI or a shell: report `state=blocked` saying the squad tools are missing.
