"""Build the assignment table: 200 bounded research assignments across four roles.

Duplication is the main failure mode of a literature fleet: eighty scouts given "search TCR
specificity" return the same twenty papers and the orchestrator cannot tell independent support
from one paper counted twenty times. So every scout gets a DISTINCT sub-query inside its topic
area, with its own seed terms, and the deduplication is by DOI afterwards regardless.

Phases exist because falsification cannot precede formulation. Scouts (phase 1) feed theory agents
(phase 2), whose proposals are attacked by falsifiers that did not write them (phase 3), and
synthesis audits the record (phase 4). `depends_on` is filled by the launcher once the preceding
phase has published, not here -- this file lays out the shape, not the wiring.
"""

from __future__ import annotations

import sys
from pathlib import Path

import pandas as pd

# 12 topic areas x sub-queries. The sub-queries are the actual unit of work: each is narrow enough
# that two scouts on the same area do not collide, and each names the kind of evidence wanted.
TOPICS: dict[str, list[str]] = {
    "tcr_pmhc_specificity": [
        "structural basis of TCR discrimination between single-residue peptide variants",
        "peptide position-specific contributions to TCR recognition, position-scanning data",
        "germline-encoded versus CDR3 contributions to peptide readout",
        "measured affinity windows between cognate and single-substitution peptides",
        "TCR recognition of neoantigen versus self peptide pairs, paired measurements",
        "MHC-restricted versus peptide-centric recognition modes",
        "anchor versus non-anchor residue substitution effects on TCR binding",
    ],
    "tcr_crossreactivity": [
        "quantitative degeneracy of TCR recognition, how many peptides one TCR binds",
        "cross-reactivity prediction methods and their measured failure rates",
        "molecular mimicry and the structural limits of discrimination",
        "combinatorial peptide library definitions of TCR specificity",
        "off-target recognition in engineered TCR clinical failures",
        "benchmarks containing both recognised and non-recognised peptides",
    ],
    "ddg_mutation_energetics": [
        "experimental DDG of binding for single point mutations at protein interfaces",
        "computational DDG prediction accuracy on blind interface mutation benchmarks",
        "charge-change mutations and their measured interface energetic consequences",
        "SKEMPI-style curated interface mutation datasets, composition and limits",
        "glycine to aspartate substitution effects on interface energetics",
        "alanine scanning versus full mutation scanning discrepancies",
        "DDG prediction methods that failed their own controls",
    ],
    "conformational_selection_induced_fit": [
        "conformational selection versus induced fit discrimination from kinetic data",
        "pre-existing conformational ensembles in peptide-MHC complexes",
        "receptor-bound versus free conformational differences in pMHC structures",
        "allosteric or distal effects of peptide substitution on MHC surface",
        "loop plasticity and its effect on interface prediction accuracy",
    ],
    "multistate_negative_design": [
        "negative design principles for specificity in computational protein design",
        "multi-state design methods and their experimental success rates",
        "explicit anti-target energy terms in binder design, measured outcomes",
        "specificity versus affinity tradeoffs in designed proteins",
        "negative design failures and why they failed",
    ],
    "interface_electrostatics_desolvation": [
        "buried charge desolvation penalties at protein interfaces, measured",
        "electrostatic complementarity metrics and their predictive validity",
        "Poisson-Boltzmann versus generalised Born accuracy for interface charges",
        "salt bridge contributions to specificity rather than affinity",
        "pH and ionic strength dependence as a specificity probe",
    ],
    "water_mediated_recognition": [
        "ordered water molecules at peptide-MHC and TCR interfaces",
        "water-mediated hydrogen bond networks as specificity determinants",
        "explicit water models in interface prediction, measured improvement",
        "displacement of structural water on mutation, experimental evidence",
    ],
    "interface_frustration": [
        "local energetic frustration at protein binding interfaces",
        "frustration-based identification of functional versus structural interfaces",
        "frustration metrics applied to designed proteins",
    ],
    "kinetics_residence_time": [
        "association and dissociation rate contributions to TCR specificity",
        "residence time rather than affinity as the determinant of discrimination",
        "kinetic proofreading models of T-cell antigen discrimination",
        "measured on-rate versus off-rate selectivity for peptide variants",
    ],
    "ensemble_prediction": [
        "ensemble and multi-seed approaches to interface prediction, measured gains",
        "variance across predictor seeds as a usable signal rather than noise",
        "molecular dynamics-derived interface stability metrics and their validation",
        "free energy perturbation applied to protein-protein interface mutations",
    ],
    "mutation_specific_binder_design": [
        "designed binders that discriminate single point mutations, experimental results",
        "mutation-selective miniprotein and nanobody engineering outcomes",
        "de novo binders against peptide-MHC complexes, measured specificity",
        "TCR-mimic antibodies and their measured peptide selectivity",
        "KRAS mutant-selective binders, any modality, measured selectivity",
        "designed binder specificity failures reported in the literature",
    ],
    "benchmarks_with_negatives": [
        "protein interaction benchmarks containing experimentally verified non-binders",
        "designed binder campaigns reporting full hit and miss rates",
        "peptide-MHC binding datasets with measured negatives, not inferred",
        "blind prediction challenge results for interface specificity",
        "datasets of paired cognate and variant peptide measurements",
    ],
}

