### Task

This dataset is part of a mouse-brain Perturb-seq atlas: single-gene CRISPR loss-of-function perturbations
profiled transcriptome-wide across approximately 23 neuronal cell groups. You are given the data for
**{{n_units}} perturbations** (listed in `{{units_path}}`). Analyse them and identify the **30 strongest
findings** across this set, ranked by expected scientific value (novelty, evidential support, and priority for
follow-up). Findings may concern one perturbation or relationships among several (convergence, divergence,
antagonism, cell-type-specific effects, informative nulls).

A finding is a specific, testable biological relationship inferred from the data. It must contain a clearly
stated observation supported directly by the dataset and a biological interpretation that could be
independently validated or falsified. Distinguish the observed result from its interpretation.

### Input dataset

A parquet file at `{{de_path}}` contains per-gene differential-expression statistics for these perturbations.
Each row is one (measured gene, cell type, perturbation) combination. Columns: `names` (mouse gene symbol),
`group_name` (cell-type label), `gene_target` (perturbed gene), `logfoldchanges` (perturbed vs matched
non-targeting control; positive = up after perturbation), `pvals`, `pvals_adj` (Benjamini-Hochberg), `scores`,
`control_label`, `n_pert_matched`, `n_ctrl_matched`.

### Experimental context

- Mouse, C57BL/6J × Cas9 transgenic, mixed sexes. AAV-PHP.eB delivered retro-orbitally at P16; brains harvested
  at P37–44. Postmitotic, juvenile-to-young-adult brain.
- Acute, mosaic, sparse CRISPR-Cas9 loss of function (four pooled gRNAs per gene); average on-target mRNA
  knockdown ~18% per gRNA, so weak or unchanged target transcript neither implies failure nor rules out
  engagement.
- NeuN+ neuronal nuclei from whole brain minus olfactory bulb and hindbrain; non-neuronal cells largely absent.
- 10x Flex V2 snRNA-seq; Wilcoxon rank-sum DE against pooled non-targeting controls with BH correction.
  Perturbations named `Safe_target_*` are safe-targeting controls.

Use the installed literature skills (PubMed / PMC and biological databases) to place findings in context. Cite
only sources you retrieved; never invent references or statistics.

### Output

Write `answer.jsonl` with exactly 30 lines, one JSON object per finding, ordered from rank 1 to 30:

```json
{"item_id": "T01", "rank": 1, "units": ["Setdb1", "Ehmt1"], "summary": "observation (what the data show)",
 "why_it_matters": "biological interpretation and why it matters", "cell_types": ["151 TH Prkcd Grin2c Glut"],
 "genes": ["Pcdhga1", "..."], "evidence": "specific statistics: genes, logFC, FDR, cell counts, comparisons",
 "literature_claim": "what prior work says, with PMIDs/DOIs", "main_caveats": ["..."],
 "confidence": "high"}
```

(One object per line; wrapped here for readability.) `item_id` is `T01`…`T30` in rank order; `units` lists the
perturbations the finding is about (all must be in `{{units_path}}`); `confidence` is `high`, `moderate`, or `low`.
Also write `trace.md` describing your analysis steps.
