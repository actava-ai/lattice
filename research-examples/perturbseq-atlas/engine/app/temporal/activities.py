"""Temporal activities: idempotent submission, durable polling, publication.

Launch registry (filesystem control plane, one JSON per attempt)::

    <control_root>/<campaign>/<task_id>/<attempt_id>.json   {"state": "intent"|"launched", "handle": ...}

The intent is written *before* the remote launch and the handle *after*. A retried submit that finds an
intent without a handle cannot tell whether the remote job started (crash window), so it refuses with
``AmbiguousLaunch``; the workflow then uses a fresh attempt id. The publisher later chooses one winner per
task and records any duplicate accepted attempts (and their spend) in the release audit.
"""

from __future__ import annotations

import asyncio
import json
import os
from dataclasses import dataclass
from pathlib import Path

from temporalio import activity
from temporalio.exceptions import ApplicationError

from app.temporal.admission import Admission
from app.temporal.backend import ExecutionBackend, JobFailed


def _transport(exc: Exception) -> bool:
    from app.temporal.backend import _is_transport_error

    return _is_transport_error(exc) or isinstance(exc, TimeoutError | ConnectionError)


def _resolve(task: dict) -> dict:
    """Expand a ``task_ref`` stub (large task specs live on disk; Temporal carries only the reference)."""
    if "task_ref" not in task:
        return task
    full = json.loads(Path(task["task_ref"]).read_text())
    return {**full, **{k: v for k, v in task.items() if k != "task_ref"}}


def _write_atomic(path: Path, data: dict) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_suffix(".tmp")
    tmp.write_text(json.dumps(data))
    os.replace(tmp, path)


@dataclass
class UnitActivities:
    backend: ExecutionBackend
    control_root: Path
    poll_interval_s: float = 15.0
    admission: Admission | None = None

    def _record(self, task: dict) -> Path:
        return self.control_root / task["campaign_id"] / task["task_id"] / f"{task['attempt_id']}.json"

    @activity.defn(name="submit_unit")
    async def submit_unit(self, task: dict) -> str:
        rec = self._record(task)
        if rec.exists():
            state = json.loads(rec.read_text())
            if state.get("handle"):
                return state["handle"]  # launched earlier; this is a retry after the handle was persisted
            raise ApplicationError("launch intent without handle (crash window); use a new attempt",
                                   type="AmbiguousLaunch", non_retryable=True)
        _write_atomic(rec, {"state": "intent", "task": task})
        handle = await self.backend.submit(_resolve(task))
        _write_atomic(rec, {"state": "launched", "task": task, "handle": handle})
        return handle

    @activity.defn(name="await_unit")
    async def await_unit(self, handle: str) -> dict:
        """Poll until terminal. Heartbeats keep Temporal informed; a worker crash retries this activity,
        which resumes polling the same handle (polling is idempotent)."""
        transport_errors = 0
        try:
            while True:
                activity.heartbeat(handle)
                try:
                    result = await self.backend.poll(handle)
                except JobFailed as exc:
                    raise ApplicationError(str(exc), type="JobFailed", non_retryable=True) from exc
                except Exception as exc:  # noqa: BLE001 - classified below
                    if not _transport(exc):
                        raise
                    # Network blips are absorbed here (the heartbeat keeps the activity alive) so that activity
                    # retries are reserved for worker crashes and are never exhausted by a flaky link.
                    transport_errors += 1
                    await asyncio.sleep(min(60.0, self.poll_interval_s * 2 ** min(transport_errors, 4)))
                    continue
                transport_errors = 0
                if result is not None:
                    return result
                await asyncio.sleep(self.poll_interval_s)
        except asyncio.CancelledError:
            # Never cancel the remote job here: worker shutdown and a lapsed heartbeat (e.g. the orchestrator host
            # slept) also cancel this activity, and the retried activity resumes polling the same handle. An
            # explicit workflow cancellation stops the job through ``cancel_unit``.
            raise

    @activity.defn(name="cancel_unit")
    async def cancel_unit(self, handle: str) -> None:
        """Called by a workflow that is being cancelled; the remote job stops with it."""
        await self.backend.cancel(handle)

    @activity.defn(name="admit")
    async def admit(self, req: dict) -> dict:
        if self.admission is None:
            return {"ok": True, "lease": None}
        return self.admission.admit(req)

    @activity.defn(name="release_lease")
    async def release_lease(self, req: dict) -> dict:
        if self.admission is None:
            return {"released": False}
        return self.admission.release(req)

    @activity.defn(name="publish_wave")
    async def publish_wave(self, args: dict) -> dict:
        return await self.backend.publish(args["campaign_id"], args["tasks"], args["release_id"],
                                          args.get("pack", "perturbseq-shi2026"))


