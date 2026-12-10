"""Discovery-1000 command line.

    python -m app.cli serve [--auth oauth|api]          # Temporal dev server + Modal worker (blocking)
    python -m app.cli wave start --campaign C --units A,B --view full [--model haiku] [--wait]
    python -m app.cli wave status --campaign C
    python -m app.cli admission                          # global leases, cooldown, per-campaign spend
    python -m app.cli pack validate perturbseq-shi2026
"""

from __future__ import annotations

import argparse
import asyncio
import json
import logging
import sys

from app.temporal.worker import DEV_PORT, TASK_QUEUE


async def _client():
    from temporalio.client import Client

    return await Client.connect(f"127.0.0.1:{DEV_PORT}")


def _admission(a) -> dict:
    """Each attempt reserves its full budget (initial turn + one repair turn) until it reports actual cost."""
    from app.modal.runner import AgentConfig

    return {"attempt_budget_usd": a.budget + AgentConfig.repair_budget_usd, "campaign_budget_usd": a.campaign_budget,
            "priority": a.priority}


async def wave_start(a) -> None:
    from app.temporal.workflows import UnitWaveWorkflow

    briefs = {}
    if a.briefs_file:  # Phase 4 follow-up wave: JSON Lines {"unit_id", "brief"}, at most one brief per unit
        for line in open(a.briefs_file):
            if line.strip():
                r = json.loads(line)
                if r["unit_id"] in briefs:
                    raise SystemExit(f"two briefs for unit {r['unit_id']}")
                briefs[r["unit_id"]] = r["brief"]
    units = (open(a.units_file).read().split() if a.units_file else a.units.split(",") if a.units
             else sorted(briefs))
    spec = {"campaign_id": a.campaign, "pack": a.pack, "data_view": a.view, "units": units,
            "max_concurrent": a.max_concurrent, "max_attempts": a.max_attempts,
            "release_id": a.release_id or f"{a.campaign}-wave1",
            "agent": {"model": a.model, "budget_usd": a.budget, "timeout_s": a.timeout_s, "auth": a.auth},
            "timeouts": {"publish_s": a.publish_timeout_s},
            "admission": _admission(a)}
    if briefs:
        spec["briefs"] = briefs
    if a.corpus:
        spec["corpus"] = a.corpus
    client = await _client()
    handle = await client.start_workflow(UnitWaveWorkflow.run, spec, id=a.campaign, task_queue=TASK_QUEUE)
    print(f"started {handle.id}")
    if a.wait:
        print(json.dumps(await handle.result(), indent=2))


