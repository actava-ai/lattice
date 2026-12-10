### Task

Earlier per-perturbation analyses of a whole-brain in vivo Perturb-seq screen (mouse; CRISPR loss of function
at P16; snRNA-seq at P37–44; about 2,046 perturbed genes across about 23 neuronal cell-type classes), and
claims synthesized across them, produced the candidate results in `{{items_path}}` (JSON Lines). Each item is
a Finding or a Claim with its so-what grade, its literature-adjudication flag where one exists, its
verification status, and the open question that made it a seed.

You are planning **one bounded follow-up analysis** per seed, to be run by a fresh agent that analyses one
perturbation (the follow-up unit) with the full data file `{{atlas_path}}` and the same frozen corpus you can
read. The follow-up must be answerable from the data alone in one sitting, for example:

- a targeted comparison (this perturbation against named comparator perturbations on named genes or
  programmes, in named cell types);
- a sub-context analysis (does the effect hold, flip or vanish across specific cell types or classes);
- a newly relevant comparator set (perturbations of the same complex, pathway or ligand–receptor pair that the
  earlier analysis did not examine);
- a robustness check of the load-bearing numbers (effect size, consistency across related cell types,
  on-target engagement).

Use the corpus (`python .claude/skills/corpus/corpus.py --help`) and the data to check that the follow-up is
not already answered and that the needed perturbations, genes and cell types exist. Then, for each seed,
either propose a follow-up or skip it (already answered, not answerable from this data, or not worth the
cost). Score each proposal from 1 (low) to 5 (high):

- `information_gain`: how much the answer would change confidence in the seed, either way;
- `evidence_gap`: how thin the current evidence is (one cell type, one perturbation, a borderline statistic);
- `novelty`: how far a confirmed answer would go beyond what the literature already states;
- `impact`: how much it would matter to a neuroscientist if confirmed;
- `cost`: expected analysis effort (5 = cheap and quick).

Do not run the follow-up yourself beyond the feasibility checks, and do not invent statistics.

### Output

Write `answer.jsonl` with exactly one JSON object per line, one per input `item_id`, in input order:

```json
{"item_id": "…", "action": "follow_up", "unit_id": "Grin2a",
 "brief": "Compare Grin2a with Grin2b and Gria2 on activity-regulated genes (Fos, Npas4, Bdnf) in L2/3 IT and L4/5 IT; report whether the Grin2a-specific loss of Npas4 holds against both comparators.",
 "rationale": "…", "information_gain": 4, "evidence_gap": 3, "novelty": 3, "impact": 4, "cost": 4}
```

`unit_id` must be one perturbed gene of the screen (the follow-up unit; comparators go in the brief). `brief`
is the follow-up question as the fresh agent will read it: self-contained, naming the perturbations, genes
and cell types, at most 600 characters. For a skipped seed write `"action": "skip"` with a `rationale` and
`null` for the other fields. Also write `trace.md` with brief notes per seed.
