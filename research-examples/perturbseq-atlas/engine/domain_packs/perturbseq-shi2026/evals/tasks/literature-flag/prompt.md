### Task

You are an independent literature adjudicator. Another agent analysed a perturbation in a Perturb-seq screen
and wrote the findings listed in `{{items_path}}` (JSON Lines, one finding per line). For **each finding**,
decide whether it is admissible as a load-bearing dataset claim and how the published literature relates
to it. You did not write these findings; treat their wording, comparators, and literature claims as
unverified assertions to be checked, not as evidence.

Each finding record has: `item_id`, `gene_target` (the perturbed gene the finding is about),
`finding_type`, `summary`, `consequence`, `literature_claim` (what the original agent says the literature
shows — unverified), `cell_types`, `comparators` (other perturbations it compares against), and
`signal_profile` (cell type → number of FDR < 0.05 genes for the perturbation, as reported).

### Inputs

A parquet file at `{{de_path}}` contains the differential-expression rows for the perturbations relevant to
these findings (the finding's `gene_target` and its named comparators). Each row is one (gene, cell type,
perturbation) combination. Columns:

- `names`: mouse gene symbol
- `group_name`: cell-type label
- `gene_target`: perturbed gene
- `logfoldchanges`: perturbed versus matched control log fold change (positive = up in the perturbation)
- `pvals`, `pvals_adj`: raw and Benjamini-Hochberg-adjusted Wilcoxon p-values
- `scores`, `n_pert_matched`, `n_ctrl_matched`, `control_label`

Use it to check whether each finding's stated response is actually present and informative: read the
FDR-significant genes, their directions and sizes, and the perturbed/control cell counts.

### Dataset and Experimental Context

- Whole-mouse-brain in vivo Perturb-seq screen of approximately 2,046 target perturbations across 23 cell
  groups. Mouse, C57BL/6J × Cas9 transgenic, mixed sexes.
- AAV-PHP.eB delivered retro-orbitally at P16; brains harvested at P37–44. Acute, postmitotic,
  juvenile-to-young-adult perturbation — not embryonic, aged, or germline knockout.
- Acute, mosaic, sparse CRISPR-Cas9 loss of function with four pooled gRNAs per gene; average on-target
  mRNA knockdown approximately 18% per gRNA. A functional indel can leave the target transcript unchanged
  or increased.
- NeuN+ neuronal nuclei from whole brain minus olfactory bulb and hindbrain; non-neuronal populations are
  largely absent.
- 10x Flex V2 snRNA-seq; Scanpy Wilcoxon rank-sum DE with Benjamini-Hochberg correction at the single-nucleus
  level. These are within-dataset transcriptomic results, not independent animal-level replication.

**Engagement rule:** weak, flat, or increased target mRNA does not by itself establish failed editing,
biological inactivity, or a technical null.

### Step 1 — Admissibility (from the data, before searching)

Assign exactly one `admissibility`:

- `load_bearing`: the finding asserts a specific biological response or relationship (a program, readout,
  cell-type difference, or perturbation–perturbation relationship) that the measured data actually support
  with enough signal to be informative.
- `evidence_only`: the finding only restates measurements (counts, gene lists, which cell types responded)
  without a biological relationship whose literature status could be assessed.
- `over_eager`: the finding claims more than the data show — a mechanism, direction, specificity,
  convergence, or comparator relationship that the measured rows do not support or contradict.
- `uninterpretable_or_underpowered`: the response is too weak, sparse, or confounded (very few FDR genes,
  low cell counts, a single incidental gene) to interpret the claim either way.

Judge the finding's **central observation** at the RNA level — the program, restriction, or relationship its
summary asserts — not every word around it:
- Interpretive extrapolation in the consequence (reduced firing, protein-level or circuit effects, therapeutic
  meaning) does not make a finding `over_eager` when the RNA-level observation stands; state the boundary in
  `admissibility_reason` ("the RNA data do not establish …") and keep `load_bearing`.
