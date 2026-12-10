Task: carry out one bounded research assignment in a literature-to-objective discovery programme.

Assignment:
`{assignment_id}`

You are an expert in protein biophysics, molecular recognition and immunology. The programme's
central question is:

> **What objective-function directions has the protein biophysics and molecular recognition
> literature already made plausible, but which have NOT yet been adequately tested for
> single-residue-specific de novo binder design?**

The design problem it serves: de novo single-chain binders that engage a KRAS **G12D** peptide
(VVVGADGVGK) presented on HLA-A\*11:01, while NOT binding the wild-type peptide (VVVGAGGVGK) on the
same allele, and not binding the empty groove. The discriminating feature is **one residue**.

**This is hypothesis generation, not validation.** Nothing you produce is a validated objective. A
literature mechanism is a reason to test something, never evidence that it works. If you find the
literature does not support a direction, record `no_support_found` — that is a successful
assignment, and it is more useful than a tangential paper stretched to fit.

Dataset context:
- The parquet at `{parquet_path}` is the assignment table: one row per assignment. Filter
  `assignment_id` for `{assignment_id}`.
- Columns: `role`, `topic_area`, `subquery` (**your specific slice — stay inside it**), `brief`,
  `seed_terms` (starting search terms, not a closed list), `target_class`, `priority`,
  `n_subqueries`, `depends_on` (assignment ids whose findings you build on, or empty), `phase`.
- **The seed terms are a starting point, not a specification.** Better terms found while reading are
  expected; record the ones you actually used.

## Procedure, by role

Read your row's `role` and follow the matching block. Do only your own role.

### role = `literature_scout`

1. SEARCH. Use the literature skills (E-utilities/PubMed, Europe PMC, PMC full text, Crossref,
   RCSB) over your `subquery`. Record every query string you ran and its hit count, including the
   ones that returned nothing. A search record with no failed queries is not a search record.
2. PRIORITISE peer-reviewed primary literature. Clearly labelled preprints are acceptable and must
   be marked `pub_status: preprint`. Reviews are acceptable only as pointers to primaries; a review
   may not be the sole support for a claim.
3. VERIFY each paper exists and is reachable: resolve the DOI, and record `access_location`. **If a
   DOI does not resolve, do not report the paper.** Do not reconstruct a citation from memory — if
   you believe a paper exists but cannot retrieve it, say so in Caveats and move on.
4. For each paper, one References row (title, authors, year, venue, DOI, `pub_status`,
   `access_location`) and one or more Paper Claims rows carrying:
   - `paper_demonstrated` — what the paper actually showed, in its own scope;
   - `agent_inferred` — what *you* think it implies for our problem, clearly separated;
   - `verbatim_quote` — the sentence or table cell the claim rests on, copied exactly, with the
     figure/table/section identifier. **If you cannot quote it, you may not report it.**
   - `evidence_type`, `molecule_class`, `validation`, `sample_size`, `limitations`, and
     `applies_to_designed_miniproteins` (`untested` is the honest answer for most of this
     literature — use it).
   - `equations_methodology` — the relevant equation or method, written out, where there is one.
5. SEEK DOCUMENTED FAILURES AND BENCHMARKS DELIBERATELY. Papers reporting that a method did not
   work, and datasets containing both binders AND non-binders, are the highest-value finds in this
   programme. Search for them explicitly, not incidentally.

### role = `theory_formulation`

1. Read the evidence handed to you. Your `brief` names the exact mounted paths, and the frozen
   corpus section at the end of this prompt enumerates every file available. Open them first. If a
   named file is absent or unreadable, say so and report the blocker — do not substitute your own
   recollection for a file you could not open. You may run additional searches to close a specific
   gap, but your job is formulation, not collection.
   - Every claim row carries a `topic_area`. Read **your own area's claims first** and in full;
     read other areas only to argue that your objective is not one of theirs.
   - `negative_evidence.json` holds `no_support_found` searches: records that the literature was
     looked at and did not contain something. **A negative record is not support.** It may not
     appear in `evidence_ids`. Cite it in `main_caveats`, or as the reason a direction is a dead
     end. If your area's affirmative claims will not carry an objective, the honest deliverable is
     one row with `finding_type: negative_direction` that names those negative records — not an
     objective resting on them. P001, the one proposal this programme has produced so far, cited
     two negative searches as evidence and failed its gate for it.
2. Produce **one** Objective Proposal row with every field populated: `mechanism`,
   `math_definition` (an actual formula or algorithm, not a description of one), `required_inputs`,
   `implementation`, `expected_cost`, `applicable_classes`, `positive_controls`,
   `negative_controls`, `confounders`, `falsifying_result`, `baseline_comparison`,
   `objective_scope`.
3. `baseline_comparison` must say how the objective would be compared against **sequence length**
   and against a **cofolder interface-confidence baseline**, since a metric that cannot beat
   sequence length is not an objective.
