# Report — falsify-004 — adversarial review of P005

## Assignment Summary

Role: `adversarial_falsifier`. Proposal under review: **P005**, a whole-complex multistate negative-design margin. It is Δ_MS = G_off − ḡ_D, where G_off is a Boltzmann softmin over the WT and empty-groove complex scores. It reports E = ḡ_G − ḡ_D and M = ḡ_W − ḡ_D separately.

All four mounted files were opened and read: `objective_proposal.json`, `previously_eliminated_metrics.md`, `proposal_references.json` and `proposal_supporting_claims.json`. No file was absent. I did not re-fetch any paper: I made no network calls and had a small budget. Every literature judgement below rests on the mounted verbatim quotes and is marked **unverified against source**.

Headline findings:
- **Scorer undefined.** The scorer `g_s` is "not yet specified", so Δ_MS is a template, not a computable quantity.
- **Δ_MS collapses to M.** Δ_MS ≤ min(E, M) always. Because E (a whole peptide) is expected to exceed M (one side chain), Δ_MS ≈ M − T·(small term). The "multistate" machinery adds a noise-carrying groove term and an uncalibrated T, and almost no information.
- **Same information source as eliminated metrics.** Depending on `g_s`, E and M re-express `delta_iptm_cognate_minus_empty` and the unmasked paired variant contrast already eliminated. The whole-complex M also carries long-range charge effects of Asp that a remote-mutation control at position 2 would not catch.
- **Seed gate is too weak.** The kill criteria test seed reliability (ICC ≥ 0.5), which is a property of the binder panel, not of selectivity. The campaign's own gate asks effect/drift ≥ 2.0, and every comparable confidence-derived quantity failed it.

## Search Record

No literature search was performed; this role reviews supplied material. Queries run: none; hit count n/a. Re-fetch of cited DOIs: **not attempted**. Computations run: cost arithmetic only (`analysis/cost.py`, output `analysis/cost_out.txt`).

## Verified References

The six references cited by P005 are listed below as supplied in the corpus (DOIs from `proposal_references.json`). I did **not** independently resolve them in this assignment, so they are `access_location: corpus file, DOI unresolved by reviewer`. R046 and R068 are in the corpus but not cited by P005 and were not used.
- [R043] doi:10.1016/j.jmb.2008.09.053
- [R034] doi:10.1016/j.jmb.2006.05.022
- [R094] doi:10.1089/cmb.2015.0188
- [R050] doi:10.1002/jcc.21375
- [R088] doi:10.1093/protein/gzw050
- [R036] doi:10.4049/jimmunol.177.10.6911

Author lists and years are not in the mounted file, so I left them null rather than reconstruct them from memory.

## Paper Claims

Each claim was re-read for direction of use in P005. All quotes are from the mounted corpus. They are **unverified against the source papers**.

- [C113] and [C114] (CaM, R043): redesign of CaM gave ~900-fold specificity, mostly by raising the on-target affinity slightly and lowering the off-target affinity a lot. The direction is consistent with negative design. The scope is a sequence redesign of a fixed, known interface with physics-based energies and SPR. It is not a scorer applied to a cofolded binder–pMHC prediction.
- [C115] (R034, DNase/Im): the same scope as C113.
- [C120] and [C133] (R094, R050): these are capability statements from algorithm papers ("can target…", "can also be used… to suggest"). They show that the tool can do it, not that it works. They are weak support.
- [C122] (R088): the quote says a previous TCR design approach "had poor accuracy when applied to a broader set of TCR interfaces". P005 cites it as a "failure mode without off-state terms". The quote says nothing about off-state terms. It is a documented failure of energy-based scoring on TCR–pMHC, which counts against trusting `g_s`. **Direction mismatch.**
- [C126] (R036): the quote says that higher affinity increased the number of stimulatory peptides. It concerns an affinity–cross-reactivity trade-off. It does not show that a missing off-state term causes the failure. It is also a warning that E-driven (affinity-driven) scores raise cross-reactivity. **Direction mismatch.**