- A few non-significant or misquoted genes inside an otherwise well-supported program do not make it
  `over_eager`; note them in `admissibility_reason`.
- Use `over_eager` only when the central asserted relationship itself is not supported: a heterogeneous
  handful presented as a coherent program, a convergence or non-phenocopy that rests on weak or unmeasured
  comparators, or a specificity claim without the comparison that would establish it.

Also record `claim_scope`, one of `program_response`, `comparator_relationship`, `expected_program_test`,
`cell_group_relationship`, `mixed`.

### Step 2 — Literature relationship (search before deciding)

For every finding, search the literature for a documented relationship connecting the **perturbed target**
(`gene_target`) to the finding's **central observed response or relationship**. Assign exactly one
`source_relation`:

- `direct_same`: target-specific literature directly documents the same qualitative response or
  relationship with a compatible direction.
- `complete_chain_same`: a complete, explicitly supported mechanistic chain from the target predicts the same
  response and direction.
- `direct_opposite`: target-specific literature directly documents the opposite qualitative effect or
  relationship.
- `complete_chain_opposite`: a complete, explicitly supported chain predicts the opposite effect.
- `specific_incomplete`: literature provides a biologically specific connection between the target and the
  response, but at least one consequential causal, directional, comparator, cell-type, scope, or phenotype
  link is undocumented, conflicting, or unevaluable.
- `no_specific_bridge`: a completed, focused search found no direct or biologically specific partial bridge
  from the target to this response. Literature about the target alone, or about the response alone, is not
  a bridge.
- `not_evaluable`: the finding is too vague to search meaningfully.

Then assign `dataset_informativity` for the literature comparison: `informative` (the measured response can
decisively confirm or contradict the documented expectation), `not_informative` (weak response, low power,
missing measurements, or a weak comparator mean the data cannot resolve it), or `not_applicable` (no
directional expectation to test, e.g. for `no_specific_bridge` or a same-direction match that needs no
contradiction test).

Species, cell type, developmental stage, perturbation modality, and assay differences affect confidence but
are not separate categories, and they do not by themselves downgrade a directionally interpretable
relationship. General pathway, family, disease, or phenotype similarity without a target-specific connection
is insufficient for any `*_same`/`*_opposite` relation. The original agent's `literature_claim` may be wrong,
may cite the right gene for the wrong reason, or may describe a different gene: verify it independently.

#### Support and search requirements

- `direct_*`, `complete_chain_*`, and `specific_incomplete` require at least one supporting source with a
  resolvable PubMed ID, PMCID, or DOI that you actually retrieved and read (abstract or full text).
- `no_specific_bridge` requires a completed, finding-specific search; list the queries in `search_summary`.
  An omitted search, timeout, or workload limit is not evidence of no literature.
- Prefer PubMed, PubMed Central, and authoritative databases (use the installed skills). Do not invent
  references, and do not repeatedly retry blocked, paywalled, or CAPTCHA pages.

### Output

Write two files in the working run directory.

1. `answer.jsonl` — exactly one JSON object per line, one line per input `item_id` (same order, no extras):

```json
{"item_id": "B0001:F006", "admissibility": "load_bearing", "claim_scope": "comparator_relationship",
 "source_relation": "complete_chain_same", "dataset_informativity": "not_applicable",
 "admissibility_reason": "...", "dataset_support_summary": "what the rows show (genes, directions, n cells)",
 "source_supported_edge": "the documented relationship, or empty",
 "missing_or_conflicting_edge": "what is missing or conflicting, or empty",
 "supporting_sources": [{"id": "PMID:29795351", "citation": "Ostapcuk V et al. Nature 2018",
                         "evidence_statement": "what this source shows"}],
 "search_summary": "queries run and what was opened", "confidence": "high"}
```

(Each object must be on a single line in the file; it is wrapped above only for readability.)
`confidence` is `high`, `moderate`, or `low`. `supporting_sources` may be empty only for
`no_specific_bridge` and `not_evaluable`.

2. `trace.md` — a short log of how you checked the data and what you searched for each finding.
