# Decisions behind the atlas

| Question | Decision | Record |
|---|---|---|
| Could the agent name a familiar gene and reproduce a familiar conclusion? | Keep the response data and grading rule, shuffle the labels, and score primary findings separately. Compare 525 true-label findings, 489 within-screen findings and 480 outside-screen findings. | [Shuffle arms](shuffle.json) |
| Which published findings enter the comparison? | Use the 55 direct findings within the 71-item reference calibration. Count partial recovery separately from a match or refinement. | [Calibration summary](reference-recovery.json) |
| Could the query corpus reveal a held-out answer? | Remove cell counts before a depletion-ranking task. Median recall at 50 was 0.24 with the redacted corpus and 0.26 with the unredacted corpus. | [Visibility and redaction record](blindness.md) |
| What did citation verification establish? | Count records that resolve among references with identifiers, and count metadata matches among all references. In the largest tranche these denominators were 12,431 and 12,719. | [Tranche summary](citation-check.json) and [verification code](../engine/app/verify/citations.py) |
| Which spending comparisons are matched? | Give the single agent the main wave's $391.89 allowance. Compare adaptive and fixed follow-up at marginal spends of $15.62 and $14.90. Record what each arm actually used. | [Cost ledger](costs.json) |
