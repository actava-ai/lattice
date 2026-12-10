"""Deterministic report -> ledger extraction.

A unit report is Markdown followed by a ``Structured Appendix`` containing one fenced
JSONL block per ledger section, each introduced by a ``## <Section> JSONL`` heading
(heading depth 2-4). Section names come from the Domain Pack. Invalid JSON lines are
recorded as issues and skipped; no semantic repair and no model calls happen here.
"""

from __future__ import annotations

import json
import re
from collections.abc import Iterable, Sequence
from dataclasses import dataclass, field

FENCE_RE = re.compile(r"^```[a-zA-Z]*\s*$")


@dataclass
class ExtractionIssue:
    unit_id: str
    section: str
    kind: str
    detail: str = ""
    block_line: int | None = None
    raw: str | None = None

    def as_dict(self) -> dict:
        return {k: v for k, v in self.__dict__.items() if v is not None}


@dataclass
class ExtractedReport:
    unit_id: str
    sections: dict[str, list[dict]] = field(default_factory=dict)
    issues: list[ExtractionIssue] = field(default_factory=list)


def _heading_re(section: str) -> re.Pattern[str]:
    # Accept "## X JSONL" (depth 1-4), a bare "X JSONL" line, or "**X JSONL**", optionally with a colon.
    return re.compile(
        rf"^(?:#{{1,4}}[ \t]*|\*\*)?{re.escape(section)}[ \t]+JSONL(?:\*\*)?:?[ \t]*$", re.MULTILINE
    )


def _fenced_block_after(text: str, start: int) -> tuple[list[str], bool] | None:
    """Return (lines, closed) of the first fenced block after the heading at ``start``."""
    lines = text[start:].splitlines()
    inside = False
    block: list[str] = []
    for line in lines[1:]:  # skip the heading line itself
        if not inside:
            if FENCE_RE.match(line.strip()):
                inside = True
            elif line.strip().startswith("#"):
                return None  # next heading reached before any fence
            continue
        if line.strip() == "```":
            return block, True
        block.append(line)
    return (block, False) if inside else None


def extract_sections(unit_id: str, report: str, sections: Sequence[str]) -> ExtractedReport:
    out = ExtractedReport(unit_id=unit_id)
    for section in sections:
        matches = list(_heading_re(section).finditer(report))
        if not matches:
            out.sections[section] = []
            out.issues.append(ExtractionIssue(unit_id, section, "section_missing"))
            continue
        # The appendix comes last; when a heading repeats, the last occurrence is the appendix.
        found = _fenced_block_after(report, matches[-1].start())
        if found is None:
            out.sections[section] = []
            out.issues.append(ExtractionIssue(unit_id, section, "fence_missing"))
            continue
        block, closed = found
        if not closed:
            out.issues.append(ExtractionIssue(unit_id, section, "missing_close_fence"))
        rows: list[dict] = []
        for i, line in enumerate(block, start=1):
            if not line.strip():
                continue
            try:
                obj = json.loads(line)
            except json.JSONDecodeError as exc:
                out.issues.append(
                    ExtractionIssue(unit_id, section, "invalid_json_line_skipped", str(exc), i, line)
                )
                continue
            if not isinstance(obj, dict):
                out.issues.append(ExtractionIssue(unit_id, section, "non_object_line_skipped", "", i, line))
                continue
            rows.append(obj)
        out.sections[section] = rows
    return out


def iter_reports_jsonl(
    path, unit_key: str = "gene_target", text_key: str = "final_report"
) -> Iterable[tuple[str, str]]:
    with open(path, encoding="utf-8") as fh:
        for line in fh:
            if line.strip():
                rec = json.loads(line)
                yield rec[unit_key], rec[text_key]
