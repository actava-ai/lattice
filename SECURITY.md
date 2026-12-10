# Security policy

## Reporting a vulnerability

Report it privately to the ACTAVA lattice maintainers: open a draft advisory under
**Security → Advisories → New draft security advisory** on
[actava-ai/lattice](https://github.com/actava-ai/lattice/security/advisories), or tell a
maintainer directly. Please don't open an issue for it.

Say what an attacker can do, the lattice version (`lattice version`) and the steps to
reproduce it. You get an answer within a week.

A vulnerability that is also in [fleet](https://github.com/sturlabragason/fleet), which lattice
is built on, is reported to fleet too, by the maintainers, once lattice is fixed.

## Supported versions

The latest release and `main` get fixes. Upgrade by running the install line again, or
`git pull && make install` in a source checkout.

## Scope

Lattice runs locally as your user, drives tmux and coding agents, and runs campaign
cells on this machine and in Modal sandboxes. Of most interest:

- command injection into tmux or a shell from agent names, prompts, profiles or paths
- reading or writing files outside what a tool allows (for example `lattice_brief file=`)
- an agent getting admiral tools over MCP or ACP, or acting on agents outside its squad
- secrets in logs or state, and state readable by other local users
- an account's token (`~/.lattice/accounts/`) reaching a log, a pod's inbox, the
  campaign's state or the shared workspace, instead of only its box's environment
- a campaign cell writing outside its own unit's folder in the shared workspace

An agent that can already run shell commands as your user is not a security boundary
Lattice can enforce. Campaign cells run with `--permission-mode bypassPermissions`: in a
Modal sandbox that is contained, on this machine it is your user (`local = "off"`
keeps a campaign off it).
