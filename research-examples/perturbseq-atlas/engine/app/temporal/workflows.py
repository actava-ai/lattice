"""Temporal workflows: one unit task (attempt loop) and a unit-analysis wave (bounded fan-out + publish)."""

from __future__ import annotations

import asyncio
from datetime import timedelta

from temporalio import workflow
from temporalio.common import RetryPolicy
from temporalio.exceptions import ActivityError, ApplicationError, CancelledError, is_cancelled_exception

SUBMIT_RETRY = RetryPolicy(initial_interval=timedelta(seconds=1), maximum_interval=timedelta(seconds=30),
                           maximum_attempts=5)
POLL_RETRY = RetryPolicy(initial_interval=timedelta(seconds=2), maximum_interval=timedelta(seconds=60),
                         maximum_attempts=20)


@workflow.defn
class UnitTaskWorkflow:
    """Runs one logical task to an accepted attempt, or gives up after ``max_attempts``.

    Attempt outcomes: accepted -> done; rejected/timeout (science) or JobFailed/AmbiguousLaunch (infra) ->
    next attempt with a fresh attempt id. Attempt ids are deterministic (attempt_001, attempt_002, ...).
    """

    @workflow.run
    async def run(self, spec: dict) -> dict:
        base = spec["task"]
        max_attempts = spec.get("max_attempts", 2)
        timeouts = spec.get("timeouts", {})
        history = []
        admission = spec.get("admission")
        if admission and not workflow.patched("admission-v1"):
            admission = None
        for n in range(1, max_attempts + 1):
            task = {**base, "attempt_id": f"attempt_{n:03d}"}
            lease = None
            if admission:
                lease = {"campaign": base["campaign_id"], "task_id": base["task_id"], "attempt_id": task["attempt_id"],
                         "budget_usd": admission.get("attempt_budget_usd", 1.0),
                         "campaign_budget_usd": admission.get("campaign_budget_usd"),
                         "priority": admission.get("priority", 0)}
                if not await _admit(lease):
                    history.append({"attempt_id": task["attempt_id"], "outcome": "budget_exhausted"})
                    break
            try:
                handle = await workflow.execute_activity(
                    "submit_unit", task, start_to_close_timeout=timedelta(seconds=timeouts.get("submit_s", 120)),
                    retry_policy=SUBMIT_RETRY)
            except ActivityError as exc:
                _reraise_if_cancelled(exc)
                history.append({"attempt_id": task["attempt_id"], "outcome": _cause_type(exc)})
                await _release(lease, None)
                continue
            try:
                result = await workflow.execute_activity(
                    "await_unit", handle,
                    start_to_close_timeout=timedelta(seconds=timeouts.get("await_s", 4 * 3600)),
                    heartbeat_timeout=timedelta(seconds=timeouts.get("heartbeat_s", 120)),
                    retry_policy=POLL_RETRY)
            except (ActivityError, asyncio.CancelledError) as exc:
                if isinstance(exc, asyncio.CancelledError) or _is_cancelled(exc):
                    # The workflow itself is being cancelled: stop the remote job here. The polling activity
                    # cannot do it, since it sees the same cancellation reason when only its heartbeat lapsed.
                    if workflow.patched("cancel-remote-v1"):
                        await workflow.execute_activity("cancel_unit", handle,
                                                        start_to_close_timeout=timedelta(seconds=60),
                                                        retry_policy=SUBMIT_RETRY)
                    raise
                history.append({"attempt_id": task["attempt_id"], "handle": handle, "outcome": _cause_type(exc)})
                await _release(lease, None)
                continue
            history.append({"attempt_id": task["attempt_id"], "handle": handle, "outcome": result.get("status"),
                            "cost_usd": result.get("cost_usd")})
            await _release(lease, result)
            if result.get("rate_limited"):
                history[-1]["rate_limited"] = True
            if result.get("status") == "accepted":
                return {"task_id": base["task_id"], "unit_id": base["unit_id"], "status": "accepted",
                        "winner_attempt": task["attempt_id"], "attempts": history}
        return {"task_id": base["task_id"], "unit_id": base["unit_id"], "status": "failed", "attempts": history}


