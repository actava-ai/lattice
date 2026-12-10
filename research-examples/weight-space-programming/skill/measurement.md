# Measurement

The search can only find effects its scorer can see. Before the first round, run the same model through
the scorer several times: if the spread is as large as the effects you hope for, fix the measurement
first.

## Four item sets, disjoint

| Set | Who reads it | Purpose |
|---|---|---|
| Practice pool | agents | explore, analyse, choose; ship it with the base's answers and a difficulty label per item |
| Check set | agents, optional | fixed items and seeds, the same for every agent, so two agents' checks compare item by item |
| Selection | rank units only; reviewers see answers, never write item text | the only score that decides what is kept |
| Test | one final scoring step | the claim you publish |

Size selection so that the paired standard error of one difference is well below the effect you expect:
for accuracy, that usually means hundreds of items and more than one sample each.

For an environment instead of a problem set, the splits are seed ranges: dev (agents), selection (seeded
chunks of episodes), final (a long run of episodes no one selects on).

## Calibrate before the first agent

1. Run the unchanged model k times (k = 4 is enough) on every candidate item.
2. Label each item by how many of k it solved.
3. Draw check and selection sets mostly from the middle, for example 70 % sometimes solved, 20 % never,
   10 % always (the last to see an edit break nothing).
4. Score the base again with other seeds in the campaign, so items picked for being hard are not compared
   against the answers they were picked by.

Items the base always or never solves cannot move; calibration is how most of selection becomes items
that can.

## Rank units

- A `cmd` unit, no LLM, one GPU per model, `items = ["base", "best", "g<r>-001", ...]`.
- Scores this round's models, the base and the best so far **in the same session**, with per-item seeds.
- Saves per-item answers next to `score.json`: reviewers need them to see how models fail.
- Writes `summary.md` with one line of scores, since a cmd unit has no agent to write one.
- Uses only the image's packages (`PYTHONNOUSERSITE=1`) and a `timeout`.
- If agents may deliver inference settings with a model, the rank unit scores with them, and the test
  step can also re-score with standard settings.

## Statistics

- **Paired differences per item**, same seeds for every model; report the mean difference and its
  standard error.
- **Frozen draws**: a seeded scorer replays one draw. Average more than one base draw, with different
  seeds, before calling a model better than base.
- **Winner's curse**: once a model wins selection, measure its lead again on items nobody chose on.
  Models compared against it on selection will look worse than they are.
- **Resolution**: an agent's own check on a few dozen items cannot see small effects; say so in
  TOOLS.md and let the rank unit decide.
- **Final test**: for sampled outputs, avg@k (mean accuracy over k samples) and pass@k (solved at least
  once), paired against the base per item, with a sign-flip permutation test; count items gained and lost.

## Selectors that do not work

- Teacher-forced likelihood of the model's own samples: rewards any sharpening.
- Accuracy on the set you chose variants on: overstates the winner.
- Score on a few dozen items: inside the noise.

## GPU use

Spending GPU time is the user's call; ask before each run, with GPU count and hours.

1. **Fill each GPU.** Size the sequences per container to the KV cache: cached tokens over the expected
   mean output length.
2. **Load once per container.** Start the inference engine once and feed it several shards, instead of
   one container per shard paying load and graph capture each time.
3. **Fewer, fuller containers**, longest shards first.
4. **The smallest GPU that fits** the weights and the KV cache the batch needs.
5. **Measure it**: running containers over time, KV cache use, GPU-minutes per million generated tokens.
6. **Smoke tests are minutes long** and print results after each step.
