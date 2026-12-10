# Findings

Your own record of what your campaigns found, kept across campaigns. Update it after each review and
after each campaign's report, from `leaderboard.md`, `directions.md` and `report.md`. It starts empty.

It is for you and your reviewers. Search agents never read it: a campaign told the answer reproduces it
and explores less. To give reviewers a head start, copy the parts you want into the reviewers-only
references file (`--references` in make_campaign.py), and leave them out when a campaign should rediscover
them independently.

## Edits that improved a network

One row per edit kept as a checkpoint. Effect on the held-out test where it was run, else on selection,
with its paired standard error.

| Campaign | Network | Edit, in one line | Parent | Effect |
|---|---|---|---|---|

## Families that did not help

One row per family, not per agent, with the best-supported reason it failed.

| Family | Examples | Why, as far as the evidence goes |
|---|---|---|

## About the search

What the campaigns taught about running them: how far claims spread the agents, whether briefs stacked
disjoint fixes, where the noise floor was, when the search plateaued, what the held-out test said about
the selection scores.

## Cost

| Campaign | Agents | Rounds | Wall clock | LLM spend | GPU hours |
|---|---|---|---|---|---|