async def _admit(lease: dict) -> bool:
    """Wait for an admission lease; False when the campaign budget can never cover this attempt."""
    while True:
        d = await workflow.execute_activity("admit", lease, start_to_close_timeout=timedelta(seconds=60),
                                            retry_policy=SUBMIT_RETRY)
        if d["ok"]:
            return True
        if d.get("terminal"):
            return False
        await workflow.sleep(timedelta(seconds=d["retry_after_s"]))


async def _release(lease: dict | None, result: dict | None) -> None:
    if lease is None:
        return
    await workflow.execute_activity(
        "release_lease",
        {**lease, "cost_usd": None if (result or {}).get("cost_unknown") else (result or {}).get("cost_usd"),
         "rate_limited": bool((result or {}).get("rate_limited"))},
        start_to_close_timeout=timedelta(seconds=60), retry_policy=SUBMIT_RETRY)


def _is_cancelled(exc: ActivityError) -> bool:
    return is_cancelled_exception(exc) or isinstance(exc.cause, CancelledError)


def _reraise_if_cancelled(exc: ActivityError) -> None:
    """A cancelled workflow must stop, not treat the cancelled activity as a failed attempt and relaunch."""
    if _is_cancelled(exc):
        raise exc


def _cause_type(exc: ActivityError) -> str:
    cause = exc.cause
    return cause.type if isinstance(cause, ApplicationError) and cause.type else type(cause).__name__


@workflow.defn
class UnitWaveWorkflow:
    """Fan out unit tasks with bounded concurrency, then publish the wave release."""

    @workflow.run
    async def run(self, spec: dict) -> dict:
        campaign = spec["campaign_id"]
        sem = asyncio.Semaphore(spec.get("max_concurrent", 10))

        async def one(unit: str) -> dict:
            async with sem:
                task = {"task_id": f"unit_{unit}", "campaign_id": campaign, "unit_id": unit, "pack": spec["pack"],
                        "data_view": spec["data_view"], "agent": spec.get("agent", {})}
                # Phase 4 follow-up waves; keys are added only when present, so older histories replay unchanged.
                if unit in spec.get("briefs", {}):
                    task["brief"] = spec["briefs"][unit]
                if spec.get("corpus"):
                    task["corpus"] = spec["corpus"]
                return await workflow.execute_child_workflow(
                    UnitTaskWorkflow.run,
                    {"task": task, "max_attempts": spec.get("max_attempts", 2), "timeouts": spec.get("timeouts", {}),
                     "admission": spec.get("admission")},
                    id=f"{campaign}--unit_{unit}")

        results = await asyncio.gather(*(one(u) for u in spec["units"]))
        tasks = {r["task_id"]: r["unit_id"] for r in results}
        publish_args = {"campaign_id": campaign, "tasks": tasks, "release_id": spec["release_id"]}
        if workflow.patched("publish-pack-v1"):  # the release is validated against the wave's own pack
            publish_args["pack"] = spec["pack"]
        release = await workflow.execute_activity(
            "publish_wave", publish_args,
            start_to_close_timeout=timedelta(seconds=spec.get("timeouts", {}).get("publish_s", 3600)),
            retry_policy=SUBMIT_RETRY)
        return {
            "campaign_id": campaign,
            "release": release,
            "accepted": sorted(r["unit_id"] for r in results if r["status"] == "accepted"),
            "failed": sorted(r["unit_id"] for r in results if r["status"] != "accepted"),
            "cost_usd": round(sum(a.get("cost_usd") or 0 for r in results for a in r["attempts"]), 4),
            "attempts": {r["unit_id"]: r["attempts"] for r in results},
        }


