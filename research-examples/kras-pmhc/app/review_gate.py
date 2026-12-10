"""Deterministic gate over N objective proposals and their independent falsification reports.

This is `lit2obj_p001_gate.py` generalised from one proposal to many. The nine criteria, their ids
and their pass conditions are unchanged from that file with ONE declared exception, stated here
rather than discovered later:

    `independence_established` now reads the REVIEWER's `independence_verdict`, where the P001
    gate read the proposal's own `independence_from_tombstoned`.

The reason is that the second source cannot ever be satisfied. The pack tells theory agents they
cannot see the eliminated-metric records and must write `unassessed`; a criterion requiring
`independent` from that field therefore fails every proposal that follows the pack, whatever its
science, and a gate with a criterion no proposal can pass does not measure a survivor rate -- it
reports zero and calls it a finding. The falsifier IS given those records, so its verdict is the
only independence finding that exists, and from this wave it is a typed field rather than prose.
The change is declared before any proposal was written, applies to every proposal including P001,
and makes the criterion easier to satisfy, not harder; P001 still fails it, because its reviewer
found independence not demonstrated.

Nothing here edits a proposal or a report. A criterion with a missing input FAILS: "the evidence
was not supplied" and "the evidence was fine" must not reach the same verdict. Useful-hypothesis
yield counts proposals that PASSED, and when it is zero this file refuses to print a cost per
successful hypothesis, because a ratio with a zero denominator is not a cheap hypothesis.
"""

from __future__ import annotations

import argparse
import json
import pathlib
import re

FENCE = re.compile(r"^#+ Falsification JSONL\s*\n```jsonl\s*\n(.*?)^```", re.MULTILINE | re.DOTALL)
VERDICTS = ("PASS_TO_COMPUTATIONAL_TEST", "FALSIFIED_IN_TESTED_SCOPE", "INSUFFICIENT_EVIDENCE",
            "REVISE")
INDEPENDENCE_OK = "independent"
#: The verdict heading must be a HEADING, at the start of a line. One review mentioned
#: "see `## Independent Verdict`" inside its summary, and a plain substring split landed on that
#: inline reference, read the Search Record as the verdict window and found no verdict in a report
#: that stated one plainly nine lines further down.
VERDICT_HEADING = re.compile(r"^#{1,4}[ \t]*(?:Independent[ \t]+)?Verdict\b.*$",
                             re.MULTILINE | re.IGNORECASE)
#: What may follow a line-leading verdict for it to count as that line's declaration: nothing, or
#: punctuation. A letter means the verdict is part of a sentence naming more than one.
DECLARED = re.compile(r"\s*([.:,;!)*`\]\-\u2014\u2013]|$)")


def falsification_rows(text: str) -> list[dict]:
    m = FENCE.search(text)
    if not m:
        return []
    out = []
    for ln in m.group(1).splitlines():
        if ln.strip().startswith("{"):
            try:
                out.append(json.loads(ln))
            except ValueError:
                pass
    return out


def reviewer_verdict(text: str) -> str | None:
    """The verdict under the report's own verdict heading.

    Read from a line that is NOTHING BUT the verdict, allowing markdown decoration -- `REVISE`,
    `**REVISE**`, `` `REVISE` ``. Scanning the window for verdict tokens instead returned None for
    two reviews that had each stated REVISE on its own line and then explained, in the same
    paragraph, why they had not chosen PASS or FALSIFIED_IN_TESTED_SCOPE. Saying why you rejected
    the other verdicts is good reviewing, and a reader that calls it ambiguity punishes it. If no
    standalone line is found, fall back to requiring exactly one token in the window.
    """
    for m in VERDICT_HEADING.finditer(text):
        window = text[m.end():m.end() + 900]
        lines = [ln.strip() for ln in window.splitlines() if ln.strip()]
        standalone = {v for line in lines for v in VERDICTS
                      if line.strip("*`#_.: \t").upper() == v}
        if len(standalone) == 1:
            return standalone.pop()
        # Third attempt at this reader, and the third time a review was penalised for reviewing
        # well. P007's review opens its verdict section `**REVISE.** As written, P007 cannot ...`
        # and then says why it is neither PASS nor FALSIFIED_IN_TESTED_SCOPE -- which the addendum
        # asks for. No line is only a verdict, and the window holds three verdict tokens, so both
        # earlier rules returned None for a report that states its verdict in its first four
        # characters. A verdict that OPENS a line is the verdict; a verdict appearing later in a
        # sentence ("It is not FALSIFIED_IN_TESTED_SCOPE, because...") is discussion.
        # A declaration, not a mention: the token opens the line AND what follows it is
        # punctuation or nothing. `**REVISE.** As written, ...` qualifies; `PASS_TO_COMPUTATIONAL
        # _TEST or REVISE` does not, because the token is followed by a word and the reviewer has
        # named two verdicts. More than one distinct declaration in the window is still ambiguous.
        leading = {v for line in lines for v in VERDICTS
                   if (rest := line.lstrip("*`#_ \t").upper()).startswith(v)
                   and DECLARED.match(rest[len(v):])}
        if len(leading) == 1:
            return leading.pop()
        found = [v for v in VERDICTS if v in window]
        return found[0] if len(found) == 1 else None
    return None


