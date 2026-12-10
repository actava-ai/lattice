# Weight-space programming

Can a team of coding agents improve a neural network by reading and writing its weights directly, without
gradients, optimisers or training? We ran the question as one program of three lattice campaigns in December 2026:
134 Claude agents on Modal (one H100 each for the language model), a shared claim board, a fixed scorer, and review
agents that wrote each round's research briefs.

**[Read the writeup (PDF, 16 pages)](writeup.pdf)**

## Results

| Network | What the agents found | Before | After |
|---|---|---|---|
| MinAtar Seaquest policy, 20,486 parameters | Four hand-wired circuit fixes, stacked across agents | 66.1 score | 136.8 score |
| Qwen3-1.7B, competition math | Four weight edits; all beat the base on AIME 2024-2026 (90 problems, 8 samples each) | 0.407 avg@8, 0.622 pass@8 | 0.486 avg@8 (+7.9 ± 1.9 points), 0.767 pass@8 |

The 134 agents explored about 90 directions. The program cost $259 of LLM time. The writeup also covers what
failed, and what we learned about running research with many agents at once.

## The run, in 81 seconds

[demo.mp4](demo.mp4) replays the third campaign, `wsp2-llm`: one Claude Code session launches six rounds of ten
agents on Modal H100s, watches them claim distinct directions, and ends on the campaign report and the AIME results.
20.5 hours of the campaign are sped up to about a minute.

It is a real `lattice grid` session recorded with asciinema, not a composed screenshot. Before it was rendered:

- the orchestrating Claude's replies were translated from Chinese to English, line for line;
- `fleet` became `lattice` everywhere on screen, since the tool was renamed after the recording;
- private path components were replaced.

The text of every frame used was then checked for private names and paths before it was committed.

## Files

| File | What it is |
|---|---|
| `writeup.pdf` | The writeup |
| `writeup.tex`, `data/` | Its source and the data behind its plots: `latexmk -pdf writeup.tex` |
| `demo.mp4` | The run, 81 s at 1920 by 1036 |
| `skill/` | A Claude Code skill for running a campaign like this one: is the problem a fit, the agent and reviewer text, the data splits and statistics, what went wrong, and a script that writes the campaign file. Copy it to `~/.claude/skills/weight-space-programming/` |
