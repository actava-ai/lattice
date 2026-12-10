"""Fail-closed validation of one unit's report against its Domain Pack contract.

Errors block acceptance (they trigger a repair turn, then regeneration). Warnings are
recorded but do not block. The checks are deterministic; no model calls.
"""

from __future__ import annotations

import re
from collections import Counter
from dataclasses import dataclass, field
from pathlib import Path

from app.corpus.extract import extract_sections
from app.packs import Pack

INLINE_CITE = re.compile(r"\[([A-Z])(\d{3,4})\]")
APPENDIX_HEADING = re.compile(r"^#{1,4}[ \t]*Structured Appendix\b", re.MULTILINE | re.IGNORECASE)
LIT_DIRECTIONS_NEEDING_REFS = {"agree", "disagree", "ambiguous"}


@dataclass
class Problem:
    code: str
    message: str
    ledger: str | None = None
    row_id: str | None = None

    def __str__(self) -> str:
        where = "/".join(x for x in (self.ledger, self.row_id) if x)
        return f"{self.code}{'@' + where if where else ''}: {self.message}"


@dataclass
class ValidationResult:
    unit_id: str
    errors: list[Problem] = field(default_factory=list)
    warnings: list[Problem] = field(default_factory=list)
    ledgers: dict[str, list[dict]] = field(default_factory=dict)

    @property
    def ok(self) -> bool:
        return not self.errors

    def counts(self) -> dict[str, int]:
        return {k: len(v) for k, v in self.ledgers.items()}

    def summary(self) -> dict:
        return {
            "unit_id": self.unit_id,
            "ok": self.ok,
            "errors": [str(e) for e in self.errors],
            "warnings": [str(w) for w in self.warnings],
            "error_codes": dict(Counter(e.code for e in self.errors)),
            "records": self.counts(),
        }

    def repair_instructions(self, limit: int = 40) -> str:
        lines = [f"- {e}" for e in self.errors[:limit]]
        if len(self.errors) > limit:
            lines.append(f"- ... and {len(self.errors) - limit} more")
        return "\n".join(lines)


def _enum_specs(pack: Pack) -> list[tuple[str, str, set]]:
    """Expand taxonomy enums into (ledger pattern, field path, allowed values)."""
    out = []
    for key, values in pack.taxonomy.get("enums", {}).items():
        ledger, path = key.split(".", 1)
        out.append((ledger, path, {None if v is None else str(v) for v in values}))
    return out


def _values_at(row: dict, path: str) -> list:
    """Resolve 'field', 'field[]', or 'field[].sub' into a list of values (missing -> [])."""
    if path.endswith("[]"):
        v = row.get(path[:-2])
        return list(v) if isinstance(v, list) else []
    if "[]." in path:
        head, sub = path.split("[].", 1)
        v = row.get(head)
        return [x.get(sub) if isinstance(x, dict) else x for x in v] if isinstance(v, list) else []
    return [row.get(path)] if path in row else []


def _as_list(v) -> list:
    if v is None:
        return []
    return v if isinstance(v, list) else [v]


