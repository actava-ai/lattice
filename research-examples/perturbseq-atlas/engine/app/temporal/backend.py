"""Execution backends: where unit tasks actually run and where their attempts are published.

Temporal activities talk only to this interface, so crash/recovery logic is testable with
``FakeBackend`` and production uses ``ModalBackend``.
"""

from __future__ import annotations

import asyncio
import json
from collections.abc import Callable
from dataclasses import dataclass, field
from pathlib import Path
from typing import Protocol

TERMINAL = {"accepted", "rejected", "timeout", "completed", "leaked"}


class JobFailed(RuntimeError):
    """The job died without producing a terminal result (container crash, OOM, preemption, ...)."""


class ExecutionBackend(Protocol):
    async def submit(self, task: dict) -> str: ...

    async def poll(self, handle: str) -> dict | None:
        """``None`` while running; the result dict when finished; raises JobFailed on infra failure."""

    async def cancel(self, handle: str) -> None: ...

    async def publish(self, campaign: str, tasks: dict[str, str], release_id: str,
                      pack_ref: str = "perturbseq-shi2026") -> dict: ...

    async def read_file(self, campaign: str, task_id: str, attempt_id: str, rel: str) -> str: ...


# ----------------------------------------------------------------------------------------------
# Fake backend (tests): runs "jobs" as asyncio tasks that write attempt directories locally.
# ----------------------------------------------------------------------------------------------

Behaviour = Callable[[dict, int], str]  # (task, submit_ordinal_for_this_task) -> behaviour name


@dataclass
class FakeBackend:
    runs_root: Path
    releases_root: Path
    reports: dict[str, str]  # unit_id -> report text
    behaviour: Behaviour = lambda task, n: "accept"
    job_seconds: float = 0.05
    submits: list[dict] = field(default_factory=list)
    cancelled: list[str] = field(default_factory=list)
    fail_poll_once: set[str] = field(default_factory=set)  # handles whose first poll raises a transient error
    fail_publish_once: bool = False
    crash_after_submit: set[str] = field(default_factory=set)  # task_ids: job starts, then submit "crashes"
    crash_before_submit: set[str] = field(default_factory=set)  # task_ids: submit fails before anything launches
    answer_fn: Callable[[dict], str] | None = None  # query tasks: answer text computed from the (resolved) task
    running: int = 0
    max_running: int = 0  # high-water mark of simultaneously running jobs (admission tests)
    _jobs: dict[str, asyncio.Task] = field(default_factory=dict)
    _results: dict[str, dict] = field(default_factory=dict)

    async def submit(self, task: dict) -> str:
        if task["task_id"] in self.crash_before_submit:
            self.crash_before_submit.discard(task["task_id"])
            raise ConnectionError("could not reach the execution service")
        n = sum(1 for s in self.submits if s["task_id"] == task["task_id"])
        self.submits.append(dict(task))
        handle = f"fake-{len(self.submits)}"
        mode = self.behaviour(task, n)
        self._jobs[handle] = asyncio.create_task(self._job(handle, task, mode))
        if task["task_id"] in self.crash_after_submit:
            self.crash_after_submit.discard(task["task_id"])
            raise ConnectionError("worker died after remote launch, before persisting the handle")
        return handle

    async def _job(self, handle: str, task: dict, mode: str) -> None:
        from tests.helpers import make_attempt  # test-only helper

        self.running += 1
        self.max_running = max(self.max_running, self.running)
        try:
            await asyncio.sleep(self.job_seconds if mode != "hang" else 3600)
        finally:
            self.running -= 1
        d = self.runs_root / task["campaign_id"] / task["task_id"] / task["attempt_id"]
        if mode == "ratelimit":
            self._results[handle] = {"status": "rejected", "rate_limited": True, "cost_usd": 0.0}
            return
        if mode == "crash":
            self._results[handle] = {"_crash": True}
            return
        if task.get("kind") == "query":
            d.mkdir(parents=True)
            (d / "trace.md").write_text("fake reasoning")
            answer = self.answer_fn(task) if self.answer_fn else self.reports[task["task_id"]]
            name = next((f for f in task.get("deliverables", []) if f.startswith("answer")), "answer.txt")
            (d / name).write_text(answer)
            self._results[handle] = {"status": "accepted", "dest": str(d), "cost_usd": 0.05}
            return
        report = self.reports[task["unit_id"]]
        if mode == "reject":
            report = report.replace("## Caveats", "## Nope")
        status = {"accept": "accepted", "reject": "rejected"}[mode]
        make_attempt(d, task["unit_id"], report, status=status)
        self._results[handle] = {"status": status, "dest": str(d), "cost_usd": 0.1}

    async def poll(self, handle: str) -> dict | None:
        if handle in self.fail_poll_once:
            self.fail_poll_once.discard(handle)
            raise ConnectionError("transient poll failure")
        if handle not in self._results:
            return None
        r = self._results[handle]
        if r.get("_crash"):
            raise JobFailed("container exited unexpectedly")
        return r

    async def cancel(self, handle: str) -> None:
        self.cancelled.append(handle)
        job = self._jobs.get(handle)
        if job:
            job.cancel()

    async def read_file(self, campaign: str, task_id: str, attempt_id: str, rel: str) -> str:
        return (self.runs_root / campaign / task_id / attempt_id / rel).read_text()

    async def publish(self, campaign: str, tasks: dict[str, str], release_id: str,
                      pack_ref: str = "perturbseq-shi2026") -> dict:
        if self.fail_publish_once:
            self.fail_publish_once = False
            raise ConnectionError("publisher crashed")
        return publish_local(self.runs_root, self.releases_root, campaign, tasks, release_id, pack_ref=pack_ref)


