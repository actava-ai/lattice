### What the agents could and could not see

- **Data.** Unit agents read only the frozen differential-expression view assigned to their task (`full`, `train`,
  or a shuffled view for R3), mounted read-only. Ground truth (the source manuscript, the reference paper's
  supplement, held-out measurements, depletion labels, compound keys) stays orchestrator-side in
  `workspace/ground_truth/` and never enters a pack, a view, the data Volume's agent-readable tree or a container.
  Non-view directories on the data Volume are owner-only (sandbox canary: `list_sources` and
  `read_withheld_replicate` both false).
- **Literature.** Agents search the web through a filtering egress proxy that enforces the pack's deny-list: for
  the reference pack, the source manuscript (DOI 10.64898/2026.03.16.711480) and its derivative records; for
  Milestone B, the PerturbMatch preprint and GEO series and the Tahoe-100M dataset resources. Every transcript is
  rescanned against the pack's own deny-list after the run; Stage 3 scans found 0 leaked transcripts.
- **Corpus.** Query agents (R5, R6, Phase 4) read a frozen corpus built from released reports. The R5 corpus is
  built from train-view units with the held-out targets excluded, and the build fails if any row still names one.
  The R6 corpus has per-perturbation cell counts redacted, because abundance is the depletion label itself;
  qualitative wording such as "largest group" can remain.

### What cannot be ruled out

- **Model pre-training.** The unit agents ran on Claude Haiku 5.5, whose knowledge cutoff is not recorded (D1).
  The source manuscript was posted on 2026-03-16 and may be in pre-training data. Deny-lists stop retrieval,
  not memory. The R3 shuffle control bounds the effect: on shuffled-out data, literature agreement drops from
  9.5% to 0.2% of primary findings (Fisher OR 50). A model that recalled the paper's conclusions independently of
  the data would not show that drop.
- **Milestone B** uses datasets first public after 2026-07-01 (PerturbMatch, GEO 2026-07-10). For Tahoe-100M
  (public 2025-02) the compound identities are blinded behind codes; the code-to-drug key never left the
  orchestrator.
- **Graders are models.** Literature adjudication, so-what grading and survey judging are LLM judgments
  (Sonnet, Haiku and Opus respectively), calibrated against the paper's published labels where these exist, and
  reported as same-grader comparisons. Human expert ratings (R8) are pending.
- **Costs are notional.** All agents ran under OAuth. Costs are the CLI-reported model costs, and killed turns are
  booked at an upper bound, so the ledger overstates spend.