The proposal itself marks `lit_direction: ambiguous`, which is fair. No cited paper tests a Boltzmann softmin of cofolder scores, and none tests single-residue discrimination by miniproteins.

## Mechanism Candidates

[M001] (`negative_direction`, confidence `low`): a Boltzmann softmin over WT and empty-groove complex scores reduces to the WT-versus-mutant score difference M whenever E exceeds M, so the off-state ensemble adds little beyond a paired contrast already eliminated on a TCR release. Evidence: [C122], [C126] (both used in the opposite direction from the quote). Not tested in any molecule class for single-residue specificity; no support found for the softmin on cofolded complexes.

## Objective Proposals

Not applicable to this role. P005 is reviewed as written; I did not restate it.

## Falsification

### Independent Verdict

**REVISE**

P005 is not falsified in a tested scope, because nothing has been run. It is not ready for a computational test either: the scorer is unspecified, the definition has a logical collapse onto M, and the kill criteria are partly unrelated to selectivity.

### Findings by examination

**1. Physical validity (logical defects, from the definition alone).**
- (i) `g_s` is "a named scorer's complex energy… not yet specified". Units, sign convention and extensivity are therefore undefined. The softmin −T ln Σ exp(−g/T) only has meaning if g is an energy in units commensurate with T. If `g_s` is a confidence quantity such as ipTM or PAE, RT = 0.593 is arbitrary.
- (ii) G_off ≤ min(ḡ_W, ḡ_G), so Δ_MS ≤ min(E, M). With the groove term negligible, Δ_MS ≈ M. At equal scores the softmin shifts by −T ln 2 (about 0.41 kcal/mol at the default T), which is an artefact of the number of off-states.
- (iii) A difference of two computed scores is not a ΔΔG. The proposal says so in its caveats and also uses the word "margin". The sign of Δ_MS can be set by T.
- (iv) If `g_s` is an extensive energy, then E and M grow with binder size and contacts. The length baseline therefore cannot be dismissed by design.

**3. Geometric and chemical confound (Asp vs Gly).**
- Gly→Asp adds a side chain and a −1 charge. A whole-complex M picks up Asp electrostatics anywhere on the binder surface. A positively charged binder can score "G12D-selective" without ever touching position 6.
- Loss of Gly flexibility and backbone conformation also changes the peptide pose in the groove, independent of the binder.
- N4 as written moves position 2. In HLA-A*11:01 that is an anchor residue, so the control changes pMHC stability and presentation, not just a remote contact. It is not a charge-matched control.
- The positive control ("a binder contacting only position 6 should give M < 0") has the wrong sign convention against the stated direction. Under M = ḡ_W − ḡ_D, which is G12D-favouring when positive, the expected sign for a G12D-contacting binder should be M > 0. This looks like an internal inconsistency; I flag it as a logical defect needing author clarification.

**4. Seed and ensemble sensitivity.** The campaign's measured two-seed drifts (`pae_binder_mhc` mean abs 0.319, `pae_interaction` 0.317, `pae_binder_peptide` 0.268, `pae_contacts` 0.149, `iptm` 0.0067) are large relative to the effects seen for these quantities. Their effect/drift ratios were 0.28 (iptm) and 0.31 (interface PAE), against a required 2.0. The drift-corrected block had 0.46 (gate) or 0.98 (paired). Averaging K = 5 seeds gives at best a √(5/2) ≈ 1.6-fold noise gain over the two-seed figures, if the seeds are independent, and that is not demonstrated. Falsifying test (a) demands only ICC ≥ 0.5, much lower than the 2.0 effect-to-drift multiple that eliminated the comparable metrics. Test (b) is likewise a reliability test. A high ICC across binders is satisfied by binder-intrinsic quantities such as length and charge, so it says nothing about selectivity. These are logical defects in the kill criteria.