@workflow.defn
class QueryBatchWorkflow:
    """Run prebuilt query tasks (e.g. one held-out prediction per target), then score them."""

    @workflow.run
    async def run(self, spec: dict) -> dict:
        sem = asyncio.Semaphore(spec.get("max_concurrent", 10))

        async def one(task: dict) -> dict:
            async with sem:
                return await workflow.execute_child_workflow(
                    UnitTaskWorkflow.run,
                    {"task": {**task, "agent": spec.get("agent", {})}, "max_attempts": spec.get("max_attempts", 2),
                     "timeouts": spec.get("timeouts", {}), "admission": spec.get("admission")},
                    id=f"{spec['campaign_id']}--{task['task_id']}")

        results = await asyncio.gather(*(one(t) for t in spec["tasks"]))
        if spec.get("collect_only"):  # a stage of a larger workflow: the caller reads the winners' answers
            return {"campaign_id": spec["campaign_id"], "query": spec["query"],
                    "winners": {r["task_id"]: r.get("winner_attempt") for r in results},
                    "accepted": sum(1 for r in results if r["status"] == "accepted"), "n": len(results),
                    "cost_usd": round(sum(a.get("cost_usd") or 0 for r in results for a in r["attempts"]), 4)}
        score = await workflow.execute_activity(
            "score_queries",
            {"campaign_id": spec["campaign_id"], "pack": spec["pack"], "query": spec["query"],
             "results": [{"task_id": r["task_id"], "winner_attempt": r.get("winner_attempt")} for r in results],
             "score_context": spec.get("score_context"), "answer_file": spec.get("answer_file", "answer.txt")},
            start_to_close_timeout=timedelta(seconds=1800), retry_policy=SUBMIT_RETRY)
        return {
            "campaign_id": spec["campaign_id"], "query": spec["query"], "score": score,
            "accepted": sum(1 for r in results if r["status"] == "accepted"), "n": len(results),
            "cost_usd": round(sum(a.get("cost_usd") or 0 for r in results for a in r["attempts"]), 4),
            "attempts": {r["task_id"]: r["attempts"] for r in results},
        }


@workflow.defn
class SynthesisWorkflow:
    """Claim synthesis over a frozen release: proposals per neighborhood, consolidation per component, finalize."""

    @workflow.run
    async def run(self, spec: dict) -> dict:
        campaign = spec["campaign_id"]
        common = {"pack": spec["pack"], "release": spec["release"], "work": spec["work"], "campaign_id": campaign}
        timeout = timedelta(seconds=spec.get("timeouts", {}).get("prepare_s", 1800))

        async def stage(name: str, query: str, tasks: list[dict]) -> dict:
            return await workflow.execute_child_workflow(
                QueryBatchWorkflow.run,
                {"campaign_id": campaign, "pack": spec["pack"], "query": query, "tasks": tasks, "collect_only": True,
                 "max_concurrent": spec.get("max_concurrent", 10), "max_attempts": spec.get("max_attempts", 2),
                 "agent": spec.get("agent", {}), "timeouts": spec.get("timeouts", {}),
                 "admission": spec.get("admission")},
                id=f"{campaign}--{name}")

        stubs = await workflow.execute_activity("synthesis_prepare_proposals", common, start_to_close_timeout=timeout,
                                                retry_policy=SUBMIT_RETRY)
        proposals = await stage("proposals", "claim_proposal", stubs)
        stubs = await workflow.execute_activity("synthesis_prepare_consolidation",
                                                {**common, "winners": proposals["winners"]},
                                                start_to_close_timeout=timeout, retry_policy=SUBMIT_RETRY)
        consolidation = await stage("consolidation", "claim_consolidation", stubs) if stubs else \
            {"winners": {}, "accepted": 0, "n": 0, "cost_usd": 0.0}
        final = await workflow.execute_activity("synthesis_finalize",
                                                {**common, "winners": consolidation["winners"],
                                                 "release_id": spec["release_id"]},
                                                start_to_close_timeout=timeout, retry_policy=SUBMIT_RETRY)
        return {"campaign_id": campaign, "release": final,
                "proposal_tasks": {k: proposals[k] for k in ("accepted", "n", "cost_usd")},
                "consolidation_tasks": {k: consolidation[k] for k in ("accepted", "n", "cost_usd")},
                "cost_usd": round(proposals["cost_usd"] + consolidation["cost_usd"], 4)}
