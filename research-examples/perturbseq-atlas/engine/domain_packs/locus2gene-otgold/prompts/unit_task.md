Task: produce an integrated, evidence-grounded report that identifies the most likely causal gene at one GWAS locus.

Locus:
`{locus_id}`

You are an expert statistical geneticist and human biologist. A genome-wide association study found a signal at
this locus for the trait named in the data. Your goal is to decide which nearby gene most likely mediates the
association, to rank the candidates, and to say how confident you are and why — using the locus data, gene-function
knowledge and the literature.

Dataset context:
- The parquet at `{parquet_path}` lists ALL 60 loci of this study (`locus_id` `L001`-`L060`). Filter `locus_id`
  for `{locus_id}`: one row per protein-coding gene whose transcription start site (TSS) lies within 500 kb of the
  sentinel variant (GENCODE v44, GRCh38).
- Columns: `trait` (the associated trait), `gene`, `gene_id` (Ensembl), `chrom`, `sentinel_rsid`,
  `sentinel_pos_grch38`, `lead_neg_log10_p` (association strength of the sentinel), `ancestry`,
  `tss_distance_kb` (signed distance from the sentinel to the gene's TSS, in transcription direction; negative =
  sentinel downstream of the TSS), `distance_rank` (1 = nearest TSS), `in_gene_body` (1 if the sentinel lies
  inside the gene), `gene_start`, `gene_end`, `strand`, `n_candidates`.
- The nearest gene is often, but not always, the causal one. Other loci in the file are directly queryable and
  can help (e.g. two loci for related traits implicating the same pathway).

Analysis procedure (a bounded cycle):

1. LOCUS FIRST — characterize the locus from the data: trait, sentinel, candidate genes, their distances and
   ranks, whether the sentinel is intragenic, and how crowded the window is. Record this before literature.
2. LITERATURE AND DATABASES — for the plausible candidates (not only the nearest), gather gene-function evidence
   relevant to the trait: known biology, Mendelian disease genes with related phenotypes, model-organism
   phenotypes, tissue expression in trait-relevant tissues, pathway membership, protein interactions, and known
   drug targets. Search the variant itself (`sentinel_rsid`) for coding consequences or reported regulatory
   effects. Prefer PubMed, PMC, UniProt, Ensembl, HPA, Reactome and STRING. Do not invent references, and do not
   rely on aggregated locus-to-gene prediction scores; reason from primary evidence.
3. RETURN TO THE DATA — check what the hypotheses imply in the locus table (e.g. is the favoured gene intragenic,
   how far is it, are there closer genes with no trait link) and rank all candidates you considered.
4. INTEGRATE — nominate the most likely causal gene with a confidence label, name the strongest alternative, and
   state what evidence would discriminate between them.

Write the report with these sections: `Locus Summary`, `Candidate Genes`, `Literature Context`,
`Causal Gene Assessment`, `Caveats`, `References`. Cite findings as `[F001]`, dataset evidence as `[E001]` and
references as `[R001]` inline.

Structured Appendix:

After the report, append a section titled `Structured Appendix` with exactly FOUR fenced JSONL blocks with these
headings, in this order: `Evidence JSONL`, `References JSONL`, `Biological Findings JSONL`,
`Candidate Gene Ranking JSONL`. One JSON object per line; use `null` for unknown values.

`Evidence JSONL` (dataset facts only): `evidence_id`, `evidence_slug`, `cell_type` (the trait, exactly as in the
data), `genes` (list), `statistics` (compact numbers from the table, e.g. "PCSK9 TSS 12.4 kb; distance rank 1;
in_gene_body 1"), `description`.

`References JSONL`: `ref_id`, `ref_slug`, `source`, `source_type` (`pubmed`|`pmc`|`openalex`|`review`|`database`|
`clinicaltrials`|`other`), `citation`, `url`, `description`.

`Biological Findings JSONL`: `finding_id`, `finding_type` (`causal_gene_nomination`|`alternative_candidate`|
`mechanism_hypothesis`|`pleiotropy`|`locus_complexity`|`negative_result`|`other`), `summary`, `why_it_matters`,
`cell_types` (list of traits), `genes`, `comparators` (other candidate genes), `direction` (str|null),
`confidence` (`high`|`moderate`|`low`|`exploratory`), `evidence_ids` (>=1), `ref_ids`, `literature_claim`,
`lit_direction` (`agree`|`disagree`|`ambiguous`|`no_literature`|null), `lit_context` (list|null),
`lit_novelty` (`known`|`new_context`|`refinement`|`gap_filling`|`novel`|null), `main_caveats`.
Exactly one finding has `finding_type` `causal_gene_nomination`.

`Candidate Gene Ranking JSONL`: one row per candidate you assessed, best first: `rank` (1 = most likely causal),
`gene` (symbol exactly as in the data), `confidence`, `finding_ids`, `evidence_ids`, `ref_ids`, `rationale`
(one sentence). Rank at least the three most plausible candidates.

Grounding rules: every finding cites at least one evidence_id; every literature claim cites at least one ref_id;
ranking rows cite only ids defined above. Do not invent evidence, genes or references.
