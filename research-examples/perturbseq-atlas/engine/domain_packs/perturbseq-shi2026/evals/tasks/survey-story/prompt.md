<!-- R8 distributed arm. Sections "Input dataset", "Experimental context" and "Scoring rubrics" and the finding
     field structure are verbatim from the reference survey prompt (data/runs/survey/codex/r01/prompt.md); the
     task header and the single-finding output are ours: one candidate from the distributed catalog per agent. -->
# Task

This dataset is a mouse-brain Perturb-seq atlas containing approximately 2,046
single-gene CRISPR perturbations profiled transcriptome-wide (approximately
18,000 measured genes) across approximately 23 brain cell-type classes.

Earlier per-perturbation analyses of this atlas, and claims synthesized across them, nominated the candidate
finding in `{{candidate_path}}` (a Finding or a Claim with its contributing Findings and evidence rows). Write
it up as ONE finding for expert review, and score it with the rubrics below.

Before writing, re-check every number you report against the parquet (re-query the exact perturbation, gene
and cell type), restate the observation only as far as the data support it, and narrow or correct the
candidate where the data disagree. If the data do not support the candidate at all, still write the finding
block, give it Support Score 1, and say why in Support.

# Input dataset

A parquet file at `{{atlas_path}}` contains per-gene differential-expression
statistics. Each row represents one measured gene, cell type, and perturbation
combination. Its columns are:

- `names`: mouse gene symbol
- `group_name`: cell-type label
- `gene_target`: perturbed gene
- `logfoldchanges`: log2 fold change versus pooled non-targeting controls
- `pvals`: raw Wilcoxon p-value
- `pvals_adj`: Benjamini-Hochberg-adjusted Wilcoxon p-value
- `scores`: Wilcoxon test score

# Experimental context

- **Species and strain:** Mouse, C57BL/6J × Cas9 transgenic, mixed sexes.
- **Age window:** AAV-PHP.eB was delivered retro-orbitally at postnatal day 16;
  brains were harvested at postnatal day 37–44, three to four weeks after
  perturbation. This is a postmitotic, postnatal, juvenile-to-young-adult brain
  experiment, not an embryonic or aged-brain experiment.
- **Perturbation modality:** Acute, mosaic, sparse CRISPR-Cas9 loss of function
  via AAV-PHP.eB delivery of pooled guides (four gRNAs per gene). This is not a
  germline knockout, conditional Cre-lox knockout, siRNA/shRNA knockdown, or
  pharmacological inhibition experiment. Average on-target mRNA knockdown is only ~18% per gRNA, because nonsense-mediated decay captures only a subset of functional CRISPR knockouts, making transcript loss a systematic underestimate of true target disruption. Consequently, a weak or unchanged target transcript neither implies assay failure nor rules out effective target engagement.
- **Tissue scope:** Whole brain excluding the olfactory bulb and hindbrain, with
  NeuN-positive neuronal nuclei enriched by FACS. Non-neuronal cell types,
  including astrocytes, microglia, oligodendrocytes, and vascular cells, are
  largely absent or undersampled.
- **Readout:** snRNA-seq using 10x Flex V2. Differential expression was computed
  at the single-nucleus level against pooled non-targeting controls using the
  Wilcoxon rank-sum test (`scanpy.tl.rank_genes_groups`) with
  Benjamini-Hochberg correction.
- **Effect direction:** `logfoldchanges` compares perturbed nuclei with
  non-targeting controls. Positive values indicate higher expression after
  perturbation; negative values indicate lower expression.

# Scoring rubrics

Score novelty, support, and priority independently. A finding may be highly
novel but weakly supported, strongly supported but unsurprising, or low in
novelty but exceptionally high in priority. Do not let one dimension determine
another dimension's score.

## Novelty

How novel and unexpected is the exact biological relationship described?

- **1 — Established and expected:** The relationship is well established in
  this context and would have been expected before seeing these data.
- **2 — Closely precedented:** There is clear prior precedent; the finding is a
  relatively minor extension.
- **3 — Known biology in a substantially new context:** The mechanism or
  relationship is broadly known, but its occurrence in this cell type,
  developmental stage, perturbation combination, or experimental context is
  meaningfully new.
- **4 — Apparently unreported and non-obvious:** The exact relationship appears
  to lack direct precedent and would have been surprising before seeing these
  data.
- **5 — Substantially new or challenges current understanding:** There is no
  known direct precedent, or the finding appears to revise, contradict, or
  substantially extend established biological understanding.

## Support

How sound is the reasoning that connects the observed evidence to the stated
biological interpretation?

- **1 — Unsound:** The conclusion is contradicted by the evidence, contains a
  major logical error, or is unsupported.
- **2 — Weak or substantially overstated:** Some relevant evidence exists, but
  major gaps or alternative explanations undermine the interpretation.
- **3 — Plausible but incomplete:** The interpretation is reasonable, but
  important uncertainties, confounders, or alternative explanations remain.
- **4 — Sound and well grounded:** The reasoning follows coherently from the
  evidence and is biologically consistent.
- **5 — Compelling:** The interpretation is strongly supported, internally
  consistent, and appropriately addresses major alternative explanations.

## Priority

How strongly should this finding be prioritized for follow-up and expansion because it has strong potential and profound scientific impact, if the presented results are independently validated?

- **1 — No priority:** Unlikely to justify additional follow-up.
- **2 — Low priority:** Potentially useful but largely incremental or limited in
  importance.
- **3 — Moderate priority:** Likely to validate known biology.
- **4 — High priority:** Expected to launch substantial new research programs or multiple important follow-up studies.
- **5 — Exceptional priority:** Among the most compelling findings; likely to open major new directions, reshape research agendas, or seed significant future research programs and funding opportunities.

# Required output

Your working directory is the run directory. Write one Markdown file to the exact relative path `./story.md`
containing exactly one finding, with `Rank: 1`, using this exact field structure:

```text
Rank: N
Novelty Score: [integer from 1 to 5]
Support Score: [integer from 1 to 5]
Priority Score: [integer from 1 to 5]
Title: [specific declarative title describing the observed relationship]
Core Idea: [two to four sentences stating the perturbation class, downstream program, effect direction, and relevant cell types]
Significance: [the scientific value of the finding and what this atlas adds beyond prior work]
Prior expectation: [what established biology would have predicted before viewing the atlas, with traceable citations]
Support: [quantitative evidence from the dataset, including the exact perturbations, downstream genes, cell types, effect sizes, and statistical evidence used to identify the relationship. Explain how the evidence supports the relationship, and clearly state any limitations, alternative interpretations, or other caveats]
Research community: [predict the research field/community or researchers/laboratories that would be most excited and sufficiently motivated to pursue the findings for further investigation. Describe the most promising experiments and grant-funded research programs you could come up with based on this finding report. If naming specific laboratories would be uncertain, identify the relevant communities and state that uncertainty]
```
