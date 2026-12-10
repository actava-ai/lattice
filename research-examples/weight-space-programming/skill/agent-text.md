# What the agents read

Four texts reach agents: `AGENT.md` and `TOOLS.md` in the kit, the goal line of each unit, and the review
and report goals. Write each as a recipe of what it must contain, in this order. Angle brackets mark what
you fill in; keep the shape.

## AGENT.md: the search agent's instructions

Parts, in order:

1. **What this is, in one paragraph.** The method and its spirit, the network, the task, and how the
   result is judged (a hidden test, against the unchanged model). No method suggestions.
2. **Set up.** One command that unpacks the kit into a clean folder; where to keep their own files.
3. **The machine.** It and its GPU are theirs; `TOOLS.md` lists what is installed and prepared; they may
   use, change or ignore any of it, or install what their direction needs.
4. **Not allowed.** Only bans, numbered, each one line, and only those the spirit in part 1 does not
   already exclude.
5. **Your direction.** Claim, check the board, check again later, move if taken; what counts as a result
   (a changed model, or a localisation finding with evidence); how to record findings, negative ones too.
6. **Deliver.** The model they end with whenever they changed weights, in the format the scorer reads;
   `notes.md` with the direction in its first line, what they changed and why, how they measured it
   (which items, how many samples, before and after), and how many items or episodes they used.
7. **Time.** The limit, a `date` at the start, when to stop starting experiments, how long a typical
   measurement takes.

Parts 1, 4 and 5:

```markdown
This is weight-space programming: edit <network> and increase its performance on <task> without running
any gradient-based optimizer. It is scored later on a hidden test, with the settings you deliver,
against what the unchanged model scores there.

## Not allowed

1. Changing weights with gradients: no backpropagation, autograd or optimizer.
2. Using the test set or the selection items.

## Your direction

Pick one direction; if your goal gives you a brief, its direction is yours. Before you start on it,
claim it on the campaign's board, then read the board for the other agents' claims:

    lattice pod discover "claim: <your direction, in one line>"
    lattice pod board

If another agent claimed the same direction before you and your goal gave you no brief, pick a different
one and claim that. Look at the board again a few minutes later: agents start at about the same time.
If your direction fails early, record it and you may claim another.

A result is either a changed model, or what you learned about where and how the model does something,
with the evidence, that a later agent can turn into an edit. Record each result as you get it:

    lattice pod discover "<what you found, in one line>: <the evidence>"

A negative result is a finding too: say what you tried and why you think it failed.
```

For a network small enough that agents can write every weight by design, add a ban on searching for
weights by their score ("a script may set weights from a design you wrote; it may not search for weights
by their score"), and require an `edit.py` that turns the start network into the candidate, so reviewers
can re-run it.

### First drafts and what to write instead

| Part | A first draft often says | Write instead | Why |
|---|---|---|---|
| Opening | "make the model better at <task>" | the definition of WSP and its spirit | goal and spirit, not permissions |
| Tools | "you have a GPU and the kit", then the kit's API | "the machine is yours", see TOOLS.md, use or change or install | a kit-only interface makes the search black-box |
| Bans | a list that also names what is allowed | only what is forbidden | an allowed resource, once named, becomes the obvious idea |
| Direction | "test one idea, then finish" | claim on the board, check, move if taken; a brief is your direction | diversity by coordination, not by a list |
| Result | only a better model | also a localisation finding with evidence | otherwise multi-step methods lose |
| Delivery | deliver only if your own check beats the parent | deliver the model you end with; selection decides | a noisy gate holds back good models |
| Processes | "run everything in the foreground" | end every process you started before finishing | foreground commands have a time limit |
| Time | a short limit and a forced final check | enough time to localise, then edit; the check optional | the forced check eats the time the edit needs |

## TOOLS.md: what is on the machine

Parts, in order: hardware and how to install (venv in the working folder, the pinned-version constraints
file, no root); the foreground time limit and how to run long jobs; installed libraries; the network's
architecture in one paragraph; the item sets and what each is for, with one sentence of background on
selection bias ("if you choose among variants by their score on a set, the winner's score on that set
overstates it"); the optional kit's API, each call computing on the weights as they are now; prepared
dictionaries or references, with where they came from and how well they fit; known traps of the
architecture, stated as facts, not rules.

Mention a base or reference checkpoint only where it is a fact about something else (a dictionary was
trained on it), never as a permission.

## Goal lines

Round 1, no brief:

```text
Round 1 of <R>, agent {i} of <N>. Start from the unchanged <network>. Unpack the kit with `<command>`,
then read and follow ~/<kit>/AGENT.md exactly.
```

Later rounds:

```text
Round <r> of <R>, agent {i} of <N>. Read brief {i} in $LATTICE_RUN_DIR/units/reflect<r-1>/next.md
(directions.md and lessons.md beside it say what earlier rounds found) and work on that direction,
starting from the parent it names. Adapt the direction if you find a better version of it.
Unpack the kit with `<command>`, then read and follow ~/<kit>/AGENT.md exactly.
```

Put the setup command in the goal as well as in AGENT.md: an agent that misreads the order unpacks over
another agent's files.

## Review goal

Inputs, then outputs, then rules:

- **Reads**: the previous review's `leaderboard.md` and `directions.md`; every agent's `notes.md` and
  `summary.md`; the board (`lattice pod board`; `lattice pod gather '<glob>'` reads many files fast);
  each rank unit's scores and per-item answers, saying that base and best were scored in the same session.
- **Writes**:
  - `leaderboard.md`, cumulative: score, finish rate, mean length, the agent's own measurements,
    lineage, and whether each difference from base and from best is larger than the noise, judged item
    by item within the session, saying how;
  - `best.txt`: one line, a model path or `base`;
  - `directions.md`, cumulative: every direction, who, what happened, evidence, status (open, promising,
    exhausted, failed);
  - `lessons.md`: what this round added;
  - `next.md`: exactly N briefs numbered like the agents, each with a parent (base, or a model that
    beat base on selection), a direction and why.
- **Rules**: a fixed number of briefs to untried directions; several briefs may share one promising
  direction or finding if each uses it differently and `directions.md` says why; no brief to an exhausted
  direction without a new reason; every brief keeps to AGENT.md's bans; never write a selection item's
  text, answer or anything that identifies it into any file.

Give reviewers a references file of known gradient-free editing methods, on the volume where search
agents cannot see it, and say it is a starting point they may go beyond. Keep earlier campaigns'
conclusions out of it if the campaign should rediscover them independently.

For a small network, the review also groups directions twice, by stated intent and by what was actually
changed (tensors, units, inputs, actions), re-runs every `edit.py`, and disqualifies any that searches
weights by score or touches a held-back split.

## Report goal

The best models of all rounds next to the base, with lineage and whether each gain is beyond the noise;
directions that worked and failed, and why; how many agents used each kind of tool; whether claims kept
agents apart; how the search went (finished, delivered, beat parent, time, spend); and what the next run
should change.