def publish_local(runs_root: Path, releases_root: Path, campaign: str, tasks: dict[str, str], release_id: str,
                  pack_ref: str = "perturbseq-shi2026") -> dict:
    """Idempotent: if the release already exists and verifies, return it unchanged."""
    from app.fs.publisher import verify_release
    from app.fs.release_builder import build_wave_release, select_winners
    from app.packs import load_pack

    rel = releases_root / release_id
    if (rel / "release.json").exists():
        rep = verify_release(rel)
        if not rep.ok:
            raise RuntimeError(f"existing release {release_id} fails verification: {rep.errors}")
        manifest = json.loads((rel / "release.json").read_text())
        return {"release_id": release_id, "path": str(rel), "units": manifest.get("units"), "reused": True}
    winners, audit = select_winners(runs_root, campaign, tasks)
    if not winners:
        return {"release_id": None, "units": 0, "audit": audit}
    path = build_wave_release(load_pack(pack_ref), winners, audit, releases_root, release_id,
                              {"campaign_id": campaign})
    return {"release_id": release_id, "path": str(path), "units": len(winners), "reused": False,
            "missing": sorted(t for t, a in audit.items() if a["winner"] is None),
            "duplicate_accepted": {t: a["duplicate_accepted"] for t, a in audit.items() if a["duplicate_accepted"]}}


# ----------------------------------------------------------------------------------------------
# Modal backend (production)
# ----------------------------------------------------------------------------------------------


def _is_transport_error(exc: Exception) -> bool:
    import modal

    transport = tuple(t for t in (getattr(modal.exception, n, None) for n in (
        "ConnectionError", "AuthError", "InternalFailure", "ServiceError", "TimeoutError")) if isinstance(t, type))
    # Not OSError in general: a remote FileExistsError is the job's own failure, not a transport problem.
    return isinstance(exc, (*transport, ConnectionError)) or type(exc).__module__.startswith(("grpc", "grpclib"))


@dataclass
class ModalBackend:
    app_name: str = "discovery1000"
    auth: str = "oauth"

    def _fn(self, name: str):
        import modal

        return modal.Function.from_name(self.app_name, name)

    async def submit(self, task: dict) -> str:
        call = await self._fn(f"run_{task.get('kind', 'unit')}_{self.auth}").spawn.aio(task)
        return call.object_id

    async def poll(self, handle: str) -> dict | None:
        import modal

        call = modal.FunctionCall.from_id(handle)
        try:
            return await call.get.aio(timeout=0)
        except TimeoutError:
            return None
        except modal.exception.OutputExpiredError as exc:
            raise JobFailed(f"result expired: {exc}") from exc
        except (modal.exception.RemoteError, modal.exception.FunctionTimeoutError,
                modal.exception.ExecutionError) as exc:
            raise JobFailed(repr(exc)[:500]) from exc
        except Exception as exc:
            if _is_transport_error(exc):
                raise  # retried by the activity's retry policy
            # Modal re-raises the remote function's own exception type (e.g. RuntimeError from inside the job):
            # the job is finished and failed; polling it again can never succeed.
            raise JobFailed(f"remote job raised {type(exc).__name__}: {str(exc)[:400]}") from exc

    async def cancel(self, handle: str) -> None:
        import modal

        await modal.FunctionCall.from_id(handle).cancel.aio()

    async def publish(self, campaign: str, tasks: dict[str, str], release_id: str,
                      pack_ref: str = "perturbseq-shi2026") -> dict:
        # spawned, not .remote(): a remote call dies with its client (e.g. the orchestrator host sleeping), and a
        # publish can run for hours. publish_wave is idempotent, so an activity retry that spawns again is safe.
        call = await self._fn("publish_wave").spawn.aio(campaign, tasks, release_id, pack_ref)
        while True:
            try:
                return await call.get.aio(timeout=60)
            except TimeoutError:
                continue
            except Exception as exc:
                if not _is_transport_error(exc):
                    raise
                await asyncio.sleep(30)

    async def read_file(self, campaign: str, task_id: str, attempt_id: str, rel: str) -> str:
        return await self._fn("read_run_file").remote.aio(campaign, task_id, attempt_id, rel)
