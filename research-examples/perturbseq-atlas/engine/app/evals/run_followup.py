"""Driver for Phase 4: adaptive follow-up waves (Group E) and the equal-cost single-pass control (Group D+).

Resumable: every step records its result in ``<work>/state.json`` and is skipped when already recorded, so the
driver can be restarted after an orchestrator restart or a crash. Launches go through the same Temporal
workflows as the main waves; verification uses the same deterministic checks; nothing is published by agents.
"""

from __future__ import annotations

import asyncio
import json
import random
import subprocess
from dataclasses import asdict
from pathlib import Path

from app.evals.followup import LoopPolicy, gate, seed_items, select_followups, stop_reason, wave_yield
from app.evals.groups import (
    claim_candidates,
    finding_candidates,
    finding_fails,
    pool_candidates,
    render_claim,
    render_finding,
    verification_failures,
)
from app.evals.so_what import grade_items

PLANNER_SEEDS_PER_TASK = 6


class FollowupContext:
    """The D pool: main findings and claims, their grades and verification, and the literature flags."""

    def __init__(self, main_release: Path, claims_release: Path, numeric: dict, citations: dict,
                 adjudication_items: list[dict], criterion: str, grade_cache: Path, ask=None):
        self.findings, self.evidence, _ = finding_candidates(main_release)
        self.claims, self.contrib = claim_candidates(claims_release)
        for cid, xs in self.contrib.items():
            self.claims[cid] = {**self.claims[cid], "contributions": [
                {**x, "summary": self.findings.get(x["finding_doc_id"], {}).get("summary", "")} for x in xs]}
        adj = {it["source_item"]: it for it in adjudication_items if it.get("source_item")}
        self.lit = {k: v["flag"] for k, v in adj.items() if v.get("flag")}
        bad = verification_failures(numeric, adj, citations)
        failing = {d for d, f in self.findings.items() if finding_fails(f, bad)}
        failing_claims = {cid for cid, xs in self.contrib.items()
                          if any(x["role"] == "ANCHORS" and x["finding_doc_id"] in failing for x in xs)}
        self.eligible = (set(self.findings) - failing) | (set(self.claims) - failing_claims)
        self.criterion, self.grade_cache, self.ask = criterion, grade_cache, ask
        self.grades = self.grade({**self.findings, **self.claims})

    def grade(self, items: dict[str, dict]) -> dict[str, dict]:
        kw = {"ask": self.ask} if self.ask is not None else {}
        return grade_items(items, self.criterion, cache=self.grade_cache, **kw)

    def bar(self, rank: int = 100) -> float:
        """Interest of D's ``rank``-th eligible item: the bar a follow-up result must clear to count as yield."""
        xs = sorted((self.grades[k]["interest"] for k in self.eligible if k in self.grades), reverse=True)
        return xs[min(rank, len(xs)) - 1] if xs else 0.0

    def add_pool(self, findings: dict, evidence: dict, passing: set[str]) -> None:
        self.findings.update(findings)
        self.evidence.update(evidence)
        self.eligible |= passing

    def seed_record(self, s: dict) -> dict:
        k = s["item_id"]
        if k in self.claims:
            row, units = render_claim(self.claims[k], self.contrib[k], self.findings, self.evidence), sorted(
                {x["finding_doc_id"].split(":")[0] for x in self.contrib[k]})
        else:
            row, units = render_finding(self.findings[k], self.evidence), [self.findings[k]["unit_id"]]
        units = sorted({u.split("/")[-1] for u in units})  # follow-up findings are namespaced <prefix>/<unit>
        return {"item_id": k, "kind": "claim" if k in self.claims else "finding", "perturbations": units, **row,
                "open_question": s["open_question"], "so_what_interest": s["so_what"]["interest"],
                "so_what_note": s["so_what"].get("why", ""), "literature_flag": self.lit.get(k)}


def _load(path: Path) -> dict:
    return json.loads(path.read_text()) if path.exists() else {}


def _save(path: Path, state: dict) -> None:
    tmp = path.with_suffix(".tmp")
    tmp.write_text(json.dumps(state, indent=1))
    tmp.replace(path)


async def _result(client, workflow_id: str) -> dict:
    return await client.get_workflow_handle(workflow_id).result(rpc_timeout=None)


def _read_answers(campaign: str, winners: dict[str, str | None]) -> list[dict]:
    import modal

    read = modal.Function.from_name("discovery1000", "read_run_file")
    args = [(campaign, t, w, "answer.jsonl") for t, w in winners.items() if w]
    return [json.loads(x) for txt in read.starmap(args) for x in txt.splitlines() if x.strip()]