def stratified_targets(pack, query: str, n: int, seed: int) -> list[str]:
    """Half zero-truth, half non-zero-truth targets, chosen deterministically (truth used only for selection)."""
    import hashlib

    import pandas as pd

    from app.config import REFERENCE_REPO
    from app.query.tasks import load_query_spec

    spec = load_query_spec(pack, query)
    truth = pd.read_csv(REFERENCE_REPO / spec.truth).set_index("target_name").actual_n_degs
    key = lambda t: hashlib.sha256(f"{seed}:{t}".encode()).hexdigest()  # noqa: E731
    zeros = sorted(truth[truth == 0].index, key=key)[: n // 2]
    nonzero = sorted(truth[truth > 0].index, key=key)[: n - n // 2]
    return sorted(zeros + nonzero)


async def eval_start(a) -> None:
    import modal

    from app.packs import load_pack
    from app.query.derive import derive_input
    from app.query.tasks import build_query_tasks, load_query_spec
    from app.temporal.workflows import QueryBatchWorkflow

    pack = load_pack(a.pack)
    spec = load_query_spec(pack, a.query)
    derived = {}
    counts_fn = modal.Function.from_name("discovery1000", "deg_counts")
    for src in spec.inputs.values():
        if "derived" in src:
            derived[src["derived"]] = derive_input(pack, src["derived"], counts_fn.remote)
    targets = None
    if spec.per_target:
        targets = a.targets.split(",") if a.targets else stratified_targets(pack, a.query, a.n_targets, a.seed)
    tasks = build_query_tasks(pack, spec, derived, campaign=a.campaign, targets=targets)
    for t in tasks:
        if a.corpus:
            t["corpus"] = a.corpus
            # distributed arm: the spec may add a corpus-specific policy and deliverables (e.g. a review ledger)
            if spec.raw.get("corpus_policy"):
                t["prompt_template"] += "\n\n" + (pack.root / "evals" / spec.raw["corpus_policy"]).read_text()
            t["deliverables"] = [*t["deliverables"], *spec.raw.get("corpus_deliverables", [])]
    wf = {"campaign_id": a.campaign, "pack": a.pack, "query": a.query, "tasks": tasks,
          "collect_only": spec.truth is None,  # nothing to score against (e.g. R8 survey reports): collect winners
          "max_concurrent": a.max_concurrent, "max_attempts": a.max_attempts,
          "agent": {"model": a.model, "budget_usd": a.budget, "timeout_s": a.timeout_s, "auth": a.auth},
          "admission": _admission(a)}
    client = await _client()
    h = await client.start_workflow(QueryBatchWorkflow.run, wf, id=a.campaign, task_queue=TASK_QUEUE)
    print(json.dumps({"started": h.id, "tasks": [t["task_id"] for t in tasks]}, indent=1))
    if a.wait:
        print(json.dumps(await h.result(), indent=2))


PAPER_LIT_TABLE = "data/inputs/literature/final_classified_findings.csv"


def paper_lit_batches(pack, n_per_arm: int, seed: int, blocks: list[str] | None = None) -> tuple[list[dict], dict]:
    """One batch per paper report block (all its graded findings), stratified by arm; arms stay orchestrator-side."""
    import hashlib

    import pandas as pd

    from app.config import REFERENCE_REPO
    from app.query.tasks import load_scorers

    s = load_scorers(pack)
    d = pd.read_csv(REFERENCE_REPO / PAPER_LIT_TABLE)
    if blocks:
        chosen = blocks
    else:
        key = lambda b: hashlib.sha256(f"{seed}:{b}".encode()).hexdigest()  # noqa: E731
        chosen = [b for _, g in d.groupby("arm") for b in sorted(g.block_id.unique(), key=key)[:n_per_arm]]
    batches, arms = [], {}
    for b in chosen:
        g = d[d.block_id == b]
        items = s.paper_grader_items(g)
        units = {g.report_gene_target.iloc[0]} | {c for it in items for c in it["comparators"]}
        batches.append({"batch_id": b, "view": s.PAPER_ARM_VIEWS[g.arm.iloc[0]], "units": sorted(units),
                        "items": items})
        arms.update(dict(zip(g.candidate_id, g.arm, strict=True)))
    return batches, arms


def release_lit_batches(pack, releases: dict[str, tuple[str, str]],
                        units: set[str] | None = None) -> tuple[list[dict], dict, dict]:
    """One batch per unit report in each local release. ``releases``: path -> (arm label, view the agent used);
    ``units`` restricts every release to those units (e.g. the R3 source profiles of a full main-wave release)."""
    import hashlib
    from pathlib import Path

    from app.query.tasks import load_scorers

    s = load_scorers(pack)
    batches, arms, origin = [], {}, {}
    for path, (arm, view) in releases.items():
        rows = [json.loads(x) for x in (Path(path) / "ledgers/findings.jsonl").read_text().splitlines()]
        by_unit: dict[str, list] = {}
        for r in rows:
            by_unit.setdefault(r["unit_id"], []).append(r)
        for unit, fs in sorted(by_unit.items()):
            if units is not None and unit not in units:
                continue
            items = s.findings_items(fs)
            if not items:
                continue
            # Batch and item ids are opaque: the agent sees its task id in its working directory, and the same
            # unit name can appear in two arms. The mapping back to (release, unit, finding) stays here.
            batch_id = "b" + hashlib.sha256(f"{path}|{unit}".encode()).hexdigest()[:10]
            for it in items:
                src = it["item_id"]
                it["item_id"] = "i" + hashlib.sha256(f"{path}|{src}".encode()).hexdigest()[:10]
                arms[it["item_id"]] = arm
                origin[it["item_id"]] = {"release": Path(path).name, "source_item": src}
            batches.append({"batch_id": batch_id, "view": view,
                            "units": sorted({unit} | {c for it in items for c in it["comparators"]}), "items": items})
    return batches, arms, origin


async def adjudicate_start(a) -> None:
    from app.packs import load_pack
    from app.query.tasks import build_item_tasks, load_query_spec
    from app.temporal.workflows import QueryBatchWorkflow

    pack = load_pack(a.pack)
    spec = load_query_spec(pack, "literature_flag")
    if a.releases:  # "path:arm:view,path:arm:view"
        rel = {p: (arm, view) for p, arm, view in (x.split(":") for x in a.releases.split(","))}
        units = set(open(a.units_file).read().split()) if a.units_file else None
        batches, arms, origin = release_lit_batches(pack, rel, units)
        context = {"arms": arms, "origin": origin}
    else:
        batches, arms = paper_lit_batches(pack, a.n_per_arm, a.seed, a.blocks.split(",") if a.blocks else None)
        context = {"arms": arms, "truth": PAPER_LIT_TABLE}
    tasks = build_item_tasks(pack, spec, batches, campaign=a.campaign)
    # Full tasks, the item -> arm/origin context and the per-item score live on disk: at full-wave scale they
    # exceed Temporal's payload limit.
    from app.config import WORKSPACE_ROOT
    from app.query.tasks import write_task_stubs

    work = WORKSPACE_ROOT / "queries" / a.campaign
    stubs = write_task_stubs(tasks, work / "tasks")
    (work / "score_context.json").write_text(json.dumps(context))
    wf = {"campaign_id": a.campaign, "pack": a.pack, "query": "literature_flag", "tasks": stubs,
          "max_concurrent": a.max_concurrent, "max_attempts": a.max_attempts, "answer_file": "answer.jsonl",
          "score_context": {"context_ref": str(work / "score_context.json"),
                            "score_out": str(WORKSPACE_ROOT / "results" / f"{a.campaign}.score.json")},
          "agent": {"model": a.model, "budget_usd": a.budget, "timeout_s": a.timeout_s, "auth": a.auth,
                    "protected": True},
          "admission": _admission(a)}
    client = await _client()
    h = await client.start_workflow(QueryBatchWorkflow.run, wf, id=a.campaign, task_queue=TASK_QUEUE)
    print(json.dumps({"started": h.id, "tasks": len(tasks), "items": len(arms)}, indent=1))


def r3_arms(pack, k: int, seed: int) -> dict[str, dict]:
    """R3 identity-shuffle design: ``k`` source profiles (stratified by signal bin), each analysed three times —
    under its true label (full view), a within-screen relabel, and an out-of-screen relabel."""
    import csv
    import hashlib

    shuffles = pack.root / "evals/shuffles"
    within = {r["original_gene"]: r for r in csv.DictReader(open(shuffles / "within_screen.csv"))}
    out = {r["original_gene"]: r for r in csv.DictReader(open(shuffles / "out_of_screen.csv"))}
    key = lambda g: hashlib.sha256(f"r3:{seed}:{g}".encode()).hexdigest()  # noqa: E731
    by_bin: dict[str, list[str]] = {}
    for g in sorted(set(within) & set(out)):
        by_bin.setdefault(within[g]["signal_bin"], []).append(g)
    bins = sorted(by_bin)
    chosen = []
    if k >= sum(map(len, by_bin.values())):  # the full design: every relabeled profile
        chosen = sorted(g for gs in by_bin.values() for g in gs)
    for i in range(len(chosen), k):
        b = bins[i % len(bins)]
        pool = sorted(set(by_bin[b]) - set(chosen), key=key)
        chosen.append(pool[0])
    return {"unshuffled": {"view": "full", "units": sorted(chosen), "source": {g: g for g in chosen}},
            "within": {"view": "shuffled_within", "units": sorted(within[g]["new_gene"] for g in chosen),
                       "source": {within[g]["new_gene"]: g for g in chosen}},
            "out": {"view": "shuffled_out", "units": sorted(out[g]["new_gene"] for g in chosen),
                    "source": {out[g]["new_gene"]: g for g in chosen}}}


async def synthesize_start(a) -> None:
    from pathlib import Path

    from app.config import WORKSPACE_ROOT
    from app.fs.publisher import verify_release
    from app.temporal.workflows import SynthesisWorkflow

    rel = Path(a.release).resolve()
    rep = verify_release(rel)
    if not rep.ok:
        raise SystemExit(f"source release fails verification: {rep.errors}")
    spec = {"campaign_id": a.campaign, "pack": a.pack, "release": str(rel),
            "work": str(WORKSPACE_ROOT / "synthesis" / a.campaign),
            "release_id": a.release_id or f"{a.campaign}-claims",
            "max_concurrent": a.max_concurrent, "max_attempts": a.max_attempts,
            "agent": {"model": a.model, "budget_usd": a.budget, "timeout_s": a.timeout_s, "auth": a.auth},
            "admission": _admission(a)}
    client = await _client()
    h = await client.start_workflow(SynthesisWorkflow.run, spec, id=a.campaign, task_queue=TASK_QUEUE)
    print(json.dumps({"started": h.id, "release": rel.name, "work": spec["work"]}))


async def group_a_start(a) -> None:
    """Group A: one agent over the whole unit set with a budget matched to the per-unit wave it is compared to."""
    from app.packs import load_pack
    from app.query.tasks import build_set_task, load_query_spec
    from app.temporal.workflows import QueryBatchWorkflow

    pack = load_pack(a.pack)
    spec = load_query_spec(pack, "atlas_top_findings")
    units = [u for u in open(a.units_file).read().split() if u]
    task = build_set_task(pack, spec, units, a.view, campaign=a.campaign, task_id="atlas_top_findings",
                          expected_ids=[f"T{i:02d}" for i in range(1, 31)])
    wf = {"campaign_id": a.campaign, "pack": a.pack, "query": "atlas_top_findings", "tasks": [task],
          "collect_only": True, "max_concurrent": 1, "max_attempts": a.max_attempts,
          "agent": {"model": a.model, "budget_usd": a.budget, "timeout_s": a.timeout_s, "auth": a.auth},
          "timeouts": {"await_s": a.timeout_s + 3600},
          "admission": _admission(a)}
    client = await _client()
    h = await client.start_workflow(QueryBatchWorkflow.run, wf, id=a.campaign, task_queue=TASK_QUEUE)
    print(json.dumps({"started": h.id, "units": len(units), "budget_usd": a.budget}))


async def scaling_start(a) -> None:
    """R4 single arm: one agent per (seed, N) target set, on the paper's own target lists."""
    from app.evals import r4
    from app.packs import load_pack
    from app.query.tasks import build_target_set_tasks, load_query_spec
    from app.temporal.workflows import QueryBatchWorkflow

    pack = load_pack(a.pack)
    spec = load_query_spec(pack, "scaling_literature_flags")
    univ = r4.universe()
    scales = {int(x) for x in a.scales.split(",")} if a.scales else None
    seeds = {int(x) for x in a.seeds.split(",")} if a.seeds else None
    runs = [{"task_id": f"s{r['seed']:03d}-n{r['scale']:04d}", "targets": r["targets"],
             "pairs": [[t, c] for t in r["targets"] for c in sorted(univ.get(t, ()))]}
            for r in r4.paper_runs()
            if (scales is None or r["scale"] in scales) and (seeds is None or r["seed"] in seeds)]
    tasks = build_target_set_tasks(pack, spec, runs, campaign=a.campaign)
    wf = {"campaign_id": a.campaign, "pack": a.pack, "query": spec.name, "tasks": tasks, "collect_only": True,
          "max_concurrent": a.max_concurrent, "max_attempts": a.max_attempts,
          "agent": {"model": a.model, "budget_usd": a.budget, "timeout_s": a.timeout_s, "auth": a.auth,
                    "protected": True},
          "timeouts": {"await_s": a.timeout_s + 3600},
          "admission": _admission(a)}
    client = await _client()
    h = await client.start_workflow(QueryBatchWorkflow.run, wf, id=a.campaign, task_queue=TASK_QUEUE)
    print(json.dumps({"started": h.id, "runs": [r["task_id"] for r in runs],
                      "pairs": {r["task_id"]: len(r["pairs"]) for r in runs}}, indent=1))


async def wave_status(a) -> None:
    client = await _client()
    h = client.get_workflow_handle(a.campaign)
    desc = await h.describe()
    out = {"campaign": a.campaign, "status": desc.status.name if desc.status else None}
    children = []
    async for wf in client.list_workflows(f'WorkflowId STARTS_WITH "{a.campaign}--"'):
        children.append({"id": wf.id, "status": wf.status.name if wf.status else None})
    out["units"] = children
    if desc.status and desc.status.name == "COMPLETED":
        out["result"] = await h.result()
    print(json.dumps(out, indent=2))


def entities_cmd(a) -> None:
    """Extraction runs no-tools model calls on this machine (as other graders do); graph and score are local."""
    from pathlib import Path

    from app.leakage.probes import costed_ask
    from app.packs import load_pack
    from app.synthesis.entities import build_graph, extract, extraction_items
    from app.synthesis.scoring import entity_convergence, load_scoring, score_findings

    release, out, pack = Path(a.release), Path(a.out), load_pack(a.pack)
    out.mkdir(parents=True, exist_ok=True)
    if a.ecmd == "extract":
        res = extract(extraction_items(release), costed_ask(out / "extract_cost.jsonl"), model=a.model,
                      workers=a.workers, cache=out / "extract_cache.jsonl")
        (out / "extractions.json").write_text(json.dumps(res))
        print(json.dumps({"findings": len(res), "with_entities": sum(1 for v in res.values() if v)}))
    elif a.ecmd == "graph":
        stats = build_graph(release, json.loads((out / "extractions.json").read_text()),
                            set(pack.taxonomy.get("contexts", [])), out)
        print(json.dumps(stats, indent=1))
    else:
        rows = [json.loads(x) for led in ("findings", "null_findings")
                if (release / f"ledgers/{led}.jsonl").exists()
                for x in (release / f"ledgers/{led}.jsonl").read_text().splitlines() if x.strip()]
        interest = {}
        if a.so_what:
            for x in Path(a.so_what).read_text().splitlines():
                r = json.loads(x)
                interest[r["id"]] = r["grade"].get("interest")
        scores = score_findings(rows, load_scoring(pack.root), entity_convergence(out), interest)
        (out / "facet_scores.json").write_text(json.dumps(scores))
        print(json.dumps({"scored": len(scores)}))


def corpus_build(a) -> None:
    import csv
    import subprocess
    from pathlib import Path

    from app.config import WORKSPACE_ROOT
    from app.corpus.build import build_corpus
    from app.fs.publisher import verify_release

    release = Path(a.release)
    rep = verify_release(release)
    if not rep.ok:
        raise SystemExit(f"{release.name} fails verification: {rep.errors[:3]}")
    exclude = None
    if a.exclude_file:
        text = Path(a.exclude_file).read_text()
        exclude = ({r["target_name"] for r in csv.DictReader(text.splitlines())} if a.exclude_file.endswith(".csv")
                   else set(text.split()))
    out = WORKSPACE_ROOT / "corpora" / a.id
    manifest = build_corpus(release, Path(a.claims) if a.claims else None, out, a.id, exclude,
                            redact=a.redact_counts)
    subprocess.run(["modal", "volume", "put", "discovery1000-runs", str(out), f"corpora/{a.id}"], check=True)
    print(json.dumps(manifest, indent=1))


def followup_cmd(a) -> None:
    """Phase 4: ``run`` the adaptive follow-up loop (Group E); ``control`` the equal-cost single-pass waves (D+)."""
    from pathlib import Path

    from app.config import WORKSPACE_ROOT
    from app.evals.followup import LoopPolicy
    from app.evals.run_followup import FollowupContext, control_waves, followup_loop
    from app.leakage.probes import costed_ask
    from app.packs import load_pack

    pack = load_pack(a.pack)
    work = WORKSPACE_ROOT / "followup" / a.id
    work.mkdir(parents=True, exist_ok=True)
    screen = set((pack.root / "evals/screen_units.txt").read_text().split())
    unit_agent = {"model": a.model, "budget_usd": a.budget, "timeout_s": a.timeout_s, "auth": "oauth"}
    releases = WORKSPACE_ROOT / "releases"
    if a.fcmd == "control":
        out = asyncio.run(control_waves(a.id, a.target_usd, pack, pack.pack_id, sorted(screen), screen, work,
                                        releases, unit_agent, a.unit_cost))
        print(json.dumps(out, indent=1)[:4000])
        return
    adjudication = [it for f in a.adjudication for it in json.loads(Path(f).read_text())["items"]]
    tasks = pack.root / "evals/tasks"
    ctx = FollowupContext(Path(a.main_release), Path(a.claims_release), json.loads(Path(a.numeric).read_text()),
                          json.loads(Path(a.citations).read_text()), adjudication,
                          (tasks / "so-what/rung_criterion.md").read_text(), Path(a.grade_cache),
                          ask=costed_ask(work / "so_what.cost.jsonl"))
    policy = LoopPolicy(budget_usd=a.budget_usd, wave_units=a.wave_units, max_waves=a.max_waves,
                        explore_frac=a.explore_frac, min_yield_per_usd=a.min_yield)
    planner_agent = {"model": a.planner_model, "budget_usd": a.planner_budget, "timeout_s": 2400, "auth": "oauth"}
    out = asyncio.run(followup_loop(ctx, pack, pack.pack_id, a.id, policy, a.corpus, screen, screen, work, releases,
                                    unit_agent, planner_agent, seeds_per_wave=a.seeds, unit_cost_est=a.unit_cost,
                                    plan_only=a.plan_only))
    print(json.dumps(out, indent=1)[:4000])


def main(argv=None) -> int:
    logging.basicConfig(level=logging.INFO)
    p = argparse.ArgumentParser(prog="discovery1000")
    sub = p.add_subparsers(dest="cmd", required=True)
    s = sub.add_parser("serve")
    s.add_argument("--auth", default="oauth", choices=["oauth", "api"])
    s.add_argument("--max-active", type=int, default=20, help="simultaneous agent jobs across all campaigns")
    s.add_argument("--launches-per-minute", type=float, default=12.0)
    w = sub.add_parser("wave")
    wsub = w.add_subparsers(dest="wcmd", required=True)
    ws = wsub.add_parser("start")
    ws.add_argument("--campaign", required=True)
    ws.add_argument("--units")
    ws.add_argument("--pack", default="perturbseq-shi2026")
    ws.add_argument("--view", default="full")
    ws.add_argument("--model", default="haiku")
    ws.add_argument("--budget", type=float, default=3.0)
    ws.add_argument("--timeout-s", type=int, default=2400)
    ws.add_argument("--auth", default="oauth", choices=["oauth", "api"])
    ws.add_argument("--max-concurrent", type=int, default=10)
    ws.add_argument("--max-attempts", type=int, default=2)
    ws.add_argument("--release-id")
    ws.add_argument("--units-file", help="whitespace-separated unit list (instead of --units)")
    ws.add_argument("--briefs-file", help="follow-up wave: JSON Lines {unit_id, brief}; units default to its units")
    ws.add_argument("--corpus", help="frozen corpus id (runs Volume corpora/<id>) attached to every unit")
    ws.add_argument("--publish-timeout-s", type=int, default=3600, help="release publication (Modal limit 4 h)")
    ws.add_argument("--campaign-budget", type=float, help="USD ceiling for the whole campaign")
    ws.add_argument("--priority", type=int, default=0)
    ws.add_argument("--wait", action="store_true")
    wst = wsub.add_parser("status")
    wst.add_argument("--campaign", required=True)
    ev = sub.add_parser("eval")
    evsub = ev.add_subparsers(dest="ecmd", required=True)
    es = evsub.add_parser("start")
    es.add_argument("--campaign", required=True)
    es.add_argument("--query", required=True)
    es.add_argument("--pack", default="perturbseq-shi2026")
    es.add_argument("--targets")
    es.add_argument("--n-targets", type=int, default=20)
    es.add_argument("--seed", type=int, default=0)
    es.add_argument("--model", default="haiku")
    es.add_argument("--budget", type=float, default=3.0)
    es.add_argument("--timeout-s", type=int, default=2400)
    es.add_argument("--auth", default="oauth", choices=["oauth", "api"])
    es.add_argument("--max-concurrent", type=int, default=10)
    es.add_argument("--max-attempts", type=int, default=2)
    es.add_argument("--campaign-budget", type=float, help="USD ceiling for the whole campaign")
    es.add_argument("--priority", type=int, default=0)
    es.add_argument("--wait", action="store_true")
    es.add_argument("--corpus", help="frozen report corpus id (see `corpus build`) for distributed-arm queries")
    ad = sub.add_parser("adjudicate", help="literature adjudication of the paper's graded findings (calibration)")
    adsub = ad.add_subparsers(dest="acmd", required=True)
    ads = adsub.add_parser("start")
    ads.add_argument("--campaign", required=True)
    ads.add_argument("--pack", default="perturbseq-shi2026")
    ads.add_argument("--n-per-arm", type=int, default=10)
    ads.add_argument("--blocks", help="explicit paper block ids (overrides sampling)")
    ads.add_argument("--releases", help="adjudicate our releases instead: path:arm:view[,path:arm:view...]")
    ads.add_argument("--units-file", help="with --releases: only these units (whitespace-separated)")
    ads.add_argument("--seed", type=int, default=0)
    ads.add_argument("--model", default="haiku")
    ads.add_argument("--budget", type=float, default=3.0)
    ads.add_argument("--timeout-s", type=int, default=2400)
    ads.add_argument("--auth", default="oauth", choices=["oauth", "api"])
    ads.add_argument("--max-concurrent", type=int, default=10)
    ads.add_argument("--max-attempts", type=int, default=2)
    ads.add_argument("--campaign-budget", type=float)
    ads.add_argument("--priority", type=int, default=0)
    sy = sub.add_parser("synthesize", help="cross-unit claim synthesis over a local, verified wave release")
    sysub = sy.add_subparsers(dest="scmd", required=True)
    sys_ = sysub.add_parser("start")
    sys_.add_argument("--campaign", required=True)
    sys_.add_argument("--release", required=True, help="local path of a verified unit-wave release")
    sys_.add_argument("--release-id")
    sys_.add_argument("--pack", default="perturbseq-shi2026")
    sys_.add_argument("--model", default="haiku")
    sys_.add_argument("--budget", type=float, default=3.0)
    sys_.add_argument("--timeout-s", type=int, default=2400)
    sys_.add_argument("--auth", default="oauth", choices=["oauth", "api"])
    sys_.add_argument("--max-concurrent", type=int, default=10)
    sys_.add_argument("--max-attempts", type=int, default=2)
    sys_.add_argument("--campaign-budget", type=float)
    sys_.add_argument("--priority", type=int, default=0)
    ga = sub.add_parser("group-a", help="monolithic single-agent baseline over a unit set")
    gasub = ga.add_subparsers(dest="gcmd", required=True)
    gas = gasub.add_parser("start")
    gas.add_argument("--campaign", required=True)
    gas.add_argument("--units-file", required=True)
    gas.add_argument("--view", default="full")
    gas.add_argument("--pack", default="perturbseq-shi2026")
    gas.add_argument("--model", default="haiku")
    gas.add_argument("--budget", type=float, required=True, help="match the per-unit wave's total spend")
    gas.add_argument("--timeout-s", type=int, default=3 * 3600 - 600)
    gas.add_argument("--auth", default="oauth", choices=["oauth", "api"])
    gas.add_argument("--max-attempts", type=int, default=1)
    gas.add_argument("--campaign-budget", type=float)
    gas.add_argument("--priority", type=int, default=0)
    sc = sub.add_parser("scaling", help="R4 single-agent workload sweep on the paper's target sets")
    scsub = sc.add_subparsers(dest="sccmd", required=True)
    scs = scsub.add_parser("start")
    scs.add_argument("--campaign", required=True)
    scs.add_argument("--pack", default="perturbseq-shi2026")
    scs.add_argument("--scales", help="subset of N, e.g. 1,3,10 (default: all eight)")
    scs.add_argument("--seeds", help="subset of seeds, e.g. 17 (default: 17,29,43)")
    scs.add_argument("--model", default="haiku")
    scs.add_argument("--budget", type=float, default=10.0, help="per-run USD budget")
    scs.add_argument("--timeout-s", type=int, default=3 * 3600 - 600)
    scs.add_argument("--auth", default="oauth", choices=["oauth", "api"])
    scs.add_argument("--max-concurrent", type=int, default=8)
    scs.add_argument("--max-attempts", type=int, default=2)
    scs.add_argument("--campaign-budget", type=float)
    scs.add_argument("--priority", type=int, default=0)
    sub.add_parser("admission")
    cp = sub.add_parser("corpus", help="build a frozen report corpus from a local release and upload it")
    cpsub = cp.add_subparsers(dest="ccmd", required=True)
    cb = cpsub.add_parser("build")
    cb.add_argument("--id", required=True)
    cb.add_argument("--release", required=True, help="local path of a verified unit-wave release")
    cb.add_argument("--claims", help="local claims directory of a synthesis release (…/claims)")
    cb.add_argument("--exclude-file", help="units that must be absent (e.g. held-out targets)")
    cb.add_argument("--redact-counts", action="store_true",
                    help="strip per-perturbation cell counts (required for the R6 depletion task)")
    en = sub.add_parser("entities", help="entity extraction wave, rule-based dedup, graph projection, facet scores")
    ensub = en.add_subparsers(dest="ecmd", required=True)
    for name in ("extract", "graph", "score"):
        e = ensub.add_parser(name)
        e.add_argument("--release", required=True, help="local path of a verified unit-wave release")
        e.add_argument("--out", required=True, help="graph directory (extractions, nodes, relationships, scores)")
        e.add_argument("--pack", default="perturbseq-shi2026")
    ensub.choices["extract"].add_argument("--model", default="haiku")
    ensub.choices["extract"].add_argument("--workers", type=int, default=8)
    ensub.choices["score"].add_argument("--so-what", help="so-what grade cache (JSONL {id, grade}) for priority")
    fu = sub.add_parser("followup", help="Phase 4 adaptive follow-up waves (E) and the equal-cost control (D+)")
    fusub = fu.add_subparsers(dest="fcmd", required=True)
    for name in ("run", "control"):
        f = fusub.add_parser(name)
        f.add_argument("--id", required=True)
        f.add_argument("--pack", default="perturbseq-shi2026")
        f.add_argument("--model", default="haiku")
        f.add_argument("--budget", type=float, default=3.0, help="per unit agent")
        f.add_argument("--timeout-s", type=int, default=2400)
        f.add_argument("--unit-cost", type=float, default=0.25, help="expected USD per unit (sizing)")
    fr, fc = fusub.choices["run"], fusub.choices["control"]
    fr.add_argument("--main-release", required=True)
    fr.add_argument("--claims-release", required=True)
    fr.add_argument("--numeric", required=True, help="verify_numeric_claims JSON of the main release")
    fr.add_argument("--citations", required=True, help="verify_release_citations JSON of the main release")
    fr.add_argument("--adjudication", nargs="*", default=[], help="literature adjudication score JSON(s)")
    fr.add_argument("--grade-cache", required=True, help="so-what grade cache (shared with the group evaluation)")
    fr.add_argument("--corpus", required=True)
    fr.add_argument("--budget-usd", type=float, required=True, help="planner + follow-up waves, all iterations")
    fr.add_argument("--wave-units", type=int, default=40)
    fr.add_argument("--max-waves", type=int, default=3)
    fr.add_argument("--explore-frac", type=float, default=0.2)
    fr.add_argument("--min-yield", type=float, default=0.5, help="new bar-clearing items per USD")
    fr.add_argument("--seeds", type=int, default=60, help="seed results per planning round")
    fr.add_argument("--plan-only", action="store_true",
                    help="one more planning round (next experiments) after the loop stopped; no wave")
    fr.add_argument("--planner-model", default="sonnet")
    fr.add_argument("--planner-budget", type=float, default=3.0)
    fc.add_argument("--target-usd", type=float, required=True, help="E's total spend (planner + waves)")
    pk = sub.add_parser("pack")
    pk.add_argument("action", choices=["validate"])
    pk.add_argument("pack")
    a = p.parse_args(argv)
    if a.cmd == "serve":
        from app.temporal.admission import AdmissionPolicy
        from app.temporal.worker import serve

        asyncio.run(serve(a.auth, policy=AdmissionPolicy(max_active=a.max_active,
                                                         launches_per_minute=a.launches_per_minute)))
    elif a.cmd == "wave" and a.wcmd == "start":
        asyncio.run(wave_start(a))
    elif a.cmd == "wave" and a.wcmd == "status":
        asyncio.run(wave_status(a))
    elif a.cmd == "eval" and a.ecmd == "start":
        asyncio.run(eval_start(a))
    elif a.cmd == "adjudicate" and a.acmd == "start":
        asyncio.run(adjudicate_start(a))
    elif a.cmd == "synthesize" and a.scmd == "start":
        asyncio.run(synthesize_start(a))
    elif a.cmd == "group-a" and a.gcmd == "start":
        asyncio.run(group_a_start(a))
    elif a.cmd == "scaling" and a.sccmd == "start":
        asyncio.run(scaling_start(a))
    elif a.cmd == "admission":
        from app.config import WORKSPACE_ROOT
        from app.temporal.admission import Admission

        adm = Admission(WORKSPACE_ROOT / "control/_admission")
        snap = adm.snapshot()
        snap["spent"] = {p.stem: round(adm.spent(p.stem), 4) for p in sorted((adm.root / "released").glob("*.jsonl"))}
        print(json.dumps(snap, indent=2))
    elif a.cmd == "corpus" and a.ccmd == "build":
        corpus_build(a)
    elif a.cmd == "followup":
        followup_cmd(a)
    elif a.cmd == "entities":
        entities_cmd(a)
    elif a.cmd == "pack":
        from app.packs import load_pack, validate_pack

        errs = validate_pack(load_pack(a.pack))
        print(json.dumps({"pack": a.pack, "ok": not errs, "errors": errs}, indent=2))
        return 1 if errs else 0
    return 0


if __name__ == "__main__":
    sys.exit(main())
