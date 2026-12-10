"""Admission control: global agent concurrency, launch-rate token bucket, campaign budgets, rate-limit backoff.

Container count is not the scarce resource; model throughput and money are. Every attempt must hold a
*lease* before it is launched. Leases live in the filesystem control plane (shared by every campaign on
this orchestrator) so they survive worker restarts::

    <control_root>/_admission/state.json                   token bucket + rate-limit cooldown
    <control_root>/_admission/active/<lease>.json          held leases (count toward max_active)
    <control_root>/_admission/released/<campaign>.jsonl    released leases with actual cost (budget ledger)
    <control_root>/_admission/waiting/<lease>.json         denied requests (priority ordering)

A lease that is never released (cancelled workflow, lost worker) expires after ``lease_ttl_s``.
"""

from __future__ import annotations

import fcntl
import json
import os
import random
import time
from collections.abc import Callable
from contextlib import contextmanager
from dataclasses import dataclass, field
from pathlib import Path

from app.modal.runner import looks_rate_limited  # noqa: F401  (re-exported for the orchestrator)


@dataclass
class AdmissionPolicy:
    max_active: int = 20  # simultaneous agent jobs across all campaigns
    launches_per_minute: float = 12.0  # token-bucket refill rate
    burst: int = 10  # bucket capacity
    lease_ttl_s: float = 6 * 3600
    retry_after_s: float = 20.0
    cooldown_base_s: float = 60.0  # first rate-limit cooldown; doubles per consecutive hit
    cooldown_max_s: float = 900.0
    waiter_ttl_s: float = 120.0  # a waiter not seen for this long no longer blocks lower priorities