def _download_release(release_id: str, root: Path) -> Path:
    dest = root / release_id
    if not dest.exists():
        subprocess.run(["modal", "volume", "get", "discovery1000-runs", f"releases/{release_id}", str(root)],
                       check=True, capture_output=True)
    return dest


def verify_wave(release: Path, campaign: str, pack, pack_ref: str, screen: set[str]) -> dict:
    import modal

    from app.fs.publisher import verify_release
    from app.verify.citations import verify_release_citations
    from app.verify.numeric import verify_numeric_claims

    rep = verify_release(release)
    if not rep.ok:
        return {"release_ok": False, "errors": rep.errors[:5]}
    lookup_fn = modal.Function.from_name("discovery1000", "lookup_de_rows")
    numeric = verify_numeric_claims(release, pack, lambda keys: lookup_fn.remote(keys, view="full",
                                                                                 pack_ref=pack_ref), screen)
    citations = verify_release_citations(release)
    scan = modal.Function.from_name("discovery1000", "scan_transcripts").remote([campaign], pack_ref=pack_ref)
    return {"release_ok": True, "numeric": numeric, "citations": citations,
            "leaks": len(scan[campaign]["leaked"]), "attempts_scanned": scan[campaign]["attempts"]}


async def run_wave(client, campaign: str, pack_ref: str, units: list[str], agent: dict, admission: dict,
                   briefs: dict[str, str] | None = None, corpus: str | None = None, max_concurrent: int = 20) -> dict:
    from app.cli import TASK_QUEUE
    from app.temporal.workflows import UnitWaveWorkflow

    spec = {"campaign_id": campaign, "pack": pack_ref, "data_view": "full", "units": units,
            "max_concurrent": max_concurrent, "max_attempts": 3, "release_id": f"{campaign}-wave1",
            "agent": agent, "timeouts": {"publish_s": 3600}, "admission": admission}
    if briefs:
        spec["briefs"] = briefs
    if corpus:
        spec["corpus"] = corpus
    try:
        await client.start_workflow(UnitWaveWorkflow.run, spec, id=campaign, task_queue=TASK_QUEUE)
    except Exception as exc:  # already started (resume): wait for the existing run
        if "already" not in str(exc).lower():
            raise
    return await _result(client, campaign)


async def run_planner(client, campaign: str, pack, seeds: list[dict], corpus: str, agent: dict, admission: dict,
                      work: Path) -> tuple[list[dict], float]:
    from app.cli import TASK_QUEUE
    from app.query.tasks import build_item_tasks, load_query_spec, write_task_stubs
    from app.temporal.workflows import QueryBatchWorkflow

    spec = load_query_spec(pack, "followup_plan")
    batches = [{"batch_id": f"fp{i // PLANNER_SEEDS_PER_TASK + 1:03d}", "view": None, "units": [],
                "items": seeds[i:i + PLANNER_SEEDS_PER_TASK]} for i in range(0, len(seeds), PLANNER_SEEDS_PER_TASK)]
    tasks = [{**t, "corpus": corpus} for t in build_item_tasks(pack, spec, batches, campaign=campaign)]
    stubs = write_task_stubs(tasks, work / campaign / "tasks")
    qspec = {"campaign_id": campaign, "pack": pack.pack_id, "query": "followup_plan", "tasks": stubs,
             "collect_only": True, "max_concurrent": 10, "max_attempts": 3, "agent": agent, "timeouts": {},
             "admission": admission}
    try:
        await client.start_workflow(QueryBatchWorkflow.run, qspec, id=campaign, task_queue=TASK_QUEUE)
    except Exception as exc:
        if "already" not in str(exc).lower():
            raise
    res = await _result(client, campaign)
    return await asyncio.to_thread(_read_answers, campaign, res["winners"]), res["cost_usd"]


