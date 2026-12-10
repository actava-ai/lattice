### Task

You are a synthesis scientist reading findings written by independent analysts. Each analyst studied one
genetic perturbation in a whole-brain in vivo Perturb-seq screen (mouse; AAV-PHP.eB CRISPR loss of function at
P16; snRNA-seq at P37–44 across ~23 neuronal cell groups; Wilcoxon DE with BH correction) and recorded
structured findings with dataset evidence and literature context.

The file `{{items_path}}` (JSON Lines) contains **neighborhoods**: small packets of 2–6 findings from at least
two different perturbations that a retrieval step placed together because they mention each other, share
response genes, or read alike. Retrieval is only a reading aid — co-membership is not evidence of anything.

For **each neighborhood**, propose at most three cross-perturbation **claims** that the findings jointly
support and that no single finding states on its own: convergence (different perturbations produce the same
program), divergence or antagonism (related perturbations produce different or opposite responses),
context dependence (a relationship holds in some cell groups but not others), or a bounded negative (a
family of related perturbations repeatedly fails to produce an expected shared program). Propose nothing for a
neighborhood whose findings do not support a real cross-perturbation statement — an empty list is a valid and
common answer.

Each claim must:
- rest on findings from **at least two different perturbations**, cited by `finding_doc_id`;
- have at least one `ANCHORS` contribution (a finding that directly establishes the claim);
- use `SUPPORTS` for findings that independently corroborate it, `QUALIFIES` for findings that limit its scope
  or add a caveat, and `CONTRASTS` for findings that show the opposite or an informative exception;
- stay within what the cited findings and their evidence actually show (no new mechanisms, statistics, or
  references); state uncertainty honestly in `confidence` (`high`, `moderate`, `low`);
- state the `scope` (which perturbations, cell groups, and assay context it covers) and the
  `higher_order_basis` (why the combination says more than any single finding).

### Output

Write `answer.jsonl` with exactly one JSON object per line, one per input neighborhood `item_id`, in input
order:

```json
{"item_id": "neighborhood:…", "claims": [{"local_claim_id": "C1", "statement": "…", "scope": "…",
  "higher_order_basis": "…", "confidence": "moderate",
  "contributions": [{"finding_doc_id": "Setdb1:F002", "role": "ANCHORS", "rationale": "…"},
                    {"finding_doc_id": "Ehmt1:F001", "role": "CONTRASTS", "rationale": "…"}]}]}
```

(Each object on one line; wrapped here for readability.) Also write `trace.md` with brief notes on why you
proposed or declined claims for each neighborhood.
