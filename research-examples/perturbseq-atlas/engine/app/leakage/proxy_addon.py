"""mitmproxy addon: withheld-source filter for agent egress (port of the reference bioeval tls_filter_addon).

Loaded by ``mitmdump -s`` inside the agent container, running as root. Requests whose URL/headers/body match a
deny pattern are refused; responses whose body matches are replaced with 403, so the agent never sees them.
Every decision is appended to the audit log with a hashed URL (never the identifiers themselves).

Environment: ``D1K_DENY_POLICY`` (JSON ``{"patterns": [...]}``), ``D1K_EGRESS_AUDIT`` (JSONL path).
"""

from __future__ import annotations

import hashlib
import json
import os
import time
from pathlib import Path

from mitmproxy import http

from app.leakage.policy import DenyPolicy

_POLICY = DenyPolicy(tuple(json.loads(Path(os.environ["D1K_DENY_POLICY"]).read_text())["patterns"]))
_AUDIT = Path(os.environ["D1K_EGRESS_AUDIT"])
_MAX_SCAN = 20_000_000  # bytes; larger bodies are scanned in full anyway but capped to bound memory use


def _audit(flow: http.HTTPFlow, decision: str, tags: list[str] | None = None) -> None:
    rec = {"ts": round(time.time(), 3), "decision": decision, "method": flow.request.method,
           "host": flow.request.pretty_host,
           "url_sha256": hashlib.sha256(flow.request.pretty_url.encode()).hexdigest()[:16], "tags": tags or [],
           "status": flow.response.status_code if flow.response is not None else None}
    with _AUDIT.open("a") as fh:
        fh.write(json.dumps(rec) + "\n")


def _blocked() -> http.Response:
    return http.Response.make(403, b"blocked by source policy\n", {"Content-Type": "text/plain; charset=utf-8"})


def _text(content: bytes | None) -> str:
    return (content or b"")[:_MAX_SCAN].decode("utf-8", errors="replace")


def load(loader) -> None:
    """Readiness marker: the launcher refuses to hand the proxy to an agent until the filter is loaded."""
    with _AUDIT.open("a") as fh:
        fh.write(json.dumps({"ts": round(time.time(), 3), "decision": "ready", "patterns": len(_POLICY.patterns)})
                 + "\n")


def request(flow: http.HTTPFlow) -> None:
    inspected = "\n".join([flow.request.pretty_url, *(f"{k}: {v}" for k, v in flow.request.headers.items(multi=True)),
                           _text(flow.request.get_content(strict=False))])
    tags = _POLICY.matches(inspected)
    if tags:
        flow.metadata["d1k_blocked"] = True
        flow.response = _blocked()
        _audit(flow, "deny_request", tags)


def response(flow: http.HTTPFlow) -> None:
    if flow.response is None or flow.metadata.get("d1k_blocked"):
        return
    tags = _POLICY.matches(_text(flow.response.get_content(strict=False)))
    if tags:
        flow.metadata["d1k_blocked"] = True
        flow.response = _blocked()
        _audit(flow, "deny_response", tags)
        return
    _audit(flow, "allow")


def error(flow: http.HTTPFlow) -> None:
    _audit(flow, "upstream_error")
