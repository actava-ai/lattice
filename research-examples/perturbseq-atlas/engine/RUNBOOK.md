# Discovery-1000 runbook

Tested with Python 3.12 (uv), Modal 1.6.2, temporalio 1.34.0 and Claude Code CLI 2.1.308 (pinned in the agent image).
Run every command from this directory.

## 1. Setup (once)

```bash
uv sync
uv run modal token new                      # Modal workspace access
# Modal secrets (values never committed):
#   anthropic-oauth   CLAUDE_CODE_OAUTH_TOKEN   agent model access (OAuth only)
#   hf-token          HF_TOKEN                  dataset downloads in build_views_remote
#   d1k-view-key      D1K_VIEW_KEY              keys opaque view directory names (see SECURITY_REVIEW.md)
uv run modal deploy -m app.modal.app
```

Ground truth (source manuscripts, held-out labels, compound and gold-gene keys) lives only in
`workspace/ground_truth/`. It never goes into a pack, a view, the data Volume or a container.

## 2. Orchestrator

```bash
uv run python -m app.cli serve --max-active 60 >> workspace_serve.log 2>&1   # Temporal dev server + worker
```

- Restart after changing workflow or activity code; new workflow branches use `workflow.patched`.
- `serve` starts a Temporal dev server child on port 7233. When stopping it, kill that child too.
- State persists in `workspace/temporal.sqlite`, and in-flight agents resume after a restart.
- Redeploy Modal (`modal deploy`) only when no running agent reads the paths the deploy changes.

## 3. Packs and views

```bash
uv run python -m app.cli pack validate domain_packs/<pack>
uv run modal volume put discovery1000-data <local source> /sources/<pack dir>/<file>   # file:// sources
uv run modal run -m app.modal.app::build_views --names full --pack <pack>
uv run modal run -m app.modal.app::sandbox_canary --pack <pack>                       # agent-side access check
```

A pack declares its view's column roles (`columns:` unit / context / feature / effect / significance;
defaults are the long-DE names). Engine code never names dataset columns.

## 4. Unit waves

```bash
uv run python -m app.cli wave start --campaign <id> --pack <pack> --units A,B,C --budget 2 --wait   # canary
uv run python -m app.cli wave start --campaign <id> --pack <pack> --units-file units.txt \
    --budget 4 --campaign-budget 400 --max-concurrent 40
uv run python -m app.cli wave status --campaign <id>
```

- Each agent runs in its own Modal Sandbox. The Sandbox's only allowed egress is a tunnel to the task's
  filtering proxy.
- The transcript streams back to the orchestrating function.
- The wave publishes an immutable release on the runs Volume, validated against the wave's own pack.
- Failed units go to a top-up campaign (`<id>-topup`), then `merge_releases`.

## 5. Synthesis, adjudication, follow-up

```bash
uv run python -m app.cli synthesize start ...      # neighborhoods -> claim proposals -> consolidation -> claims release
uv run python -m app.cli adjudicate start ...      # literature flags (Sonnet), blind to the agent's own flag
uv run python -m app.cli corpus build ...          # frozen corpus for query agents (--redact-counts for abundance tasks)
uv run python -m app.cli followup run --id <id> ...   # adaptive follow-up (E); `followup control` for D+
```

Entity graph and facet scores. Everything is deterministic except the extraction wave, which runs no-tools model
calls on this machine:

```bash
uv run python -m app.cli entities extract --release workspace/releases/<id> --out workspace/graph/<id>
uv run python -m app.cli entities graph   --release workspace/releases/<id> --out workspace/graph/<id>
uv run python -m app.cli entities score   --release workspace/releases/<id> --out workspace/graph/<id> \
    --so-what workspace/groups/<id>/so_what.cache.jsonl
```

## 6. Evaluations

```bash
uv run python -m app.cli eval start --campaign <id> --query <spec> --targets ... [--corpus <id>] --wait
uv run python -m app.cli scaling start ...         # R4
uv run modal run -m app.modal.app::transcript_audit   # retrospective security audit of every campaign
```

Evaluation results go to `workspace/results/`. Each stage writes its exports to `workspace/exports/<stage>/`.

## 7. Rules that are easy to break

- Only no-tools `claude -p` calls run on a developer machine. Tool-using agents run only in Sandboxes.
- A campaign budget below the per-task budget fails every task with `budget_exhausted`.
- One `eval start` campaign must stay under Temporal's payload limits (R5 with training counts: at most 68
  targets, or at most 34 with a corpus policy). Split larger runs into chunk campaigns.
- Never delete the agent scratch caches on the `discovery1000-runs` volume.
- The volumes are version 2. `modal volume create <name>` makes a v1 volume and the app then refuses it
  ("exists but has version v1, not v2 as requested"); use `modal volume create --version 2`.
- `workspace/temporal.sqlite` grows with campaign history — it reached 546 MB after Discovery-1000, at which
  point the dev server spent every cycle failing `DeleteHistoryBranch` with "context deadline exceeded" and the
  worker never came up. When no work is in flight, move it aside and let `serve` make a fresh one; the admission
  ledger is a separate append-only tree and keeps the spend record.
