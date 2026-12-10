# Protein design for mutant KRAS

Agents used lattice to design a panel of proteins for the Anthropic × Adaptyv protein design competition. The goal was to recognize the KRAS G12D peptide displayed by HLA-A*11:01 and distinguish it from the normal version. The agents explored alternative backbone shapes and contact regions, designed sequences, and used structure predictions to choose 20 candidates for experimental testing.

**[Read the study (PDF)](paper/report.pdf)**

![4,027 distinct backbones, 200 selected for deeper tests, 59 passed the screen, 20 candidate proteins.](paper/search-figure.png)

## How the search narrowed

| Stage | What the agents did |
|---|---|
| 4,027 distinct backbones | Explored different contact regions, backbone lengths and orientations. Of the initial structures, 2,817 passed a first contact check. They fell into 297 contact patterns. |
| 200 backbones tested in depth | Sampled 144 patterns, including all 107 represented by just one design. Designed eight sequences per backbone and compared their predicted folds with the intended structures. |
| 59 backbones passed | A sequence recovered the designed shape for 114 backbones. For 59, a sequence also cleared the confidence threshold. |
| 20 candidate proteins | Selected a panel spanning 19 contact patterns, with two places reserved for negative controls. Every sequence matched the corresponding chain in its prediction file. |

The archived Track 3 package was ready for upload on 1 November 2026. The screen measured structural self-consistency. Mutant binding and discrimination against normal KRAS still require experimental measurements.

## Study files

- [Report source](paper/report.tex), [overview figure source](analysis/campaign_figure.py), [fold and control figures](analysis/plot_study.py), [stage counts](analysis/search-stages.csv) and [outcomes by region](analysis/screen-by-region.csv).
- [Sequence-level fold scores](analysis/fold-scores.csv) from the pilot, one row per backbone and within-backbone ProteinMPNN rank. The calibration and full pilot overlapped on 20 predictions. The table keeps the first measurement for each pair, following the archived analysis. [Control measurements](analysis/control-scores.csv) come from the separate 13-input calibration run.
- [Backbone shape and panel membership](analysis/backbone-shapes.csv) join to the sequence-level scores by backbone ID. The coral peptide in the report introduction is rendered from the archived target model. To regenerate the included transparent image, pass the archived `g12d_closed.pdb` to [render_target.py](analysis/render_target.py) with NumPy, SciPy and Pillow installed.
- [Campaign guide](https://lattice.actava.ai/docs/examples/kras-protein-design/) and [research story](https://www.actava.ai/news/research-search-brings-superintelligence#kras).

To rebuild the report from the repository root:

```sh
cd research-examples/kras-pmhc/paper
python ../analysis/plot_study.py  # requires matplotlib and numpy
pdflatex report.tex
pdflatex report.tex
```