def grade(corpus: pathlib.Path, report_path: pathlib.Path, execution_path: pathlib.Path,
          proposal_id: str) -> dict:
    proposal = json.loads((corpus / "objective_proposal.json").read_text())
    proposal = (proposal if isinstance(proposal, list) else [proposal])[0]
    claims = {c["claim_id"]: c for c in
              json.loads((corpus / "proposal_supporting_claims.json").read_text())}
    refs = {r.get("ref_id"): r for r in
            json.loads((corpus / "proposal_references.json").read_text())}
    report = report_path.read_text() if report_path.is_file() else ""
    rows = [r for r in falsification_rows(report)
            if str(r.get("proposal_id") or proposal_id) == proposal_id]
    verdict = reviewer_verdict(report) if report else None
    execution = (json.loads(execution_path.read_text()) if execution_path.is_file() else {})

    cited = list(proposal.get("evidence_ids") or [])
    quoted = [c for c in cited if (claims.get(c) or {}).get("verbatim_quote")]
    with_ref = [c for c in cited if (claims.get(c) or {}).get("ref_id") in refs]
    fatal = [r for r in rows if r.get("verdict") == "fatal"]
    serious = [r for r in rows if r.get("verdict") == "serious"]
    not_surviving = [r for r in rows if r.get("survives") in ("no", False)]
    indep = [str(r.get("independence_verdict")) for r in rows if r.get("independence_verdict")]
    cost = str(proposal.get("expected_cost") or "")
    # A cited id that names nothing in the claims file at all: the usual cause is a negative
    # search record cited as affirmative support, which is what P001 did with two of them.
    unresolved_cited = [c for c in cited if c not in claims]

    criteria = [
        ("quotation_coverage", len(quoted) == len(cited) and bool(cited),
         "every claim the proposal cites carries a verbatim quote",
         f"{len(quoted)} of {len(cited)} cited claims quoted; unquoted: "
         f"{[c for c in cited if c not in quoted] or 'none'}"),
        ("primary_source_support", len(with_ref) == len(cited) and bool(cited),
         "every cited claim resolves to a reference present in the reference file",
         f"{len(with_ref)} of {len(cited)} resolve; unreferenced: "
         f"{[c for c in cited if c not in with_ref] or 'none'}"),
        ("independent_review_present", bool(rows) and verdict is not None,
         "an independent falsification report exists, with rows and one stated verdict",
         f"{len(rows)} falsification row(s); reviewer verdict {verdict}"),
        ("no_fatal_vulnerability", bool(rows) and not fatal,
         "no vulnerability is judged fatal by the independent reviewer",
         f"{len(fatal)} fatal: {[r.get('vulnerability') for r in fatal] or 'none'}"),
        ("survives_review", bool(rows) and not not_surviving,
         "the reviewer does not record the proposal as failing to survive",
         f"{len(not_surviving)} row(s) with survives=no"),
        ("independence_established", bool(indep) and set(indep) == {INDEPENDENCE_OK},
         "the independent reviewer records this objective as independent of the eliminated "
         "metrics",
         f"reviewer independence_verdict(s) {sorted(set(indep)) or 'none recorded'}; proposal's "
         f"own declaration {proposal.get('independence_from_tombstoned')!r} (unassessed by design)"),
        ("cost_estimated", bool(cost) and "not estimated" not in cost.lower()
         and cost.strip().lower() not in ("unknown", "none", "null"),
         "the proposal states an expected cost",
         f"expected_cost = {cost[:90]!r}"),
        ("falsifying_result_stated", bool(proposal.get("falsifying_result")),
         "the proposal names a concrete falsifying observable",
         "present" if proposal.get("falsifying_result") else "absent"),
        ("reviewer_passes_to_test", verdict == "PASS_TO_COMPUTATIONAL_TEST",
         "the independent reviewer passes the proposal to computational test",
         f"reviewer verdict {verdict}"),
    ]
    failed = [c[0] for c in criteria if not c[1]]
    return {
        "proposal_id": proposal_id,
        "topic_area": proposal.get("lit_context") if isinstance(proposal.get("lit_context"), str)
        else None,
        "summary": (proposal.get("summary") or "")[:300],
        "objective_scope": proposal.get("objective_scope"),
        "finding_type": proposal.get("finding_type"),
        "proposal_unedited": True,
        "reviewer_verdict": verdict,
        "criteria": [{"id": i, "passed": p, "required": req, "found": found}
                     for i, p, req, found in criteria],
        "n_failed": len(failed),
        "failed": failed,
        "gate_result": "PASS_TO_COMPUTATIONAL_TEST" if not failed else "FAIL",
        "n_falsification_rows": len(rows),
        "fatal_vulnerabilities": [r.get("vulnerability") for r in fatal],
        "serious_vulnerabilities": [r.get("vulnerability") for r in serious],
        "independence_verdicts": sorted(set(indep)),
        "cited_ids_resolving_to_no_claim": unresolved_cited,
        "review_cost_usd": execution.get("cost_usd"),
        "review_status": execution.get("status"),
        "review_validation_ok": (execution.get("validation") or {}).get("ok"),
        "review_validation_errors": (execution.get("validation") or {}).get("errors", []),
    }


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--manifest", type=pathlib.Path, required=True,
                    help="JSON list of {proposal_id, corpus, review, execution, theory_cost_usd}. "
                         "`review` is the FALSIFIER's report; a manifest entry that names the "
                         "theory report instead will show zero falsification rows for a proposal "
                         "that was in fact reviewed.")
    ap.add_argument("--out", type=pathlib.Path,
                    default=pathlib.Path("workspace/results/lit2obj_objective_gate.json"))
    args = ap.parse_args()

    entries = json.loads(args.manifest.read_text())
    missing = [e["proposal_id"] for e in entries if "review" not in e]
    if missing:
        raise SystemExit(f"manifest entries without a `review` path: {missing}")
    graded = [grade(pathlib.Path(e["corpus"]), pathlib.Path(e["review"]),
                    pathlib.Path(e["execution"]), e["proposal_id"]) for e in entries]
    for e, g in zip(entries, graded, strict=True):
        g["theory_cost_usd"] = e.get("theory_cost_usd")
        g["mechanism_family"] = e.get("mechanism_family")
        g["theory_assignment"] = e.get("theory_assignment")
        g["falsifier_assignment"] = e.get("falsifier_assignment")

    survivors = [g for g in graded if g["gate_result"] == "PASS_TO_COMPUTATIONAL_TEST"]
    spend = round(sum((g.get("theory_cost_usd") or 0) + (g.get("review_cost_usd") or 0)
                      for g in graded), 4)
    fatal_modes = sorted({v for g in graded for v in g["fatal_vulnerabilities"] if v})
    criterion_fails: dict[str, int] = {}
    for g in graded:
        for c in g["failed"]:
            criterion_fails[c] = criterion_fails.get(c, 0) + 1

    out = {
        "schema": "lit2obj-objective-gate-v1",
        "criteria_source": "predeclared in analysis/lit2obj_objective_gate.py; unchanged from "
                           "p001-gate-v1 except independence_established, whose source is "
                           "declared in this file's docstring",
        "n_proposals": len(graded),
        "n_survivors": len(survivors),
        "useful_hypothesis_yield": len(survivors),
        "survivor_ids": [g["proposal_id"] for g in survivors],
        "agent_spend_on_these_proposals_usd": spend,
        "cost_per_successful_hypothesis_usd": (
            "undefined: zero proposals passed the gate, so the denominator is zero"
            if not survivors else round(spend / len(survivors), 4)),
        "distinct_fatal_failure_modes": fatal_modes,
        "n_distinct_fatal_failure_modes": len(fatal_modes),
        "criterion_failure_counts": criterion_fails,
        "repairs_applied_to_evidence": "none: missing quotes, missing cost estimates and absent "
                                       "independence verdicts are recorded as failures, not "
                                       "filled in",
        "proposals": graded,
    }
    args.out.write_text(json.dumps(out, indent=1) + "\n")

    for g in graded:
        print(f"\n=== {g['proposal_id']} ({g.get('mechanism_family') or '?'}) "
              f"reviewer={g['reviewer_verdict']}")
        for c in g["criteria"]:
            print(f"  [{'PASS' if c['passed'] else 'FAIL'}] {c['id']:28s} {c['found']}")
        print(f"  -> {g['gate_result']} ({g['n_failed']} criteria failed)")
    print(f"\nproposals {out['n_proposals']} | survivors {out['n_survivors']} | "
          f"distinct fatal failure modes {out['n_distinct_fatal_failure_modes']}: {fatal_modes}")
    print(f"agent spend on these proposals ${spend:.4f}")
    print(f"cost per successful hypothesis: {out['cost_per_successful_hypothesis_usd']}")
    print(f"-> {args.out}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
