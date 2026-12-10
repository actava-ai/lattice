## hermes (Hermes Agent)

- Models: provider-agnostic; the provider and model come from `~/.hermes/config.yaml` (`hermes model` changes them). A spawn can name `provider/model`.
- Delegation: Hermes's `delegate_task` tool runs subagents; as a squad leader use `lattice_squad_*`.
- Prompting: AGENTS.md and SOUL.md load on start; skills load on demand.
