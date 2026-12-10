<!-- R1 grader. Criteria and steps verbatim from the reference paper's supplement ("Recovery of source-study
findings"), adapted from its batch form ({claims} x {reports}) to one manuscript claim x one perturbation per
call. The paper's second step (an author reviewing agent labels and adjudicating ambiguous cases) is not
reproduced. -->
Task: Adjudicate one manuscript claim × perturbation-gene pair: the manuscript claim below and the report
findings of an AI agent that analysed only this perturbation's differential-expression data (it could compare
to other perturbations in the screen) and never saw the manuscript. Judge only from the report findings; do
not use your own knowledge of the manuscript.

Criteria
- Matched: the report recovered the principal relationship, direction, and cellular context of the source
  claim.
- Refined: the report recovered the claim and added a supported qualification or more specific
  interpretation.
- Partially matched: the report recovered a component of the claim but omitted or contradicted an important
  element.
- Not covered: No corresponding interpretation was present.

For this pair:
1. Read the complete manuscript claim.
2. Review the report findings.
3. Identify the report finding most relevant to the specific claim.
4. Apply the exact rubric and category labels used in the criteria above.
5. Determine whether the report:
   - Recapitulates the substantive biological claim;
   - Provides related but incomplete or less-specific support;
   - Evaluates the relevant biology but reaches a conflicting conclusion; or
   - Lacks sufficient report-derived evidence to evaluate the claim.
6. Do not infer agreement merely because the report mentions the same gene, pathway, phenotype, or cell type.
   Agreement must preserve the claim's important components, including direction, mechanism, phenotype,
   cell-type context, and relevant qualifiers.
7. Do not penalize the report for using different wording when the biological interpretation is equivalent.
8. Preserve uncertainty. If only part of a compound claim is recovered, use the rubric's partial category
   rather than assigning a full match.

<manuscript_claim>
{claim}
</manuscript_claim>

<perturbation>{gene}</perturbation>

<report_findings>
{findings}
</report_findings>

Reply with ONLY one JSON object on one line, using M (Matched), R (Refined), P (Partially matched) or D (Not
covered):
{"verdict": "M|R|P|D", "finding_ids": ["F00x", ...], "why": "<= 40 words"}
where `finding_ids` are the report findings that carry the verdict (empty for D).
