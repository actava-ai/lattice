"""Frozen query corpus: a release's ledgers plus its bottom-up claim layer, in the form the ``corpus`` skill reads.

Port of the reference paper's corpus release (``shi`` / ``shi_holdout``): target-scoped Finding doc ids
("Unit:F001"), the claim graph (claims, contributions, finding dispositions) and a calibration contract of
inventory counts. ``exclude_units`` enforces holdout isolation: those units may not appear as targets anywhere,
and the build fails if any ledger row or claim contribution still names one.
"""

from __future__ import annotations

import hashlib
import json
import re
from collections import Counter
from pathlib import Path

LEDGERS = ("findings", "null_findings", "pathways", "cell_types", "evidence", "references")
CLAIM_FILES = {"claims": "claims.jsonl", "contributions": "contributions.jsonl",
               "finding_dispositions": "finding_dispositions.jsonl"}


class CorpusBuildError(RuntimeError):
    pass


# Per-perturbation cell abundance is the R6 depletion signal itself: a corpus for that task must not carry it.
COUNT_KEY = re.compile(r"^n_(?:pert|ctrl|cells?)", re.I)
COUNT_TEXT = (
    # an n_pert / n_ctrl mention and the numeric run after it ("n_pert 30 (001) to 154 (151)", "n_pert median 79")
    (re.compile(r"\bn_(?:pert|ctrl|cells?)\w*(?:\s*(?:[=:~,\u2013-]|to|from|range|median|mean|min|max|of|between|and"
                r"|\(\w[\w ]*\)|\d[\d,.]*))*", re.I), "n=[redacted]"),
    (re.compile(r"\bn\s*=\s*~?\d[\d,]*(?:\s*(?:/|vs\.?|and|,|to|-|\u2013)\s*~?\d[\d,]*)*", re.I), "n=[redacted]"),
    # "154 cells", "23 perturbed nuclei", "40-158 cells"; not decimals (FDR<0.10) or gene symbols (Coq5 cells)
    (re.compile(r"(?<![\w.])~?\d[\d,]*(?:\s*(?:[-\u2013]|to)\s*\d[\d,]*)?\s+(?:[A-Za-z][\w-]*\s+){0,2}?"
                r"(?:nuclei|nucleus|cells)\b", re.I), "[redacted] cells"),
)


# Sentences about cell abundance, depletion or survival in data-derived text state the R6 label in words. Literature
# fields are prior knowledge (the reference's depletion agent read function dossiers) and are left intact.
ABUNDANCE = re.compile(
    r"deplet|survivor|surviv(?:al|ing|e)|abundan|cell[- ]?counts?|nuclei counts?"
    r"|counts? of (?:perturbed )?(?:cells|nuclei)|representation|under-?represent|over-?represent|dropout|viabilit"
    r"|fewer (?:perturbed )?(?:cells|nuclei|neurons)|more (?:perturbed )?(?:cells|nuclei)"
    r"|(?:cell|neuron|nuclei) loss|loss of (?:perturbed )?(?:cells|nuclei|neurons)"
    r"|(?:largest|smallest) (?:group|groups)|n_pert|n_ctrl", re.I)
LITERATURE_KEYS = frozenset({"literature_claim", "citation", "url", "source", "source_type", "ref_slug", "title"})
SENTENCE = re.compile(r"(?<=[.;!?])\s+")


def _redact_text(text: str) -> str:
    kept, dropped = [], False
    for sent in SENTENCE.split(text):
        if ABUNDANCE.search(sent):
            dropped = True
        else:
            kept.append(sent)
    text = " ".join(kept) + (" [abundance statement redacted]" if dropped else "")
    for pat, rep in COUNT_TEXT:
        text = pat.sub(rep, text)
    return text.strip()


def redact_counts(value, key: str | None = None):
    """Remove per-perturbation abundance from data-derived text: count fields, count phrases ("n_pert=79", "154
    cells") and whole sentences about depletion, survival or cell counts. Literature fields are kept."""
    if isinstance(value, dict):
        return {k: redact_counts(v, k) for k, v in value.items() if not COUNT_KEY.match(k)}
    if isinstance(value, list):
        return [redact_counts(v, key) for v in value]
    if isinstance(value, str) and key not in LITERATURE_KEYS:
        return _redact_text(value)
    return value


def _rows(path: Path) -> list[dict]:
    return [json.loads(x) for x in path.read_text().splitlines() if x.strip()]


def _write(path: Path, rows: list[dict]) -> None:
    path.write_text("".join(json.dumps(r, sort_keys=True) + "\n" for r in rows))