**5. Independence from eliminated metrics.** I do not see a different source of information.
- E = ḡ_G − ḡ_D is the cognate-minus-empty contrast. If `g_s` is a confidence score it is the same as `delta_iptm_cognate_minus_empty` (state: `blocked_label_mismatch`) and `cofolder_confidence_iptm`.
- M compares the variant and cognate arms from the same cofolded complexes. It is the unmasked counterpart of the withdrawn `drift_corrected_peptide_block`, and the proposal itself declares overlap with the masked construction. If pose shifts drive it, it overlaps `predicted_structure_displacement`.
- If `g_s` is an independent physics-based energy re-scoring the cofolded structures, the readout is new but the structural source is the same. The result is then bounded by cofolder pose accuracy, which C122 suggests is poor in this regime. Because `g_s` is unspecified, I judge E to be `resurrects_eliminated` if it is a confidence score, and M to be `overlaps_declared`. The scorer-dependent rows are `cannot_assess`.
- Scope note: the eliminated verdicts come from a TCR release with 2 seeds, so they do not license "impossible" for designed miniproteins.

**2. Literature.** See the Paper Claims section: C122 and C126 are used in the opposite direction from the quote; C120 and C133 are capability claims; C113–C115 are real specificity switches but by redesign with fixed-backbone energies. Unverified against source.

### Information beyond the trivial features

Mostly unproven, and by construction probably small.
- If `g_s` is extensive, Δ_MS is a near-monotone function of length and contacts.
- If `g_s` is a cofolder confidence, Δ_MS is a function of generic confidence.
- A label-free check: compute the partial Spearman of Δ_MS with length, contact count and D-complex ipTM, and the R² of the full regression, on the same 40 binders. Also compare with the same quantity on a composition-shuffled decoy set. If R² is above about 0.8 (an uncalibrated suggestion), Δ_MS carries little beyond the trivial features. The proposal already plans this check, but only as a post hoc test, and the single-length-panel case makes it degenerate.

### Cheapest decisive negative control

The proposal's N2 (15 predictions, $0.83 at the mean, $0.54 at the median) is the cheapest, but it only measures seed noise on one binder. It is necessary but not decisive.

The cheapest control that bears on artefact is a charge-matched remote Gly→Asp substitution at a non-contacted peptide position, for example G9D. A same-chemistry control at an anchor-free, remote position tests whether M is just "binder dislikes extra negative charge".
- Count: 40 binders × 1 new peptide × 5 seeds = **200 predictions**.
- Cost: 200 × $0.05505 = **$11.01** (mean); 200 × $0.03610 = $7.22 (median). I used the mean, 317-prediction campaign figure.
- Wall time: 200 × 43.5 s ≈ 2.4 h serial.
- A reduced version with 2 seeds is 80 predictions, $4.40 at the mean.
- Scorer rescoring cost: **unknown**; the missing number is the per-complex wall time and cost of the unspecified `g_s`.
- The artefact criterion is that M(G9D) matches M(G12D) in rank across binders (for example Spearman > 0.7, uncalibrated). That would mean M is reading charge, not position 6.

### Label-free failure detection

Partly. Seed instability (N2), decoy reproduction (N1), the identical-peptide control (N3), the charge-matched remote control, and the length and confidence regressions are all label-free, and each can kill the objective. But passing all of them does not show that Δ_MS predicts G12D-versus-WT selectivity. Whether the cofolder ranks the true selectivity correctly is invisible without a labelled panel, and none exists in this campaign. So this is the intermediate case: gross failures are visible without labels, but success is unverifiable here.

### Falsification rows

Per-vulnerability verdicts are in the JSONL appendix. Summary:

| vulnerability | verdict |
|---|---|
| `seed_ensemble_variance` | serious |
| `energy_function_bias` | serious (scorer unspecified) |
| `peptide_independent_binding` | serious |
| `mhc_dominant_binding` | serious |
| `wt_counterfactual_ambiguity` | serious |
| `remote_mutation_control` | serious |
| `correlated_features` | serious |
| `target_state_selection_bias` | addressable |
| `tcr_bound_vs_free` | not_applicable |
| `experimental_transferability` | serious |

No vulnerability is individually fatal as written. Taken together, P005 does not survive as written (`survives: no`), but it can survive with controls once the scorer is fixed.

## Caveats

- I could not re-fetch any cited paper, so the literature findings rest on the quotes in the corpus. A full-text reading could change my reading of C122 and C126.
- I never saw the scorer, so all claims about Δ_MS ≈ M assume only that E is larger than M in magnitude. This is an empirical doubt, not a proven defect, and no one has run it.
- The collapse Δ_MS ≤ min(E, M) is a logical defect, established from the definition alone.
- My judgement of independence depends on what `g_s` turns out to be.
- The cost figures are for Boltz-2 on H100 only; CPU relaxation and rescoring cost is unknown.
- The verdict would move to `PASS_TO_COMPUTATIONAL_TEST` if the scorer is named and priced, T is dropped or tied to the scorer's units, the kill criteria are made effect/drift ≥ 2.0 with a charge-matched remote control, and an independence argument against the E and M overlaps is written.
- The verdict would move to `FALSIFIED_IN_TESTED_SCOPE` if the control above reproduces M.

## Structured Appendix

## References JSONL
```jsonl
{"ref_id":"R043","ref_slug":"cam_900fold_specificity","source":"corpus/proposal_references.json","source_type":"crossref","citation":"Computational design of calmodulin mutants with up to 900-fold increase in binding specificity. J Mol Biol","url":"https://doi.org/10.1016/j.jmb.2008.09.053","description":"CaM redesign for CaMKII vs calcineurin peptide specificity","doi":"10.1016/j.jmb.2008.09.053","title":"Computational design of calmodulin mutants with up to 900-fold increase in binding specificity","authors":[],"year":null,"venue":"J Mol Biol","pub_status":"peer_reviewed","access_location":"corpus file only; DOI not resolved by reviewer"}
{"ref_id":"R034","ref_slug":"dnase_im_specificity_switch","source":"corpus/proposal_references.json","source_type":"crossref","citation":"Computational design of a new hydrogen bond network and at least a 300-fold specificity switch at a protein-protein interface. J Mol Biol","url":"https://doi.org/10.1016/j.jmb.2006.05.022","description":"DNase/Im redesign","doi":"10.1016/j.jmb.2006.05.022","title":"Computational design of a new hydrogen bond network and at least a 300-fold specificity switch at a protein-protein interface","authors":[],"year":null,"venue":"J Mol Biol","pub_status":"peer_reviewed","access_location":"corpus file only; DOI not resolved by reviewer"}
{"ref_id":"R094","ref_slug":"comets","source":"corpus/proposal_references.json","source_type":"crossref","citation":"comets. J Comput Biol","url":"https://doi.org/10.1089/cmb.2015.0188","description":"Multistate design algorithm","doi":"10.1089/cmb.2015.0188","title":"comets (Constrained Optimization of Multistate Energies by Tree Search): A Provable and Efficient Protein Design Algorithm to Optimize Binding Affinity and Specificity with Respect to Sequence","authors":[],"year":null,"venue":"J Comput Biol","pub_status":"peer_reviewed","access_location":"corpus file only; DOI not resolved by reviewer"}
{"ref_id":"R050","ref_slug":"faster_multistate","source":"corpus/proposal_references.json","source_type":"crossref","citation":"An efficient algorithm for multistate protein design based on FASTER. J Comput Chem","url":"https://doi.org/10.1002/jcc.21375","description":"Multistate design algorithm","doi":"10.1002/jcc.21375","title":"An efficient algorithm for multistate protein design based on FASTER","authors":[],"year":null,"venue":"J Comput Chem","pub_status":"peer_reviewed","access_location":"corpus file only; DOI not resolved by reviewer"}
{"ref_id":"R088","ref_slug":"tcr_design_framework","source":"corpus/proposal_references.json","source_type":"crossref","citation":"A generalized framework for computational design and mutational scanning of T-cell receptor binding interfaces. Protein Eng Des Sel","url":"https://doi.org/10.1093/protein/gzw050","description":"TCR interface design accuracy","doi":"10.1093/protein/gzw050","title":"A generalized framework for computational design and mutational scanning of T-cell receptor binding interfaces","authors":[],"year":null,"venue":"Protein Eng Des Sel","pub_status":"peer_reviewed","access_location":"corpus file only; DOI not resolved by reviewer"}
{"ref_id":"R036","ref_slug":"high_affinity_tcr_degeneracy","source":"corpus/proposal_references.json","source_type":"crossref","citation":"The study of high-affinity TCRs reveals duality in T cell recognition of antigen. J Immunol","url":"https://doi.org/10.4049/jimmunol.177.10.6911","description":"Affinity vs peptide cross-reactivity","doi":"10.4049/jimmunol.177.10.6911","title":"The study of high-affinity TCRs reveals duality in T cell recognition of antigen: specificity and degeneracy","authors":[],"year":null,"venue":"J Immunol","pub_status":"peer_reviewed","access_location":"corpus file only; DOI not resolved by reviewer"}
```