async def followup_loop(ctx: FollowupContext, pack, pack_ref: str, run_id: str, policy: LoopPolicy, corpus: str,
                        universe: set[str], screen: set[str], work: Path, releases_root: Path,
                        unit_agent: dict, planner_agent: dict, seeds_per_wave: int = 60, seed: int = 20261027,
                        unit_cost_est: float = 0.25, planner_cost_est: float = 12.0, plan_only: bool = False) -> dict:
    """``plan_only``: after the loop has stopped, run one more planning round over the final pool and record its
    proposals as next experiments, without a wave (the iteration is marked ``plan_only`` and never accepted)."""
    from app.cli import _client

    work.mkdir(parents=True, exist_ok=True)
    state_path = work / "state.json"
    state = _load(state_path) or {"run_id": run_id, "policy": asdict(policy), "iterations": []}
    client = await _client()
    bar = ctx.bar()
    state["yield_bar_interest"] = bar
    seeded = {s for it in state["iterations"] for s in it.get("seed_ids", [])}
    for it in state["iterations"]:  # restore accepted pools
        if it.get("accepted"):
            fs, ev, ok = pool_candidates(Path(it["release"]), it["prefix"], it["verification"]["numeric"],
                                         it["verification"]["citations"])
            ctx.add_pool(fs, ev, ok)
            ctx.grades.update(ctx.grade(fs))
    while True:
        done = [it for it in state["iterations"] if "accepted" in it]
        spent = sum(it.get("cost_usd", 0) for it in state["iterations"])
        open_it = next((it for it in state["iterations"] if "accepted" not in it), None)
        if open_it is None:
            reason = stop_reason([{"accepted": it["accepted"], "yield_per_usd": it.get("yield_per_usd")}
                                  for it in done], spent, planner_cost_est + policy.wave_units * unit_cost_est,
                                 policy)
            if plan_only and any(it.get("plan_only") for it in state["iterations"]):
                return state
            if reason and not plan_only:
                state["stopped"] = reason
                _save(state_path, state)
                return state
            n = len(state["iterations"]) + 1
            open_it = {"n": n, "prefix": f"{run_id}w{n}", "planner_campaign": f"{run_id}-plan{n}",
                       "wave_campaign": f"{run_id}-wave{n}"}
            seeds = seed_items({**ctx.findings, **ctx.claims}, ctx.grades, ctx.eligible, ctx.lit, seeds_per_wave,
                               exclude=seeded)
            if not seeds:
                state["stopped"] = "no_seeds"
                _save(state_path, state)
                return state
            open_it["seed_ids"] = [s["item_id"] for s in seeds]
            (work / f"seeds_{n}.jsonl").write_text("".join(json.dumps(ctx.seed_record(s)) + "\n" for s in seeds))
            state["iterations"].append(open_it)
            _save(state_path, state)
        n = open_it["n"]
        if "proposals" not in open_it:
            seeds = [json.loads(x) for x in (work / f"seeds_{n}.jsonl").read_text().splitlines()]
            props, cost = await run_planner(client, open_it["planner_campaign"], pack, seeds, corpus, planner_agent,
                                            {"attempt_budget_usd": planner_agent["budget_usd"] + 1.0,
                                             "campaign_budget_usd": planner_cost_est * 2, "priority": 3}, work)
            (work / f"proposals_{n}.jsonl").write_text("".join(json.dumps(p) + "\n" for p in props))
            open_it.update(proposals=len(props), planner_cost_usd=cost)
            _save(state_path, state)
        if plan_only:
            open_it.update(plan_only=True, accepted=False, gate_reasons=["plan only"], yield_per_usd=None,
                           cost_usd=open_it["planner_cost_usd"])
            _save(state_path, state)
            return state
        if "units" not in open_it:
            props = [json.loads(x) for x in (work / f"proposals_{n}.jsonl").read_text().splitlines()]
            chosen = select_followups(props, policy.wave_units, policy.explore_frac, seed + n, universe)
            (work / f"briefs_{n}.jsonl").write_text("".join(json.dumps(p) + "\n" for p in chosen))
            open_it["units"] = sorted(p["unit_id"] for p in chosen)
            open_it["selected_by"] = {p["unit_id"]: p["selected_by"] for p in chosen}
            if not chosen:  # every proposal skipped or outside the screen
                open_it.update(accepted=False, gate_reasons=["no follow-up selected"], yield_per_usd=None,
                               cost_usd=open_it["planner_cost_usd"])
                state["stopped"] = "no_followups"
                _save(state_path, state)
                return state
            _save(state_path, state)
        if "wave" not in open_it:
            briefs = {p["unit_id"]: p["brief"] for p in
                      (json.loads(x) for x in (work / f"briefs_{n}.jsonl").read_text().splitlines())}
            res = await run_wave(client, open_it["wave_campaign"], pack_ref, sorted(briefs), unit_agent,
                                 {"attempt_budget_usd": unit_agent["budget_usd"] + 1.0,
                                  "campaign_budget_usd": len(briefs) * unit_cost_est * 4, "priority": 3},
                                 briefs=briefs, corpus=corpus)
            open_it["wave"] = {"accepted": len(res["accepted"]), "failed": res["failed"],
                               "cost_usd": res["cost_usd"], "release_id": res["release"]["release_id"]}
            open_it["cost_usd"] = round(open_it["planner_cost_usd"] + res["cost_usd"], 4)
            _save(state_path, state)
        if "verification" not in open_it and not open_it["wave"]["release_id"]:  # every unit failed: nothing to verify
            open_it["verification"] = {"release_ok": False, "errors": ["no accepted units"]}
        if "verification" not in open_it:
            rel = await asyncio.to_thread(_download_release, open_it["wave"]["release_id"], releases_root)
            open_it["release"] = str(rel)
            open_it["verification"] = await asyncio.to_thread(verify_wave, rel, open_it["wave_campaign"], pack,
                                                              pack_ref, screen)
            _save(state_path, state)
        v = open_it["verification"]
        reasons = gate(v["numeric"], v["citations"], v["leaks"], policy) if v["release_ok"] else ["release invalid"]
        if reasons:  # rollback: the wave's findings never join the pool
            open_it.update(accepted=False, gate_reasons=reasons, yield_per_usd=None)
        else:
            fs, ev, ok = pool_candidates(Path(open_it["release"]), open_it["prefix"], v["numeric"], v["citations"])
            new = ctx.grade(fs)
            ctx.add_pool(fs, ev, ok)
            ctx.grades.update(new)
            open_it.update(accepted=True, findings=len(fs), passing=len(ok),
                           yield_items=sum(1 for k, g in new.items() if k in ok and g["interest"] >= bar),
                           yield_per_usd=round(wave_yield(new, ok, bar, open_it["cost_usd"]), 4))
        seeded |= set(open_it["seed_ids"])
        _save(state_path, state)