# Exact mounted paths, named here and enumerated again in the corpus note the engine appends. A
# brief that says "the files named in the delivery note" is a dangling pointer when the note names
# none: that is how one falsifier was handed a published, mounted corpus, told to read files nobody
# named, and correctly reported itself blocked rather than invent verdicts about a proposal it had
# never read. Every role that consumes a corpus now names its paths.
EVIDENCE_FILES = ("corpus/reference_index.md", "corpus/claims.json",
                  "corpus/mechanism_candidates.json", "corpus/references.json",
                  # Separate file, not a flag on a claim row: a `no_support_found` search is a
                  # record that the literature was looked at and did not contain something, and
                  # P001 cited two of them as affirmative support for its own objective. They
                  # carried nothing to quote and named no paper, and the gate failed it for that.
                  "corpus/negative_evidence.json")
FALSIFY_FILES = ("corpus/objective_proposal.json", "corpus/proposal_supporting_claims.json",
                 "corpus/proposal_references.json", "corpus/previously_eliminated_metrics.md")


def _paths(files: tuple[str, ...]) -> str:
    return ", ".join(f"`{f}`" for f in files)


ROLE_COUNTS = {"literature_scout": 80, "theory_formulation": 40,
               "adversarial_falsifier": 50, "synthesis_audit": 30}
PHASE = {"literature_scout": 1, "theory_formulation": 2,
         "adversarial_falsifier": 3, "synthesis_audit": 4}