## Paper Claims JSONL
```jsonl
{"claim_id":"C113","claim_slug":"cam_900fold","cell_type":"CaM-peptide PPI","genes":[],"statistics":"~900-fold, SPR","description":"Designed CaM variant with ~900-fold specificity","ref_id":"R043","paper_demonstrated":"~900-fold specificity increase for CaMKII over calcineurin peptide in designed CaM variant (SPR)","agent_inferred":"Negative design by redesign of a fixed interface is possible; says nothing about scoring cofolded binder-pMHC predictions. Unverified against source.","verbatim_quote":"Our best CaM design exhibited an about 900-fold increase in binding specificity towards the CaMKII peptide, becoming the highest specificity switch achieved in any protein-protein interface through the computational protein design approach.","evidence_type":"experimental","molecule_class":"generic_ppi","validation":"both","sample_size":null,"limitations":"Fixed scaffold redesign; not single-residue peptide discrimination","applies_to_designed_miniproteins":"untested","equations_methodology":null}
{"claim_id":"C114","claim_slug":"cam_offtarget_loss","cell_type":"CaM-peptide PPI","genes":[],"statistics":null,"description":"Most designs: small on-target gain, large off-target loss","ref_id":"R043","paper_demonstrated":"most designed variants: small on-target affinity gain, substantial off-target affinity loss","agent_inferred":"Consistent with negative design but does not isolate an off-state score term. Unverified against source.","verbatim_quote":"Most of our CaM mutants demonstrated small increase in affinity for the CaMKII peptide and substantial decrease in affinity for the CaN peptide compared to that of wild-type CaM.","evidence_type":"experimental","molecule_class":"generic_ppi","validation":"experimental","sample_size":null,"limitations":"As C113","applies_to_designed_miniproteins":"untested","equations_methodology":null}
{"claim_id":"C115","claim_slug":"dnase_im_300fold","cell_type":"colicin DNase / Im protein","genes":[],"statistics":">=300-fold","description":"Redesigned cognate specificity","ref_id":"R034","paper_demonstrated":">=300-fold cognate vs non-cognate specificity for redesigned DNase-immunity protein partners","agent_inferred":"As C113. Unverified against source.","verbatim_quote":"yielded new binding partners that exhibited specificities of at least 300-fold between the cognate and the non-cognate complexes","evidence_type":"experimental","molecule_class":"generic_ppi","validation":"experimental","sample_size":null,"limitations":"As C113","applies_to_designed_miniproteins":"untested","equations_methodology":null}
{"claim_id":"C120","claim_slug":"comets_capability","cell_type":"generic protein design","genes":[],"statistics":"52 problems","description":"comets optimises linear combinations of state energies","ref_id":"R094","paper_demonstrated":"comets optimises linear combinations of state energies subject to linear constraints; 52 problems","agent_inferred":"Capability statement only; not evidence the objective works for cofolded complexes. Unverified against source.","verbatim_quote":"Thus, it can target nearly any combination of affinity (to one or multiple ligands), specificity, and stability (for multiple states if needed).","evidence_type":"computational","molecule_class":"generic_ppi","validation":"computational_only","sample_size":"52 problems","limitations":"Algorithmic claim","applies_to_designed_miniproteins":"untested","equations_methodology":"linear combination of state energies subject to linear constraints"}
{"claim_id":"C133","claim_slug":"faster_negative_design","cell_type":"generic protein design","genes":[],"statistics":null,"description":"MSD with explicit negative design","ref_id":"R050","paper_demonstrated":"MSD with explicit negative design can suggest sequences with altered binding specificity (computational)","agent_inferred":"Capability statement only. Unverified against source.","verbatim_quote":"MSD can also be used with explicit negative design to suggest sequences with altered structural, binding, or catalytic specificity","evidence_type":"computational","molecule_class":"generic_ppi","validation":"computational_only","sample_size":null,"limitations":"Algorithmic claim","applies_to_designed_miniproteins":"untested","equations_methodology":null}
{"claim_id":"C122","claim_slug":"tcr_design_poor_accuracy","cell_type":"TCR-pMHC","genes":[],"statistics":null,"description":"Previous TCR design approach had poor accuracy on broader interfaces","ref_id":"R088","paper_demonstrated":"previously successful TCR design approach had poor accuracy on a broader set of interfaces","agent_inferred":"P005 cites this as a failure mode without off-state terms; the quote says nothing about off-state terms and instead counts against energy-based scorers in this regime. Direction mismatch. Unverified against source.","verbatim_quote":"We found that a previous approach, which successfully optimized the binding of a therapeutic TCR, had poor accuracy when applied to a broader set of TCR interfaces.","evidence_type":"documented_failure","molecule_class":"tcr","validation":"computational_only","sample_size":null,"limitations":"TCR; failure cause not stated in the quote","applies_to_designed_miniproteins":"untested","equations_methodology":null}
{"claim_id":"C126","claim_slug":"affinity_raises_crossreactivity","cell_type":"murine TCR-pMHC II","genes":[],"statistics":null,"description":"Affinity increase raised number of stimulatory peptides","ref_id":"R036","paper_demonstrated":"affinity increase raised number of stimulatory peptides in a single-substitution scan of contact residues","agent_inferred":"Concerns affinity-specificity trade-off, not absence of off-state terms; warns that E-driven scores may raise cross-reactivity. Direction mismatch with P005's use. Unverified against source.","verbatim_quote":"This specificity analysis revealed that the increase in affinity resulted in a dramatic increase in the number of stimulatory peptides.","evidence_type":"experimental","molecule_class":"tcr","validation":"experimental","sample_size":null,"limitations":"Murine class II TCR; not a miniprotein","applies_to_designed_miniproteins":"untested","equations_methodology":null}
```

