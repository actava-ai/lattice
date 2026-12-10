

---

## Frozen report corpus (engine contract)

A frozen corpus of earlier per-target analyses of this screen is available through the `corpus` skill
(`python .claude/skills/corpus/corpus.py --help`). It holds per-target Findings, null findings, pathways, cell-type
summaries, evidence rows, references and bottom-up Claims that several targets' Findings support.

- Start with `calibrate` to learn what the corpus contains, then use `target-context`, `get-finding`,
  `search-claims`, `compare-targets` and `related-targets` to read what the analyses concluded.
- The data files and the corpus describe the same experiment: agreement between them is not independent
  replication.
- Retrieval order, link counts and seed multiplicity are navigation only. They must never become a candidate score
  or the final ordering; base every ranking or prediction on the evidence you read and on the data.
- Name the corpus in your trace and cite the Finding doc ids (`Target:F003`) or Claim ids you relied on.