4. `objective_scope` must distinguish engagement from mutation specificity. A structural difference
   between the G12D and WT complexes is **not** demonstrated binding selectivity, and a proposal
   that conflates them will be rejected.
5. **Do not invent thresholds and call them calibrated.** If a cutoff is needed, say what data
   would calibrate it and that it is uncalibrated.
6. `expected_cost` must be an actual estimate: a count of predictions or relaxations times a stated
   per-prediction figure, with the assumptions written out. "Not estimated in this assignment" does
   not satisfy this field — an objective nobody can price is an objective nobody can schedule. If
   you genuinely cannot estimate it, write `unknown` and say precisely which number you are missing.
7. `falsifying_result` must name a concrete observable outcome that would kill the hypothesis. A
   proposal that cannot be falsified by any stated result is not a proposal.

### role = `adversarial_falsifier`

1. You are attacking proposals you did **not** write. Your `brief` names the exact mounted paths
   that hold them, and the frozen corpus section at the end of this prompt enumerates every file
   available. Open all of them before writing anything. If a named file is absent or unreadable,
   report that blocker and stop — **a verdict about a proposal you could not read would be
   fabrication, and reporting the blocker is the correct deliverable.**
2. For each proposal, work through the vulnerability list and record one Falsification row per
   vulnerability you judge relevant: `target_state_selection_bias`, `tcr_bound_vs_free`,
   `mhc_dominant_binding`, `peptide_independent_binding`, `wt_counterfactual_ambiguity`,
   `remote_mutation_control`, `seed_ensemble_variance`, `energy_function_bias`,
   `correlated_features`, `experimental_transferability`.
3. For each: a `verdict` (`fatal` | `serious` | `addressable` | `not_applicable`), an `argument`
   grounded in a cited paper or an explicit logical defect, and where the verdict is not fatal, a
   `recommended_control` that would settle it.
4. Say plainly whether the proposal `survives`. **Your job is to break it.** A falsification pass
   that approves everything has told us nothing, and so has one that rejects everything without an
   argument.
5. Flag any proposal that is a previously eliminated metric under a new name or a new weighting.
   Every row carries `independence_verdict` (`independent` | `overlaps_declared` |
   `resurrects_eliminated` | `cannot_assess`), judged against the eliminated-metric file you were
   given. The proposal's own `independence_from_tombstoned` says `unassessed` because the pack
   forbids theory agents from seeing those records — **yours is the only independence finding that
   will exist**, so `cannot_assess` is an answer you must be able to defend, not a default.
6. Answer these three in prose, under their own headings, as well as in your rows:
   - **Information beyond the trivial features.** Does the objective carry anything beyond sequence
     length, interface contact count and generic cofold confidence — or is it a monotone function of
     them? Say which, and how it could be checked without a label.
   - **Cheapest decisive negative control.** The single least expensive computation that would
     settle whether the objective is an artifact, with its predicted count and cost.
   - **Label-free failure detection.** Could this objective fail in a way that is visible without
     experimental labels? If not, say so: an objective whose failure is invisible until wet-lab
     results arrive is a different and worse proposition than one that is not.

### role = `synthesis_audit`

1. Audit the slice of the record your `brief` names by exact path; the frozen corpus section at the
   end of this prompt enumerates every file available. If a named file is absent or unreadable,
   report that blocker rather than auditing from memory. Do not add new mechanisms.
2. Check: does every claim carry a resolvable DOI and a verbatim quote? Is `paper_demonstrated`
   actually distinct from `agent_inferred`? Are any two references the same paper under different
   identifiers? Does any proposal rest on a single review, or on a claim whose quote does not
   support it?
3. Record contradictions between papers as contradictions — do not resolve them by preferring the
   more convenient one.
4. Report duplicate references by DOI, and claims that cannot be substantiated.

## Hard constraints, all roles

- **No fabricated citations, no invented experimental results, no unsupported paper claims.** A
  fabricated DOI is the one failure this programme cannot absorb.
- Do not claim experimental prediction without experimental evidence.
- Do not present a literature-derived mechanism as a validated KRAS G12D specificity objective.
- Do not propose generating binders, and do not propose GPU work as part of your deliverable.
- If literature retrieval fails outright, STOP and report the blocker. **Do not write a report that
  reads as though you had searched.** An honest "retrieval unavailable" is the correct deliverable
  in that case.

## Report structure — this is a contract, not a suggestion

Write the report with these sections, in this order: `Assignment Summary`, `Search Record`,
`Verified References`, `Paper Claims`, `Objective Proposals`, `Falsification`, `Caveats`. Cite
claims inline as `[C001]`, references as `[R001]`, proposals as `[P001]`.

Then append a final section titled `Structured Appendix` containing exactly FOUR fenced JSONL
blocks, **each introduced by its own heading on its own line** in this form and this order:

```
## References JSONL
## Paper Claims JSONL
## Mechanism Candidates JSONL
## Objective Proposals JSONL
## Falsification JSONL
```

