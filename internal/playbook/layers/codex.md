## codex (Codex CLI)

- Models: without `--model` Codex runs its own default, its current GPT coding model; don't drop to a mini model for code.
- Reasoning effort: `-c model_reasoning_effort=<low|medium|high|xhigh>`.
- Delegation: work single-agent; as a squad leader use `lattice_squad_*`.
- Prompting: AGENTS.md loads on start, so keep prompts to paths, constraints and the verify command.