## Mechanism Candidates JSONL
```jsonl
{"mechanism_id":"M001","finding_type":"negative_direction","summary":"A Boltzmann softmin over WT and empty-groove complex scores reduces to the WT-vs-mutant score difference (M) whenever the peptide-contribution term E exceeds M; the multistate term adds noise and an uncalibrated T.","why_it_matters":"Shows P005 is largely a restatement of a paired variant-vs-cognate contrast already eliminated on a TCR release, so the off-state ensemble adds little.","cell_types":["pmhc_complex"],"genes":["KRAS"],"comparators":"eliminated delta_iptm_cognate_minus_empty and drift_corrected_peptide_block","direction":"negative","confidence":"low","evidence_ids":["C122","C126"],"ref_ids":["R088","R036"],"literature_claim":"Cited quotes C122 and C126 document failure of energy-based TCR design and an affinity-cross-reactivity trade-off; neither supports an off-state term.","lit_direction":"ambiguous","lit_context":["indirect"],"lit_novelty":"known","main_caveats":"Logical collapse is from the definition and assumes E>M in magnitude (empirical). Cited sources not re-fetched.","mechanism":"G_off <= min(g_W, g_G), so Delta_MS <= min(E, M). A whole-peptide groove term exceeds a single-side-chain WT term, so the softmin is dominated by the WT arm and Delta_MS approximates M plus a T-dependent offset.","tested_in_molecule_class":"other","tested_for_single_residue_specificity":"no","why_untested_for_designed_binders":"No scorer is specified, no labelled G12D/WT designed-binder panel exists, and cofolder pose accuracy for single-residue peptide changes is unestablished."}
```

