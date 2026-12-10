"""Orchestrator process: a persistent local Temporal dev server plus a worker bound to an execution backend."""

from __future__ import annotations

import asyncio
import logging
from pathlib import Path

from temporalio.client import Client
from temporalio.testing import WorkflowEnvironment
from temporalio.worker import Worker

from app.config import WORKSPACE_ROOT
from app.temporal.activities import ScoreActivities, SynthesisActivities, UnitActivities
from app.temporal.admission import Admission, AdmissionPolicy
from app.temporal.backend import ModalBackend
from app.temporal.workflows import QueryBatchWorkflow, SynthesisWorkflow, UnitTaskWorkflow, UnitWaveWorkflow

TASK_QUEUE = "discovery1000"
DEV_PORT = 7233


def build_worker(client: Client, backend, control_root: Path, poll_interval_s: float = 15.0,
                 policy: AdmissionPolicy | None = None) -> Worker:
    adm = Admission(control_root / "_admission", policy or AdmissionPolicy())
    acts = UnitActivities(backend, control_root, poll_interval_s=poll_interval_s, admission=adm)
    scoring = ScoreActivities(backend)
    synth = SynthesisActivities(backend, WORKSPACE_ROOT / "releases")
    return Worker(client, task_queue=TASK_QUEUE,
                  workflows=[UnitWaveWorkflow, UnitTaskWorkflow, QueryBatchWorkflow, SynthesisWorkflow],
                  activities=[acts.submit_unit, acts.await_unit, acts.cancel_unit,
                              acts.admit, acts.release_lease, acts.publish_wave,
                              scoring.score_queries, synth.prepare_proposals, synth.prepare_consolidation,
                              synth.finalize],
                  max_concurrent_activities=200)


async def serve(auth: str = "oauth", port: int = DEV_PORT, policy: AdmissionPolicy | None = None) -> None:
    """Start (or restart) the dev server on a persistent SQLite DB, then run a Modal-backed worker forever."""
    import socket

    WORKSPACE_ROOT.mkdir(parents=True, exist_ok=True)
    with socket.socket() as sock:
        if sock.connect_ex(("127.0.0.1", port)) == 0:
            raise SystemExit(f"port {port} is already in use (stale dev server?); stop it before serving")
    env = await WorkflowEnvironment.start_local(
        port=port, ui=True, ui_port=port + 1000,
        dev_server_database_filename=str(WORKSPACE_ROOT / "temporal.sqlite"))
    logging.info("Temporal dev server on 127.0.0.1:%s (UI :%s)", port, port + 1000)
    try:
        async with build_worker(env.client, ModalBackend(auth=auth), WORKSPACE_ROOT / "control", policy=policy):
            await asyncio.Event().wait()
    finally:
        await env.shutdown()