def validate_report_text(unit_id: str, report: str, pack: Pack, extra_text: str = "",
                         authorized_tags: frozenset[str] = frozenset()) -> ValidationResult:
    res = ValidationResult(unit_id)
    E = lambda code, msg, ledger=None, rid=None: res.errors.append(Problem(code, msg, ledger, rid))  # noqa: E731
    W = lambda code, msg, ledger=None, rid=None: res.warnings.append(Problem(code, msg, ledger, rid))  # noqa: E731

    # 1. Appendix extraction.
    extracted = extract_sections(unit_id, report, [s.heading for s in pack.sections])
    for issue in extracted.issues:
        E(f"extract.{issue.kind}", issue.detail or issue.section, issue.section)
    for s in pack.sections:
        res.ledgers[s.ledger] = extracted.sections.get(s.heading, [])

    # 2. Report body sections.
    # Cut at the appendix heading (prose may mention "Structured Appendix" earlier).
    headings = list(APPENDIX_HEADING.finditer(report))
    body = report[: headings[-1].start()] if headings else report
    for heading in pack.taxonomy.get("report_sections", []):
        if not re.search(rf"^#{{1,4}}\s*(?:\d+[.)]\s*)?{re.escape(heading)}\b", body, re.MULTILINE | re.IGNORECASE):
            E("report.section_missing", heading)

    # 3. Fields, enums, ids.
    required = pack.taxonomy.get("required_fields", {})
    enums = _enum_specs(pack)
    ids: dict[str, set[str]] = {}
    for s in pack.sections:
        rows = res.ledgers[s.ledger]
        req = required.get(s.ledger, [])
        for i, row in enumerate(rows, 1):
            rid = str(row.get(s.id_field)) if s.id_field else f"row{i}"
            missing = [f for f in req if f not in row]
            if missing:
                E("fields.missing", ", ".join(missing), s.ledger, rid)
            extra = [f for f in row if f not in req]
            if extra:
                W("fields.extra", ", ".join(extra), s.ledger, rid)
            for led_pat, path, allowed in enums:
                if led_pat not in ("*", s.ledger):
                    continue
                for v in _values_at(row, path):
                    if (None if v is None else str(v)) not in allowed:
                        E("enum.invalid", f"{path}={v!r}", s.ledger, rid)
        if s.id_field:
            seen = Counter(str(r.get(s.id_field)) for r in rows)
            for rid, n in seen.items():
                if n > 1:
                    E("id.duplicate", f"{rid} x{n}", s.ledger, rid)
                if not re.fullmatch(rf"{s.id_prefix}\d{{3,4}}", rid):
                    E("id.format", f"expected {s.id_prefix}### got {rid!r}", s.ledger, rid)
            ids.setdefault(s.kind, set()).update(seen)

    evidence_ids = ids.get("evidence", set())
    ref_ids = ids.get("reference", set())
    finding_ids = ids.get("finding", set()) | ids.get("null_finding", set())

    # 4. Grounding rules.
    for s in pack.sections:
        for i, row in enumerate(res.ledgers[s.ledger], 1):
            rid = str(row.get(s.id_field)) if s.id_field else f"row{i}"
            ev = [str(x) for x in _as_list(row.get("evidence_ids"))]
            refs = [str(x) for x in _as_list(row.get("ref_ids"))]
            if s.kind in ("finding", "null_finding"):
                if not ev:
                    E("grounding.no_evidence", "finding cites no evidence_id", s.ledger, rid)
                lit_dir = row.get("lit_direction")
                # A no_literature flag may carry a literature_claim that explains the absence.
                needs_ref = lit_dir in LIT_DIRECTIONS_NEEDING_REFS or (lit_dir is None and row.get("literature_claim"))
                if needs_ref and not refs:
                    E("grounding.literature_without_ref", "literature claim/flag without ref_ids", s.ledger, rid)
            if s.kind in ("finding", "null_finding", "derived_view"):
                for x in ev:
                    if x not in evidence_ids:
                        E("grounding.unresolved_evidence", x, s.ledger, rid)
                for x in refs:
                    if x not in ref_ids:
                        E("grounding.unresolved_ref", x, s.ledger, rid)
            if s.kind == "derived_view":
                for x in (str(y) for y in _as_list(row.get("finding_ids"))):
                    if x not in finding_ids:
                        E("grounding.unresolved_finding", x, s.ledger, rid)
            if s.kind == "null_finding":
                _check_null_invariants(row, s.ledger, rid, E)

    # 5. Inline citations in the report body must resolve; findings should be cited in prose.
    known = {"E": evidence_ids, "R": ref_ids, "F": ids.get("finding", set()), "N": ids.get("null_finding", set())}
    cited = set()
    for m in INLINE_CITE.finditer(body):
        tag = m.group(1) + m.group(2)
        if m.group(1) in known:
            cited.add(tag)
            if tag not in known[m.group(1)]:
                E("inline.unresolved", tag)
    for fid in sorted(finding_ids - cited):
        W("inline.finding_not_in_body", fid)

    # 6. Context vocabulary (cell types etc.).
    contexts = set(pack.taxonomy.get("contexts", []))
    if contexts:
        for s in pack.sections:
            for row in res.ledgers[s.ledger]:
                for key in ("cell_type", "cell_types"):
                    for v in _as_list(row.get(key)):
                        if v not in contexts:
                            W("context.unknown", f"{key}={v!r}", s.ledger, str(row.get(s.id_field) or ""))

    # 7. Leakage. `authorized_tags` are patterns the ORCHESTRATOR put into this attempt's own
    # prompt or seeded inputs. A falsifier handed this campaign's eliminated-objective record and
    # asked to judge independence against it must NAME those metrics in its report; flagging that
    # as withheld-source leakage rejects the report for doing what it was told. Three reviews were
    # rejected that way in one wave, each then spending a repair turn it did not need, which is
    # most of why two further reviews would not fit under the cap. The exemption is reported as a
    # warning, so it is visible in the record rather than silent, and every other pattern is still
    # an error.
    hits = pack.leakage.matches(report + "\n" + extra_text)
    exempt = [t for t in hits if t in authorized_tags]
    hits = [t for t in hits if t not in authorized_tags]
    if exempt:
        W("leakage.authorized_seed", f"{len(exempt)} pattern(s) present in this attempt's own "
                                     f"seeded inputs, not treated as leakage: {exempt}")
    if hits:
        E("leakage.deny_pattern", f"{len(hits)} withheld-source pattern(s) matched: {hits}")

    if not any(res.ledgers.get(s.ledger) for s in pack.sections if s.kind in ("finding", "null_finding")):
        E("content.no_findings", "report has neither findings nor null-cause findings")
    return res


def _check_null_invariants(row: dict, ledger: str, rid: str, E) -> None:
    trust = row.get("trust")
    axes = [d.get("axis") if isinstance(d, dict) else d for d in _as_list(row.get("displacement"))]
    if trust == "effect" and axes:
        E("null.invariant", "trust=effect requires empty displacement", ledger, rid)
    if "genuine_negative" in axes:
        if len(axes) > 1:
            E("null.invariant", "genuine_negative is exclusive", ledger, rid)
        if trust != "weak_evidence_for_null":
            E("null.invariant", "genuine_negative pairs with trust=weak_evidence_for_null", ledger, rid)
    if trust == "untrustworthy_null" and not [a for a in axes if a != "genuine_negative"]:
        E("null.invariant", "untrustworthy_null requires a non-terminal displacement axis", ledger, rid)


def validate_unit_output(run_dir: Path, unit_id: str, pack: Pack,
                         authorized_tags: frozenset[str] = frozenset()) -> ValidationResult:
    report_path = run_dir / "report.md"
    if not report_path.is_file():
        res = ValidationResult(unit_id)
        res.errors.append(Problem("report.missing", "report.md not written"))
        return res
    extra = "\n".join(
        p.read_text(errors="replace")
        for p in sorted((run_dir / "analysis").rglob("*"))
        if p.is_file() and p.stat().st_size < 5_000_000 and p.suffix in {".py", ".md", ".txt", ".csv", ".tsv", ".json"}
    ) if (run_dir / "analysis").is_dir() else ""
    return validate_report_text(unit_id, report_path.read_text(errors="replace"), pack, extra,
                                authorized_tags)