## Objective Proposals JSONL
```jsonl
```

## Falsification JSONL
```jsonl
{"proposal_id":"P005","reviewer_assignment_id":"falsify-004","vulnerability":"seed_ensemble_variance","verdict":"serious","argument":"Kill test (a) needs only ICC>=0.5; the campaign gate requires effect/drift>=2.0 and comparable quantities got 0.28 (iptm), 0.31 (interface PAE), 0.46 (drift-corrected block). Measured two-seed drift of PAE-type inputs is 0.15-0.32 mean abs. ICC across binders is satisfied by binder-intrinsic features and says nothing about selectivity. Logical defect in the criterion; size of Delta_MS noise is an empirical doubt.","evidence_ids":[],"ref_ids":[],"survives":"no","recommended_control":"Replace ICC criterion with effect/drift>=2.0 on N2 (15 predictions, $0.83 mean) plus a per-binder paired seed test.","independence_verdict":"overlaps_declared"}
{"proposal_id":"P005","reviewer_assignment_id":"falsify-004","vulnerability":"energy_function_bias","verdict":"serious","argument":"Scorer g_s is unspecified so units, sign, extensivity and the meaning of T are undefined; softmin of confidence scores at RT is arbitrary and the sign of Delta_MS can flip with T. C122 documents poor accuracy of energy-based TCR design on broader interfaces, the opposite direction from the use made of it.","evidence_ids":["C122"],"ref_ids":["R088"],"survives":"no","recommended_control":"Name and price the scorer; report Delta_MS for several T and report rank stability; drop the softmin and report E and M separately as a robustness check.","independence_verdict":"cannot_assess"}
{"proposal_id":"P005","reviewer_assignment_id":"falsify-004","vulnerability":"peptide_independent_binding","verdict":"serious","argument":"Delta_MS<=min(E,M) so positivity needs M>0, but M is a difference of whole-complex scores. A binder whose score for D beats W through long-range Asp electrostatics, with no contact at position 6, scores well. Empty-groove arm is out-of-distribution for cofolders and a binder docking to the groove edge could sway E.","evidence_ids":[],"ref_ids":[],"survives":"no","recommended_control":"Charge-matched remote Gly->Asp at G9D, 40 binders x 5 seeds = 200 predictions, $11.01 mean / $7.22 median; require M(G12D) to exceed M(G9D) beyond seed noise.","independence_verdict":"overlaps_declared"}
{"proposal_id":"P005","reviewer_assignment_id":"falsify-004","vulnerability":"mhc_dominant_binding","verdict":"serious","argument":"Whole-complex scores are dominated by MHC contacts shared across all three states; the difference may be small relative to drift. E measures peptide presence, not mutation discrimination. No per-residue decomposition separates peptide from MHC contribution.","evidence_ids":[],"ref_ids":[],"survives":"no","recommended_control":"Report the share of binder contacts on MHC vs peptide in each state and require M to be unrelated to MHC-only contact count.","independence_verdict":"overlaps_declared"}
{"proposal_id":"P005","reviewer_assignment_id":"falsify-004","vulnerability":"wt_counterfactual_ambiguity","verdict":"serious","argument":"M is a difference between two independent cofolder predictions with possibly different peptide pose and MHC conformation (Gly vs Asp at position 6), so it conflates pose change with energetics; this is a structural difference, not demonstrated selectivity. Positive-control sign convention (M<0 for a position-6 contacting binder) is inconsistent with M = g_W - g_D being G12D-favouring when positive.","evidence_ids":[],"ref_ids":[],"survives":"no","recommended_control":"N5 pose RMSD per state; fix the sign of the positive control; score W in the D pose and D in the W pose as a fixed-pose counterfactual.","independence_verdict":"resurrects_eliminated"}
{"proposal_id":"P005","reviewer_assignment_id":"falsify-004","vulnerability":"remote_mutation_control","verdict":"serious","argument":"N4 moves position 2, an HLA-A*11:01 anchor residue, which changes pMHC stability and presentation, not just a remote contact; it also does not introduce a charge, so it cannot detect an Asp electrostatic artefact.","evidence_ids":[],"ref_ids":[],"survives":"yes_with_controls","recommended_control":"Add the G9D charge-matched remote control (200 predictions, $11.01 mean) in addition to or instead of position 2.","independence_verdict":"overlaps_declared"}
{"proposal_id":"P005","reviewer_assignment_id":"falsify-004","vulnerability":"correlated_features","verdict":"serious","argument":"If g_s is extensive, Delta_MS is near-monotone in length and contacts; if it is a confidence score, it is a function of generic confidence. The baseline plan is specified, but a single-length panel makes the length test degenerate. Expected Delta_MS information beyond baselines is not established, as the proposal itself says.","evidence_ids":[],"ref_ids":[],"survives":"yes_with_controls","recommended_control":"Label-free: partial Spearman and R^2 of Delta_MS on length, contacts and D-complex ipTM, on the real panel and on N1 shuffled decoys; no extra predictions.","independence_verdict":"resurrects_eliminated"}
{"proposal_id":"P005","reviewer_assignment_id":"falsify-004","vulnerability":"target_state_selection_bias","verdict":"addressable","argument":"Binders are designed against the D state, so ḡ_D is biased upward relative to W and G (selected for it). Part of M is then selection, not selectivity.","evidence_ids":[],"ref_ids":[],"survives":"yes_with_controls","recommended_control":"Include binders designed against the WT complex as a reverse-direction panel and require the sign of M to flip.","independence_verdict":"overlaps_declared"}
{"proposal_id":"P005","reviewer_assignment_id":"falsify-004","vulnerability":"tcr_bound_vs_free","verdict":"not_applicable","argument":"P005 applies to designed miniproteins and no TCR-bound versus free state is used.","evidence_ids":[],"ref_ids":[],"survives":"undecided","recommended_control":null,"independence_verdict":"cannot_assess"}
{"proposal_id":"P005","reviewer_assignment_id":"falsify-004","vulnerability":"experimental_transferability","verdict":"serious","argument":"No labelled panel of designed binders with measured G12D/WT selectivity exists in this campaign; cited experiments (C113-C115) are fixed-scaffold redesigns, and C126 and C122 are TCR data. Nothing cited shows a cofolded-complex score margin predicts selectivity. All thresholds (0.5, 0.7, T) are uncalibrated by the proposal's own statement.","evidence_ids":["C113","C115","C122","C126"],"ref_ids":["R043","R034","R088","R036"],"survives":"no","recommended_control":"Obtain a labelled panel (binders with measured G12D vs WT affinity) before any threshold is treated as meaningful.","independence_verdict":"cannot_assess"}
```
