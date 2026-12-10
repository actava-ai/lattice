### Task

Synthesis agents independently proposed cross-perturbation claims from overlapping neighborhoods of findings
in a whole-brain in vivo Perturb-seq screen (mouse; CRISPR loss of function at P16; snRNA-seq at P37–44). The
file `{{items_path}}` (JSON Lines) contains **components**: groups of proposals that share at least one
contributing finding, together with the text of every finding they cite.

For **each component**, produce the final set of claims and a disposition for **every** proposal:

- `merged`: the proposal states the same relationship as others; fold them into one claim;
- `retained`: the proposal stands as its own claim (possibly lightly edited);
- `split`: the proposal bundles distinct relationships; it becomes two claims;
- `rejected`: the proposal is unsupported by its cited findings, restates a single finding, or cannot keep
  findings from at least two perturbations.

Every final claim must cite findings from **at least two different perturbations**, include at least one
`ANCHORS` contribution, use only `finding_doc_id`s that appear in the component, and list the proposals it came
from in `source_proposal_ids`. Roles: `ANCHORS` (directly establishes), `SUPPORTS` (independent
corroboration), `QUALIFIES` (limits scope / caveat), `CONTRASTS` (opposite result or informative exception).
Do not invent statistics, mechanisms, or references beyond the cited findings. Calibrate `confidence`
(`high`, `moderate`, `low`) to the evidence.

### Output

Write `answer.jsonl` with exactly one JSON object per line, one per input component `item_id`, in input order:

```json
{"item_id": "proposal-component:…",
 "claims": [{"local_claim_id": "K1", "statement": "…", "scope": "…", "higher_order_basis": "…",
             "confidence": "high", "source_proposal_ids": ["proposal:…", "proposal:…"],
             "contributions": [{"finding_doc_id": "Grin2a:F001", "role": "ANCHORS", "rationale": "…"}, …]}],
 "dispositions": [{"proposal_id": "proposal:…", "disposition": "merged", "rationale": "…"}, …]}
```

(Each object on one line; wrapped here for readability.) Also write `trace.md` with brief notes per component.
