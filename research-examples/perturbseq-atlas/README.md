# A reasoning atlas of a genome-scale Perturb-seq screen

On 21 October 2026 OpenAI described a study in which thousands of AI agents each took one gene disruption from a
whole-brain CRISPR screen in mouse (Shi et al. 2026), analysed it, searched the literature, and wrote a report; the
reports were combined into a "reasoning atlas" (Sun et al. 2026). We ran the same study again from scratch with
lattice. A Claude in a lattice grid directed coding agents that built a distributed analysis engine, produced one report
for each of the 2,046 perturbations in the screen, tested the agents with controls, and
wrote the paper.

**[Read the paper (PDF)](paper/discovery1000.pdf)**

## Results

| Question | Result |
|---|---|
| Did every perturbation get a report? | 2,046 of 2,046, with 12,543 findings, 5,070 explicit null findings and 10,270 cross-perturbation claims |
| Do the numbers match the data? | 96.8% of 5,424 numeric statements match the data table |
| Do the citations hold? | In the largest tranche, 12,350 of 12,431 references with identifiers resolved (99.3%). Of all 12,719 rows, 12,320 matched bibliographic metadata (96.9%) |
| Do agents reason from the data or from memory? | Literature agreement falls from 9.5% to 0.2% when perturbation labels are shuffled (P = 8 × 10⁻¹⁴) |
| Do effects replicate on the July 2026 screen? | Genes the agents cite replicate in a withheld replicate as often as their statistics predict (49.2%, against 50.9% for a matched baseline) |
| Does it carry beyond Perturb-seq? | At 60 GWAS loci the agents rank the curated causal gene first 85% of the time, against 63% for the nearest gene |
| What did it cost? | $0.19 a perturbation for the main wave ($391.89), $1,291.65 for the whole study |
| What did not pay? | The blinded top-30 comparison did not establish a quality gain. Actual costs varied across the six arms |

Costs are what Claude Code reports at API prices; the agents ran on Claude subscriptions.

The atlas's best-supported discoveries, each a hypothesis with its evidence chain:

- Loss of *Srebf2* lowers, and loss of *Tsc1* raises, one cholesterol-synthesis module in the same five neuron groups.
- *Rb1* and *E2f4* loss derepress different halves of the cell-cycle program (G1/S and G2/M), almost only in one
  thalamic glutamatergic group.
- *Grin2a* and *Grin2b* loss push an activity-regulated program in opposite directions in layer 2/3 cortical neurons.
- *Ctcf* and *Nipbl* loss repress the protocadherin clusters.

## Against the original

The fixed grader compared 55 direct findings within a calibration set of 71. Figure 3c reports the direct subset.

| | Sun et al. 2026 | This study |
|---|---|---|
| Agents | Thousands, GPT-Rosalind | Claude Haiku 5.5, 2,127 recorded launches across the three main batches, including retries |
| Preprint findings recovered, at least partly | 55 of 55 | 53 of 55 |
| Preprint findings matched or refined | 18 of 55 | 16 of 55 |
| Original's 555 cross-perturbation claims in our claim layer | | 89.2% (9.2% under shuffled labels) |
| Cost | Not given in the announcement | $1,291.65 at API prices |

## How it ran

The engine (`engine/`) is what the lattice agents built. Each perturbation went to one Claude Code agent (Claude
Haiku 5.5) in a single-use Modal Sandbox, as an unprivileged user, whose only network route was a proxy that refused
the screen's preprint. The three main batches produced 2,046 reports, including 100 safe-targeting controls.
The monitor recorded up to 60 active jobs across concurrent campaigns. A validator re-computed every report's statistics and gave a
failing report one repair turn. Across the main wave, the controls, the three further datasets and the evaluations,
the study’s retrospective audit reports 10,272 agent attempts and 158,730 tool calls. A literature adjudicator (Claude Sonnet 5.5) and a
blinded judge (Claude Opus 5.5) graded the results.

Each dataset enters the engine as a domain pack that declares its columns, so the same code ran the Perturb-seq
screen, a CRISPRi screen, 60 blinded drugs from Tahoe-100M and 60 GWAS loci.

## Read or replay the study

| File | What it contains |
|---|---|
| [Paper](paper/discovery1000.pdf), [TeX](paper/discovery1000.tex) and [figures](paper/figures/) | December 2026 edition of the October report, its five figures and their plotting code |
| [Runbook](engine/RUNBOOK.md) and [domain packs](engine/domain_packs/) | The agent engine and dataset-specific contracts |
| [Selected decisions](decisions/README.md) | Control arms, verification denominators and reference calibration |
| [Cost ledger](decisions/costs.json) | $1,259.73 booked plus $31.92 for grading and judging. The six comparison arms reuse earlier waves |

The main mouse-brain screen comes from [PerturbAI](https://huggingface.co/datasets/perturbai/wholebrain_crispr_atlas). The separate held-out replicate test uses [GEO GSE337988](https://www.ncbi.nlm.nih.gov/geo/query/acc.cgi?acc=GSE337988). Its [preparation script](engine/domain_packs/perturbseq-perturbmatch2026/prepare/prepare.py) converts the six published matrices into two replicate tables and a label map.

The atlas archive contains the findings and their evidence chains. The workspace archive contains the inputs for the figures and verification. To replay from local copies of both archives, run these commands from this directory.

```sh
tar -xzf perturbseq-atlas.tar.gz -C engine
tar -xzf perturbseq-workspace.tar.gz -C engine
python3.12 engine/analysis/audit.py engine/workspace
uv run --project engine --with matplotlib python paper/figures/make_figures.py
```

The audit recomputes the displayed rates from the release records. To repeat the experiment with another dataset, use the [domain-pack guide](https://lattice.actava.ai/docs/examples/one-agent-per-perturbation/). Read the [replication account](https://www.actava.ai/news/research-search-brings-superintelligence#perturbseq-atlas) and the [original announcement](https://openai.com/index/scaling-ai-research-for-complex-biological-data/).