@dataclass
class ScoreActivities:
    backend: ExecutionBackend

    @activity.defn(name="score_queries")
    async def score_queries(self, args: dict) -> dict:
        from app.packs import load_pack
        from app.query.score import score_query

        answers = {}
        answer_file = args.get("answer_file", "answer.txt")
        for r in args["results"]:
            answers[r["task_id"]] = (await self.backend.read_file(args["campaign_id"], r["task_id"],
                                                                  r["winner_attempt"], answer_file)
                                     if r.get("winner_attempt") else None)
        context = args.get("score_context") or {}
        if "context_ref" in context:  # large scoring context lives on disk (Temporal payload limit)
            context = {**json.loads(Path(context["context_ref"]).read_text()),
                       **{k: v for k, v in context.items() if k != "context_ref"}}
        score = score_query(load_pack(args["pack"]), args["query"], answers, args.get("targets", {}), context)
        if context.get("score_out"):  # full score (per-item rows) on disk; the workflow result carries a summary
            out = Path(context["score_out"])
            out.parent.mkdir(parents=True, exist_ok=True)
            out.write_text(json.dumps(score))
            score = {k: v for k, v in score.items() if k not in ("items", "records")} | {"score_ref": str(out)}
        return score


@dataclass
class SynthesisActivities:
    backend: ExecutionBackend
    releases_root: Path

    async def _answers(self, campaign: str, winners: dict[str, str | None], concurrency: int = 32
                       ) -> dict[str, str | None]:
        # Concurrent: at full-wave scale (~900 proposal tasks) sequential remote reads approach the activity's
        # start-to-close timeout, and a timed-out attempt restarts from scratch.
        sem = asyncio.Semaphore(concurrency)

        async def one(t: str, w: str | None) -> tuple[str, str | None]:
            if not w:
                return t, None
            async with sem:
                return t, await self.backend.read_file(campaign, t, w, "answer.jsonl")

        return dict(await asyncio.gather(*(one(t, w) for t, w in winners.items())))

    @activity.defn(name="synthesis_prepare_proposals")
    async def prepare_proposals(self, a: dict) -> list[dict]:
        from app.packs import load_pack
        from app.synthesis.pipeline import prepare_proposals

        return prepare_proposals(Path(a["release"]), load_pack(a["pack"]), Path(a["work"]), a["campaign_id"])

    @activity.defn(name="synthesis_prepare_consolidation")
    async def prepare_consolidation(self, a: dict) -> list[dict]:
        from app.packs import load_pack
        from app.synthesis.pipeline import prepare_consolidation

        answers = await self._answers(a["campaign_id"], a["winners"])
        return prepare_consolidation(Path(a["release"]), load_pack(a["pack"]), Path(a["work"]), a["campaign_id"],
                                     answers)

    @activity.defn(name="synthesis_finalize")
    async def finalize(self, a: dict) -> dict:
        from app.fs.publisher import verify_release
        from app.synthesis.pipeline import finalize_release

        rel = self.releases_root / a["release_id"]
        if (rel / "release.json").exists():  # idempotent retry after a crash post-publish
            rep = verify_release(rel)
            if not rep.ok:
                raise RuntimeError(f"existing release {a['release_id']} fails verification: {rep.errors}")
            return {"release_id": a["release_id"], "path": str(rel), "reused": True}
        answers = await self._answers(a["campaign_id"], a["winners"])
        return finalize_release(Path(a["release"]), Path(a["work"]), answers, self.releases_root, a["release_id"],
                                {"campaign_id": a["campaign_id"]})