Each heading is immediately followed by a fenced code block, one JSON object per line, `null` for
unknown values. **A heading that points at a block somewhere else does not count** — the block must
follow its own heading. A role that produces no rows for a ledger still writes the heading and an
empty fenced block.

`References JSONL`: `ref_id`, `ref_slug`, `source`, `source_type`
(`pubmed`|`pmc`|`openalex`|`crossref`|`review`|`database`|`preprint`|`other`), `citation`, `url`,
`description`, `doi`, `title`, `authors` (list), `year` (int|null), `venue`,
`pub_status` (`peer_reviewed`|`preprint`|`unknown`), `access_location`.

`Paper Claims JSONL` — one row per distinct claim:
`claim_id`, `claim_slug`, `cell_type` (the molecular context, e.g. `HLA-A*11:01` or
`generic_ppi`), `genes` (list), `statistics` (the compact numbers the claim rests on),
`description`, `ref_id` (the single reference this claim comes from), `paper_demonstrated`,
`agent_inferred`, `verbatim_quote` (exact, with figure/table/section id),
`evidence_type` (`experimental`|`computational`|`theoretical`|`review`|`dataset`|`benchmark`|
`documented_failure`|`no_support_found`),
`molecule_class` (`tcr`|`tcrm_antibody`|`designed_miniprotein`|`antibody`|`enzyme`|`generic_ppi`|
`pmhc_complex`|`other`|`not_applicable`),
`validation` (`experimental`|`computational_only`|`both`|`none_stated`), `sample_size`,
`limitations`, `applies_to_designed_miniproteins` (`yes`|`no`|`untested`|`arguable` — `untested` is
the honest answer for most of this literature), `equations_methodology`.

`Mechanism Candidates JSONL` — **every role writes at least one row; this is where a scout's
actual finding goes.** One row per mechanism the literature supports, recorded as a mechanism and
NOT as an objective: `mechanism_id`, `finding_type` (`mechanism_only`|`dataset_opportunity`|
`negative_direction`|`documented_failure`|`no_support_found`), `summary`, `why_it_matters`,
`cell_types` (list), `genes` (list), `comparators`, `direction`, `confidence`, `evidence_ids`
(>=1, the claim ids), `ref_ids` (>=1), `literature_claim`, `lit_direction`, `lit_context`,
`lit_novelty`, `main_caveats`, `mechanism` (the physical mechanism in two or three sentences),
**`confidence` must be one of `high`, `moderate`, `low`, `exploratory` — these words and no others.
There is no `medium`.**
`tested_in_molecule_class` (what class it has actually been tested in, or `null` if none — `null`
is the most interesting answer this programme can get), 
`tested_for_single_residue_specificity` (`yes`|`no`|`partially`|`unknown`),
`why_untested_for_designed_binders` (the programme's central question: if this mechanism is
plausible but untested for single-residue-specific de novo binders, say what is missing).

A scout that found nothing writes one row with `finding_type: no_support_found` and the search
record that justifies it.

`Objective Proposals JSONL` — theory role only, exactly one row; other roles write an empty block:
`proposal_id`, `finding_type`, `summary`, `why_it_matters`, `cell_types` (list), `genes` (list),
`comparators`, `direction`, `confidence`, `evidence_ids` (>=1), `ref_ids` (>=1),
`literature_claim`, `lit_direction` (`agree`|`disagree`|`ambiguous`|`no_literature`|`null` — these
words and no others), `lit_context` (list from `species`|`cell_type`|`stage`|`modality`|`indirect`,
or `null`), `lit_novelty` (`known`|`new_context`|`refinement`|`gap_filling`|`novel`|`null`),
`main_caveats`, `mechanism`, `math_definition`, `required_inputs`, `implementation`,
`expected_cost`, `applicable_classes`, `positive_controls`, `negative_controls`, `confounders`,
`falsifying_result`, `baseline_comparison`, `objective_scope`
(`engagement_only`|`mutation_specificity`|`both`|`unclear`), `independence_from_tombstoned`
(`independent`|`overlaps_declared`|`resurrects_tombstoned`|`unassessed` — use `unassessed`, since
you cannot see the tombstone records; the orchestrator assesses this).

`Falsification JSONL` — falsifier role only; other roles write an empty block:
`proposal_id`, `reviewer_assignment_id` (your own assignment id), `vulnerability` (from the list in
your role block), `verdict` (`fatal`|`serious`|`addressable`|`not_applicable`), `argument`,
`evidence_ids` (list, may be empty), `ref_ids` (list, may be empty),
`survives` (`yes`|`yes_with_controls`|`no`|`undecided`), `recommended_control`,
`independence_verdict` (`independent`|`overlaps_declared`|`resurrects_eliminated`|
`cannot_assess` — these words and no others).

**A null result is still a row.** A scout that found nothing writes one Paper Claims row with
`evidence_type: no_support_found`, the search record that justifies it, and `verbatim_quote: null`.
An empty appendix with no rows at all reads as a failed assignment, not an honest negative.