async def control_waves(run_id: str, target_usd: float, pack, pack_ref: str, universe: list[str], screen: set[str],
                        work: Path, releases_root: Path, unit_agent: dict, unit_cost_est: float,
                        seed: int = 20261027, max_rounds: int = 3) -> dict:
    """Group D+: the same extra spend as E on single-pass re-analyses of random units (no brief, no corpus)."""
    from app.cli import _client

    work.mkdir(parents=True, exist_ok=True)
    state_path = work / "control_state.json"
    state = _load(state_path) or {"run_id": run_id, "target_usd": target_usd, "rounds": []}
    client = await _client()
    order = sorted(universe)
    random.Random(seed).shuffle(order)
    while True:
        spent = sum(r.get("cost_usd", 0) for r in state["rounds"])
        used = sum(len(r["units"]) for r in state["rounds"])
        open_r = next((r for r in state["rounds"] if "verification" not in r), None)
        if open_r is None:
            remaining = target_usd - spent
            if remaining < unit_cost_est or len(state["rounds"]) >= max_rounds:
                state["stopped"] = "target_reached" if remaining < unit_cost_est else "max_rounds"
                _save(state_path, state)
                return state
            per_unit = spent / used if used else unit_cost_est
            k = max(1, int(remaining / per_unit))
            n = len(state["rounds"]) + 1
            open_r = {"n": n, "campaign": f"{run_id}-ctl{n}", "prefix": f"{run_id}c{n}",
                      "units": order[used:used + k]}
            state["rounds"].append(open_r)
            _save(state_path, state)
        if "wave" not in open_r:
            res = await run_wave(client, open_r["campaign"], pack_ref, open_r["units"], unit_agent,
                                 {"attempt_budget_usd": unit_agent["budget_usd"] + 1.0,
                                  "campaign_budget_usd": max(5.0, len(open_r["units"]) * unit_cost_est * 4),
                                  "priority": 3})
            open_r["wave"] = {"accepted": len(res["accepted"]), "failed": res["failed"],
                              "release_id": res["release"]["release_id"]}
            open_r["cost_usd"] = res["cost_usd"]
            _save(state_path, state)
        if not open_r["wave"]["release_id"]:  # every unit failed (e.g. an exhausted usage limit): nothing to pool
            open_r["verification"] = {"release_ok": False, "errors": ["no accepted units"]}
        else:
            rel = await asyncio.to_thread(_download_release, open_r["wave"]["release_id"], releases_root)
            open_r["release"] = str(rel)
            open_r["verification"] = await asyncio.to_thread(verify_wave, rel, open_r["campaign"], pack, pack_ref,
                                                             screen)
        _save(state_path, state)


def run(coro):
    return asyncio.run(coro)
