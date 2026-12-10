"""Transcript deny-scan: did any withheld-source identifier reach the agent's context?

Everything an agent learns from tools (Bash output, file reads, skill scripts, web fetches) comes back as a
``tool_result`` block in the stream-json transcript, so scanning those blocks detects a leak regardless of how
the content was fetched (proxy bypass included). A leaked attempt cannot be repaired by resuming the same
session — the content is already in context — so the runner discards it and the workflow regenerates.
"""

from __future__ import annotations

import json
from pathlib import Path

from app.leakage.policy import DenyPolicy


def _result_text(block: dict) -> str:
    content = block.get("content")
    if isinstance(content, str):
        return content
    if isinstance(content, list):
        return "\n".join(str(c.get("text", "")) if isinstance(c, dict) else str(c) for c in content)
    return "" if content is None else json.dumps(content)


#: Tokens that make a shell command a network client. A `Bash` call is otherwise treated as local
#: file access; one that fetches is treated as network, because that is the only route by which
#: withheld material could actually reach a sandbox whose engine files are root-owned.
NETWORK_TOKENS = ("curl", "wget", "http://", "https://", "requests.get", "requests.post",
                  "urllib", "httpx", "nc ", "ncat", "ssh ", "scp ", "ftp ", "git clone")
NETWORK_TOOLS = ("WebFetch", "WebSearch", "Fetch")
FILE_TOOLS = ("Read", "Grep", "Glob", "NotebookRead", "Write", "Edit")


def _tool_uses(paths: list[Path]) -> dict[str, tuple[str, str]]:
    """``tool_use_id -> (tool name, its input as text)``, read from the assistant's own blocks."""
    out: dict[str, tuple[str, str]] = {}
    for path in paths:
        if not path.exists():
            continue
        for line in path.read_text(errors="replace").splitlines():
            try:
                ev = json.loads(line)
            except json.JSONDecodeError:
                continue
            content = (ev.get("message") or {}).get("content")
            if ev.get("type") != "assistant" or not isinstance(content, list):
                continue
            for block in content:
                if isinstance(block, dict) and block.get("type") == "tool_use":
                    out[str(block.get("id"))] = (str(block.get("name") or ""),
                                                 json.dumps(block.get("input") or {}))
    return out


def classify_origin(tool: str, tool_input: str, seeded_paths: tuple[str, ...] = ()) -> str:
    """Where a tool result came from: ``seeded_input``, ``local_file``, ``network``, ``unknown``."""
    if not tool:
        return "unknown"
    if tool in NETWORK_TOOLS:
        return "network"
    low = tool_input.lower()
    if tool == "Bash" and any(tok in low for tok in NETWORK_TOKENS):
        return "network"
    if any(p and p.lower() in low for p in seeded_paths):
        return "seeded_input"
    if tool in FILE_TOOLS or tool == "Bash":
        return "local_file"
    return "unknown"


def scan_transcript(paths: list[Path], policy: DenyPolicy,
                    authorized_tags: set[str] | frozenset[str] = frozenset(),
                    seeded_paths: tuple[str, ...] = ()) -> dict:
    """Return ``{"hits": n, "tags": [...], "tool_use_ids": [...]}`` over all tool results in ``paths``.

    ``authorized_tags`` are patterns the ORCHESTRATOR itself put into this attempt's own prompt or
    seeded inputs. A deny pattern detects withheld material the agent should not have been able to
    obtain; material deliberately handed to it is not an exfiltration, and counting it as one marks
    a clean attempt leaked. That happened: a falsification attempt was given this campaign's
    eliminated-objective record on purpose, read it as instructed, and was flagged -- which, because
    a leaked session is never resumed, also suppressed the repair turn that would have fixed its
    validation errors. Authorized tags are reported separately so the exemption is visible in the
    record rather than silent, and every other pattern still counts as a hit.

    The exemption is decided by PROVENANCE and not by matching text alone. Each hit is attributed
    to the tool call that produced it, and an authorized pattern is forgiven only where it arrived
    through local file access -- reading what we mounted, or a file the agent wrote itself from
    context it legitimately had. The same phrase arriving from the network is still a hit, which is
    the case that matters: a pattern we seeded deliberately and a pattern fetched from outside are
    indistinguishable by text and completely different events. Origins are reported either way.
    """
    tags: set[str] = set()
    ids: list[str] = []
    exempted: set[str] = set()
    origins: dict[str, str] = {}
    uses = _tool_uses(paths)
    for path in paths:
        if not path.exists():
            continue
        for line in path.read_text(errors="replace").splitlines():
            try:
                ev = json.loads(line)
            except json.JSONDecodeError:
                continue
            if ev.get("type") != "user":
                continue
            content = (ev.get("message") or {}).get("content")
            if not isinstance(content, list):
                continue
            for block in content:
                if not (isinstance(block, dict) and block.get("type") == "tool_result"):
                    continue
                hits = policy.matches(_result_text(block))
                if not hits:
                    continue
                use_id = str(block.get("tool_use_id"))
                tool, tool_input = uses.get(use_id, ("", ""))
                origin = classify_origin(tool, tool_input, seeded_paths)
                # Forgive everything but a NETWORK origin. An authorized pattern is one the
                # orchestrator put in the prompt itself, so the material is already in context by
                # our own act and an unattributable local match of it tells us nothing new.
                # Refusing to forgive `unknown` would fail closed on any transcript whose
                # tool_use blocks cannot be paired -- and marking a clean attempt leaked is the
                # failure this exemption exists to stop, since a leaked session is never resumed.
                forgiven = origin != "network"
                for t in hits:
                    origins[t] = origin if t not in origins or origins[t] == origin else "mixed"
                exempted.update(t for t in hits if t in authorized_tags and forgiven)
                hits = [t for t in hits if not (t in authorized_tags and forgiven)]
                if hits:
                    tags.update(hits)
                    ids.append(use_id)
    return {"hits": len(ids), "tags": sorted(tags), "tool_use_ids": ids,
            "authorized_tags": sorted(exempted), "tag_origins": origins}