@dataclass
class Admission:
    root: Path
    policy: AdmissionPolicy = field(default_factory=AdmissionPolicy)
    clock: Callable[[], float] = time.time
    rng: random.Random = field(default_factory=random.Random)

    def __post_init__(self) -> None:
        for d in ("active", "released", "waiting"):
            (self.root / d).mkdir(parents=True, exist_ok=True)

    # -- persistence -------------------------------------------------------------------------------
    @contextmanager
    def _locked(self):
        with open(self.root / ".lock", "w") as fh:
            fcntl.flock(fh, fcntl.LOCK_EX)
            try:
                yield
            finally:
                fcntl.flock(fh, fcntl.LOCK_UN)

    def _state(self) -> dict:
        p = self.root / "state.json"
        if p.exists():
            return json.loads(p.read_text())
        return {"tokens": float(self.policy.burst), "ts": self.clock(), "cooldown_until": 0.0, "consecutive": 0}

    def _save(self, path: Path, data: dict) -> None:
        tmp = path.with_suffix(".tmp")
        tmp.write_text(json.dumps(data))
        os.replace(tmp, path)

    @staticmethod
    def lease_id(campaign: str, task_id: str, attempt_id: str) -> str:
        return f"{campaign}__{task_id}__{attempt_id}"

    def _active(self, now: float) -> list[dict]:
        out = []
        for p in (self.root / "active").glob("*.json"):
            lease = json.loads(p.read_text())
            if now - lease["granted_at"] > self.policy.lease_ttl_s:
                p.unlink()  # expired: its holder is gone
                self._append_released(lease, cost_usd=lease["budget_usd"], reason="expired")
                continue
            out.append(lease)
        return out

    def _append_released(self, lease: dict, cost_usd: float | None, reason: str) -> None:
        with open(self.root / "released" / f"{lease['campaign']}.jsonl", "a") as fh:
            fh.write(json.dumps({**lease, "cost_usd": cost_usd, "reason": reason, "released_at": self.clock()}) + "\n")

    def spent(self, campaign: str) -> float:
        p = self.root / "released" / f"{campaign}.jsonl"
        if not p.exists():
            return 0.0
        return sum(json.loads(line).get("cost_usd") or 0.0 for line in p.read_text().splitlines())

    # -- decisions ---------------------------------------------------------------------------------
    def ceiling(self, campaign: str, requested: float | None) -> float | None:
        """Campaign USD ceiling: an operator override in ``ceilings.json`` ({campaign: usd}) wins over the value
        the workflow was started with (workflow inputs are immutable, so this is how a live ceiling changes)."""
        p = self.root / "ceilings.json"
        if p.exists():
            override = json.loads(p.read_text()).get(campaign)
            if override is not None:
                return float(override)
        return requested

    def admit(self, req: dict) -> dict:
        """``req``: campaign, task_id, attempt_id, budget_usd, [campaign_budget_usd], [priority].

        Returns ``{"ok": True}`` (lease held), ``{"ok": False, "retry_after_s": s, "reason": r}`` (wait), or
        ``{"ok": False, "terminal": True, "reason": "budget"}`` (campaign budget cannot cover this attempt).
        Idempotent: re-admitting a held lease returns ok.
        """
        lid = self.lease_id(req["campaign"], req["task_id"], req["attempt_id"])
        prio = int(req.get("priority", 0))
        with self._locked():
            now = self.clock()
            if (self.root / "active" / f"{lid}.json").exists():
                return {"ok": True, "lease": lid, "reused": True}
            active = self._active(now)
            ceiling = self.ceiling(req["campaign"], req.get("campaign_budget_usd"))
            if ceiling is not None:
                reserved = sum(a["budget_usd"] for a in active if a["campaign"] == req["campaign"])
                if self.spent(req["campaign"]) + reserved + req["budget_usd"] > ceiling + 1e-9:
                    if reserved == 0:
                        return {"ok": False, "terminal": True, "reason": "budget"}
                    # In-flight attempts may come in cheap. A campaign waiting on its own budget holds no place in
                    # the global queue: it must not block lower-priority campaigns that could run now.
                    return self._wait(lid, prio, now, "budget_reserved", queue=False)
            st = self._state()
            rate = self.policy.launches_per_minute / 60
            st["tokens"] = min(self.policy.burst, st["tokens"] + (now - st["ts"]) * rate)
            st["ts"] = now
            self._save(self.root / "state.json", st)
            if now < st["cooldown_until"]:
                return self._wait(lid, prio, now, "rate_limit_cooldown", st["cooldown_until"] - now)
            if len(active) >= self.policy.max_active:
                return self._wait(lid, prio, now, "max_active")
            if self._higher_priority_waiting(lid, prio, now):
                return self._wait(lid, prio, now, "priority")
            if st["tokens"] < 1:
                return self._wait(lid, prio, now, "launch_rate", (1 - st["tokens"]) / rate)
            st["tokens"] -= 1
            self._save(self.root / "state.json", st)
            lease = {"lease": lid, "campaign": req["campaign"], "task_id": req["task_id"],
                     "attempt_id": req["attempt_id"], "budget_usd": req["budget_usd"], "priority": prio,
                     "granted_at": now}
            self._save(self.root / "active" / f"{lid}.json", lease)
            (self.root / "waiting" / f"{lid}.json").unlink(missing_ok=True)
            return {"ok": True, "lease": lid}

    def _wait(self, lid: str, prio: int, now: float, reason: str, after: float | None = None,
              queue: bool = True) -> dict:
        if queue:
            self._save(self.root / "waiting" / f"{lid}.json", {"priority": prio, "seen": now})
        else:
            (self.root / "waiting" / f"{lid}.json").unlink(missing_ok=True)
        base = max(after or 0.0, self.policy.retry_after_s)
        return {"ok": False, "reason": reason, "retry_after_s": round(base * (1 + 0.25 * self.rng.random()), 1)}

    def _higher_priority_waiting(self, lid: str, prio: int, now: float) -> bool:
        for p in (self.root / "waiting").glob("*.json"):
            if p.stem == lid:
                continue
            w = json.loads(p.read_text())
            if now - w["seen"] > self.policy.waiter_ttl_s:
                p.unlink()
            elif w["priority"] > prio:
                return True
        return False

    def release(self, req: dict) -> dict:
        """``req``: campaign, task_id, attempt_id, cost_usd, [rate_limited]. Idempotent."""
        lid = self.lease_id(req["campaign"], req["task_id"], req["attempt_id"])
        with self._locked():
            now = self.clock()
            p = self.root / "active" / f"{lid}.json"
            released = False
            if p.exists():
                lease = json.loads(p.read_text())
                p.unlink()
                cost = req.get("cost_usd")
                self._append_released(lease, cost_usd=lease["budget_usd"] if cost is None else cost,
                                      reason=req.get("reason", "done"))
                released = True
            st = self._state()
            if req.get("rate_limited"):
                st["consecutive"] += 1
                wait = min(self.policy.cooldown_max_s, self.policy.cooldown_base_s * 2 ** (st["consecutive"] - 1))
                st["cooldown_until"] = max(st["cooldown_until"], now + wait * (1 + 0.25 * self.rng.random()))
            elif released:
                st["consecutive"] = 0
            self._save(self.root / "state.json", st)
            return {"released": released, "cooldown_until": st["cooldown_until"]}

    def snapshot(self) -> dict:
        with self._locked():
            now = self.clock()
            active = self._active(now)
            st = self._state()
            return {"active": len(active), "by_campaign": _count(a["campaign"] for a in active),
                    "cooldown_s": max(0.0, st["cooldown_until"] - now), "tokens": st["tokens"]}


def _count(xs) -> dict:
    out: dict = {}
    for x in xs:
        out[x] = out.get(x, 0) + 1
    return out