def _sha(path: Path) -> str:
    return hashlib.sha256(path.read_bytes()).hexdigest()


def calibration(findings: list[dict], nulls: list[dict], claims: list[dict], contributions: list[dict]) -> dict:
    """Inventory descriptors only; none estimates biological importance or predictive performance."""
    by_type_conf = Counter((f["finding_type"], f.get("confidence")) for f in findings)
    with_claim = {c["finding_doc_id"] for c in contributions}
    return {
        "counts": {"findings": len(findings), "null_findings": len(nulls), "claims": len(claims),
                   "claim_contributions": len(contributions),
                   "targets_with_findings": len({f["target_gene"] for f in findings}),
                   "findings_with_claim_contributions": len(with_claim),
                   "findings_with_comparators": sum(1 for f in findings if f.get("comparators"))},
        "finding_types": dict(Counter(f["finding_type"] for f in findings).most_common()),
        "finding_confidence": dict(Counter(f.get("confidence") for f in findings).most_common()),
        "finding_confidence_by_type": [{"finding_type": t, "confidence": c, "count": n}
                                       for (t, c), n in sorted(by_type_conf.items(), key=str)],
        "null_causes": dict(Counter(n.get("null_cause") for n in nulls).most_common()),
        "claim_confidence": dict(Counter(c.get("confidence") for c in claims).most_common()),
        "claim_roles": dict(Counter(c["role"] for c in contributions).most_common()),
        "interpretation": "Inventory descriptors of the frozen corpus. Counts are not biological rank or evidence "
                          "of an effect; the reports and the screen data describe the same experiment.",
    }


def build_corpus(release: Path, claims_dir: Path | None, out: Path, corpus_id: str,
                 exclude_units: set[str] | None = None, redact: bool = False) -> dict:
    """``redact``: strip per-perturbation cell counts from every row (see ``redact_counts``)."""
    exclude = {u.casefold() for u in exclude_units or ()}
    out.mkdir(parents=True, exist_ok=False)
    ledgers = {}
    for name in LEDGERS:
        rows = []
        for r in _rows(release / "ledgers" / f"{name}.jsonl"):
            unit = r.pop("unit_id")
            if unit.casefold() in exclude:
                continue
            r["target_gene"] = unit
            if name in ("findings", "null_findings"):
                r["doc_id"] = f"{unit}:{r['finding_id']}"
            rows.append(r)
        ledgers[name] = rows
    targets = {f["target_gene"] for f in ledgers["findings"]} | {n["target_gene"] for n in ledgers["null_findings"]}
    docs = {f["doc_id"] for f in ledgers["findings"]}
    claim_rows = {k: [] for k in CLAIM_FILES}
    if claims_dir is not None:
        for k, fname in CLAIM_FILES.items():
            claim_rows[k] = _rows(claims_dir / fname)
        bad = [c for c in claim_rows["contributions"] if c["finding_doc_id"] not in docs]
        if bad:
            raise CorpusBuildError(f"{len(bad)} claim contributions cite findings outside the corpus, "
                                   f"e.g. {bad[0]['finding_doc_id']}")
        claim_rows["finding_dispositions"] = [d for d in claim_rows["finding_dispositions"]
                                              if d["finding_doc_id"] in docs]
    leaked = sorted({t for t in targets if t.casefold() in exclude}
                    | {g for c in claim_rows["claims"] for g in c.get("target_genes") or [] if g.casefold() in exclude})
    if leaked:
        raise CorpusBuildError(f"excluded units still present as targets: {leaked[:10]}")
    if redact:
        ledgers = {k: redact_counts(v) for k, v in ledgers.items()}
        claim_rows = {k: redact_counts(v) for k, v in claim_rows.items()}
    for name, rows in ledgers.items():
        _write(out / f"{name}.jsonl", rows)
    for k, fname in CLAIM_FILES.items():
        _write(out / fname, claim_rows[k])
    cal = calibration(ledgers["findings"], ledgers["null_findings"], claim_rows["claims"],
                      claim_rows["contributions"])
    (out / "calibration.json").write_text(json.dumps(cal, indent=1, sort_keys=True))
    files = sorted(p.name for p in out.iterdir())
    manifest = {"corpus_id": corpus_id, "release": release.name,
                "claims": claims_dir.parent.name if claims_dir else None,
                "targets": len(targets), "excluded_units": len(exclude),
                "redaction": "abundance" if redact else None,
                "files": {f: _sha(out / f) for f in files}}
    (out / "manifest.json").write_text(json.dumps(manifest, indent=1, sort_keys=True))
    return manifest