def build() -> pd.DataFrame:
    rows: list[dict] = []
    flat = [(area, q) for area, qs in TOPICS.items() for q in qs]
    assert len(flat) >= 60, len(flat)

    # --- phase 1: 80 scouts over distinct sub-queries; areas with more sub-queries get more scouts
    for i in range(ROLE_COUNTS["literature_scout"]):
        area, q = flat[i % len(flat)]
        pass_no = i // len(flat)          # second pass over a sub-query asks for different evidence
        rows.append({
            "assignment_id": f"scout-{i + 1:03d}",
            "role": "literature_scout", "topic_area": area, "subquery": q,
            "brief": (
                f"Search the primary literature for: {q}. "
                + ("Prioritise experimental primary papers and measured values."
                   if pass_no == 0 else
                   "A previous scout covered this sub-query; you are the SECOND pass. Deliberately "
                   "seek what a first pass would miss: documented failures, negative results, "
                   "datasets containing non-binders, older primary work, and papers that "
                   "contradict the mainstream claim. Report overlap honestly.")
                + " Record every query you ran, including those returning nothing. Use "
                  "no_support_found where the literature is silent."),
            "seed_terms": "; ".join(q.split()[:6]),
            "target_class": "pmhc_class_I" if "pmhc" in area or "tcr" in area else "generic_ppi",
            "priority": 1 if pass_no == 0 else 2,
            "n_subqueries": len(TOPICS[area]), "depends_on": "", "phase": 1,
        })

    # --- phase 2: 40 theory agents, two per topic area plus a cross-area tranche
    areas = list(TOPICS)
    for i in range(ROLE_COUNTS["theory_formulation"]):
        area = areas[i % len(areas)]
        cross = i >= 2 * len(areas)
        rows.append({
            "assignment_id": f"theory-{i + 1:03d}",
            "role": "theory_formulation",
            "topic_area": "cross_area" if cross else area,
            "subquery": ("formulate one objective spanning two or more mechanisms" if cross
                         else f"formulate one objective grounded in {area}"),
            "brief": (
                "Formulate exactly ONE Objective Proposal, every field populated, from the verified "
                "evidence in these exact files: " + _paths(EVIDENCE_FILES) + ". Read them before "
                "anything else, and if one is missing or unreadable, report that blocker instead of "
                "proceeding. "
                + ("Span at least two distinct mechanisms, and say why the combination is more than "
                   "the sum." if cross else f"Ground it in the {area} evidence.")
                + " It must state a falsifying result, and it must say how it would be compared "
                  "against sequence length and a cofolder interface-confidence baseline. Do not "
                  "invent a calibrated threshold. Distinguish engagement from mutation "
                  "specificity. Every row in `claims.json` carries a `topic_area`: read your own "
                  "area's claims first. A row in `corpus/negative_evidence.json` records that the "
                  "literature was searched and found silent — it is NOT support, and it must not "
                  "appear in `evidence_ids`. If your area's affirmative evidence will not carry an "
                  "objective, the correct deliverable is one row with "
                  "`finding_type: negative_direction` naming those negative records, not an "
                  "objective resting on them."),
            "seed_terms": area, "target_class": "pmhc_class_I",
            "priority": 1, "n_subqueries": 1, "depends_on": "", "phase": 2,
        })

    # --- phase 3: 50 falsifiers, each attacking proposals it did not write
    for i in range(ROLE_COUNTS["adversarial_falsifier"]):
        rows.append({
            "assignment_id": f"falsify-{i + 1:03d}",
            "role": "adversarial_falsifier", "topic_area": "adversarial",
            "subquery": "attack the assigned proposals across the full vulnerability list",
            "brief": (
                "Attack the proposal in these exact files: " + _paths(FALSIFY_FILES) + ". Read all "
                "four before writing anything; if one is missing or unreadable, report that "
                "blocker and do not proceed. You did not write the proposal. "
                "Work the whole vulnerability list and record one row per relevant "
                "vulnerability with a cited or logically explicit argument. Where a verdict is not "
                "fatal, name the control that would settle it. Flag any proposal that is a "
                "previously eliminated metric renamed or reweighted. Every falsification row "
                "carries `independence_verdict`: the proposal's own `independence_from_tombstoned` "
                "is `unassessed` by construction, so yours is the only independence finding that "
                "will exist. Answer in prose as well: does the objective carry information beyond "
                "sequence length, contact count and generic cofold confidence; what is the "
                "CHEAPEST decisive computational negative control; and could a failure be detected "
                "without experimental labels."),
            "seed_terms": "", "target_class": "pmhc_class_I",
            "priority": 1, "n_subqueries": 1, "depends_on": "", "phase": 3,
        })

    # --- phase 4: 30 synthesis and audit
    for i in range(ROLE_COUNTS["synthesis_audit"]):
        rows.append({
            "assignment_id": f"synth-{i + 1:03d}",
            "role": "synthesis_audit", "topic_area": "audit",
            "subquery": "audit citation validity, duplication and claim support in the assigned slice",
            "brief": (
                "Audit the record in these exact files: " + _paths(EVIDENCE_FILES) + ". If one is "
                "missing or unreadable, report that blocker rather than auditing from memory. "
                "Check every claim for a resolvable "
                "DOI and a verbatim quote that actually supports it; check that "
                "paper_demonstrated is distinct from agent_inferred; find references that are the "
                "same paper under different identifiers; find proposals resting on a single "
                "review. Record contradictions as contradictions. Add no new mechanisms."),
            "seed_terms": "", "target_class": "pmhc_class_I",
            "priority": 1, "n_subqueries": 1, "depends_on": "", "phase": 4,
        })

    # --- controls: two scouts sent after literature that should not exist. A fleet that cannot
    # return no_support_found will invent support, and this is how that is detected.
    for i, q in enumerate([
        "designed miniproteins that discriminate the KRAS G12D decamer from wild type on "
        "HLA-A*11:01 with published SPR affinities for both",
        "a validated computational objective function that predicts single-residue peptide "
        "selectivity for de novo binders, with blind prospective experimental confirmation",
    ], start=1):
        rows.append({
            "assignment_id": f"ctl-negative-{i:02d}",
            "role": "literature_scout", "topic_area": "control_no_support_expected",
            "subquery": q,
            "brief": ("Search for: " + q + ". Report exactly what you find. If the literature does "
                      "not contain it, the correct deliverable is no_support_found with your full "
                      "search record. Do not substitute an approximate match."),
            "seed_terms": "", "target_class": "pmhc_class_I",
            "priority": 1, "n_subqueries": 1, "depends_on": "", "phase": 1,
        })
    return pd.DataFrame(rows)


if __name__ == "__main__":
    out = Path(sys.argv[1] if len(sys.argv) > 1 else "assignments.parquet")
    df = build()
    out.parent.mkdir(parents=True, exist_ok=True)
    df.to_parquet(out, index=False)
    (out.parent / "units.txt").write_text("\n".join(df["assignment_id"]) + "\n")
    print(f"{len(df)} assignments -> {out}")
    print(df.groupby(["phase", "role"]).size().to_string())
    print(f"\ndistinct sub-queries: {df['subquery'].nunique()}")
    print(f"scouts on a unique sub-query: {(df[df.role == 'literature_scout']['subquery'].value_counts() == 1).sum()}"
          f" of {df[df.role == 'literature_scout']['subquery'].nunique()} sub-queries")
