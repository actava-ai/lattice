"""Write a multi-round weight-space-programming campaign file for lattice.

    python3 make_campaign.py wsp.toml --pool wsp-gpu --network "<model name>" --task "<task>" \
        --kit /lattice/data/wsp/kit.tgz --rank-module wsp_kit.rank --rounds 6 --agents 10

Each round: N agents (g<r>) that claim distinct directions and deliver the model they end with; a rank unit
per model that scores it in one session with the unchanged model and the best model so far (the only score
that decides what is kept); a review (reflect<r>) that keeps two cumulative files, leaderboard.md and
directions.md, and writes the next round's briefs. The last round ends in a report.

Every prompt the agents see is in this file, so a change is made once and every round gets it. Regenerate
the campaign file instead of editing it.

What the kit must provide (stage it with `lattice pool put <pool> kit.tgz <--kit path>`):
  AGENT.md and TOOLS.md at its root (see agent-text.md), and a rank module run as
  `python3 -m <rank-module> <model dir | base> <score.json> --texts <answers.jsonl> --summary <summary.md>`
  that scores one model on the selection set and writes a one-line summary.md.
"""

import argparse
from pathlib import Path


def q(s: str) -> str:
    """A TOML basic string on one line."""
    return '"' + s.replace("\\", "\\\\").replace('"', '\\"') + '"'


class Campaign:
    def __init__(self, a: argparse.Namespace) -> None:
        self.a = a
        self.search = (f"a search that edits {a.network}'s weights by weight-space programming (no gradients) "
                       f"to make it better at {a.task}")
        # Agents on one pod share a home directory: unpack into a clean folder every time.
        self.unpack = (f"Unpack the kit with `rm -rf ~/{a.kit_dir} && mkdir -p ~/{a.kit_dir} && "
                       f"tar -xzf {a.kit} -C ~/{a.kit_dir}`, then read and follow ~/{a.kit_dir}/AGENT.md exactly.")
        self.no_leak = ("Use the answers to see how models succeed and fail (there are many: write scripts); never "
                        "write a selection item's text or answer, or anything that identifies one, into any file.")

    def ranked(self, r: int) -> str:
        others = "the unchanged model (item base)" + ("" if r == 1 else " and the best model so far (item best)")
        return (f"the same held-back selection items for every model, scored in one session together with {others}; "
                f"a rank unit with no score.json had no model to score")

    def agent_goal(self, r: int) -> str:
        a = self.a
        if r == 1:
            return f"Round 1 of {a.rounds}, agent {{i}} of {a.agents}. Start from the unchanged {a.network}. {self.unpack}"
        return (f"Round {r} of {a.rounds}, agent {{i}} of {a.agents}. Read brief {{i}} in "
                f"$LATTICE_RUN_DIR/units/reflect{r - 1}/next.md (directions.md and lessons.md beside it say what "
                f"earlier rounds found) and work on that direction, starting from the parent it names. Adapt the "
                f"direction if you find a better version of it. {self.unpack} \"The model you started from\" is "
                f"your parent.")

    def rank_cmd(self, r: int) -> str:
        a = self.a
        best = ("" if r == 1 else
                f'best) M=$(cat "$LATTICE_RUN_DIR/units/reflect{r - 1}/best.txt" 2>/dev/null || echo none); '
                f'[ "$M" = base ] && {{ echo "the best so far is the base, scored as item base" '
                f'> "$LATTICE_UNIT_DIR/summary.md"; exit 0; }} ;; ')
        out = '"$LATTICE_UNIT_DIR"'
        # PYTHONNOUSERSITE: score with the image's packages, whatever an agent installed with pip --user here.
        return (f"mkdir -p /tmp/wsp && tar -xzf {a.kit} -C /tmp/wsp && cd /tmp/wsp && M={{item}}; "
                f"case \"$M\" in base) ;; {best}*) M=\"$LATTICE_RUN_DIR/units/$M/model\" ;; esac; "
                f"[ \"$M\" = base ] || [ -d \"$M\" ] || {{ echo \"no model for {{item}}\" > {out}/summary.md; exit 0; }}; "
                f"PYTHONNOUSERSITE=1 timeout {a.rank_timeout} python3 -m {a.rank_module} \"$M\" {out}/score.json "
                f"--texts {out}/answers.jsonl --summary {out}/summary.md")

    def reflect_goal(self, r: int) -> str:
        a = self.a
        prev = (f"the previous review's leaderboard.md and directions.md ($LATTICE_RUN_DIR/units/reflect{r - 1}/); "
                if r > 1 else "")
        refs = (f"{a.references} lists known ways to edit a model without gradients, a starting point you may go "
                f"beyond: propose directions it does not list. " if a.references else "")
        return (
            f"You review round {r} of {a.rounds} of {self.search}. Each g{r} agent worked on one direction it claimed "
            f"on the board. Read {prev}every g{r} unit's notes.md and summary.md; the campaign's findings "
            f"(`lattice pod board`; `lattice pod gather \"$LATTICE_RUN_DIR/units/g{r}-*/notes.md\"` reads many files "
            f"fast); and each rank{r} unit's score.json and answers.jsonl: {self.ranked(r)}. {self.no_leak} "
            f"Write into $LATTICE_UNIT_DIR: "
            f"- leaderboard.md: {'the previous leaderboard updated with' if r > 1 else 'a leaderboard of'} this "
            f"round's models: selection score, finish rate, mean length, the agent's own measurements, lineage "
            f"(parent and change, and its inference settings if it has its own), and whether its difference from "
            f"the base and from the best so far is larger than the noise (compare item by item within this round's "
            f"session; say how you judged it); "
            f"- best.txt: one line, the best model so far as a path ($LATTICE_RUN_DIR/units/<unit>/model) or `base`; "
            f"- directions.md: {'the previous registry updated' if r > 1 else 'a registry of directions'}: every "
            f"direction tried so far, who tried it, what happened, the evidence, and its status (open, promising, "
            f"exhausted, failed); "
            f"- lessons.md: what this round added; "
            f"- next.md: exactly {a.agents} briefs for round {r + 1}, one per agent, numbered 001 to "
            f"{a.agents:03d} as the agents are, each with its parent (`base`, or a model path from leaderboard.md "
            f"that beat the base on selection), a direction, and why. At least {a.explore} go to directions no "
            f"agent has tried yet. {refs}You may give several briefs to one promising direction or well-evidenced "
            f"finding about where the model does something, each with a different way to use it; say why in "
            f"directions.md. Give no brief to an exhausted direction without a new reason. Every brief must keep "
            f"to ~/{a.kit_dir}/AGENT.md's rules (unpack the kit to read it).")

    def report_goal(self) -> str:
        a, n = self.a, self.a.rounds
        return (
            f"You write the report of {n} rounds of {self.search} ({a.agents} agents a round, one direction each). "
            f"Read the last review ($LATTICE_RUN_DIR/units/reflect{n - 1}/: leaderboard.md, directions.md, "
            f"lessons.md) and the earlier reviews' lessons.md; every g{n} unit's notes.md; the campaign's findings "
            f"(`lattice pod board --all`); and each rank{n} unit's score.json and answers.jsonl: {self.ranked(n)}. "
            f"{self.no_leak} Write into $LATTICE_UNIT_DIR best.txt (as the reviews do) and report.md: the best "
            f"models of all rounds on selection next to the base, with their lineage and whether each gain is "
            f"larger than the noise; the directions that worked, the ones that failed and why; which tools agents "
            f"used; whether claims kept agents on different directions; how the search went (agents that "
            f"finished, delivered a model, whose model beat its parent on selection; time and spend); and what "
            f"the next run should change. Its first line is the result in one line.")

    def toml(self) -> str:
        a = self.a
        out = [f"""# Weight-space programming on {a.network}: {a.rounds} rounds of {a.agents} agents.
# Written by make_campaign.py; change the script, not this file.
[campaign]
pool = {q(a.pool)}
model = {q(a.model)}
local = "off"
pods = {q(str(a.agents))}
retries = "1"
on_fail = "skip"
peers = "headlines"
unit_budget_usd = {q(a.unit_budget)}
budget_usd = {q(a.budget)}
"""]
        for r in range(1, a.rounds + 1):
            items = (["base"] if r == 1 else ["base", "best"]) + [f"g{r}-{i:03d}" for i in range(1, a.agents + 1)]
            needs = "" if r == 1 else f"needs = [{q(f'reflect{r - 1}')}]\n"
            out.append(f"""# ---- round {r}
[unit.g{r}]
count = {q(str(a.agents))}
goal = {q(self.agent_goal(r))}
{needs}
[unit.rank{r}]
items = [{', '.join(q(i) for i in items)}]
cmd = {q(self.rank_cmd(r))}
needs = [{q(f'g{r}')}]
""")
            if r < a.rounds:
                out.append(f"""[unit.reflect{r}]
goal = {q(self.reflect_goal(r))}
needs = [{q(f'rank{r}')}]
""")
        out.append(f"""[unit.report]
goal = {q(self.report_goal())}
needs = [{q(f'rank{a.rounds}')}]
""")
        return "\n".join(out)


def main() -> None:
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument("out")
    ap.add_argument("--pool", required=True, help="a pool with GPU workers, one GPU per unit")
    ap.add_argument("--network", required=True, help="the network's name as agents should read it")
    ap.add_argument("--task", required=True, help="what the network should get better at")
    ap.add_argument("--kit", required=True, help="the kit's .tgz on the pool's volume")
    ap.add_argument("--kit-dir", default="wsp", help="the folder under ~ that agents unpack the kit into")
    ap.add_argument("--rank-module", required=True)
    ap.add_argument("--rank-timeout", default="3600", help="seconds")
    ap.add_argument("--references", default="", help="a reviewers-only file on the volume, if any")
    ap.add_argument("--model", default="opus")
    ap.add_argument("--rounds", type=int, default=4)
    ap.add_argument("--agents", type=int, default=10)
    ap.add_argument("--explore", type=int, default=4, help="briefs a round that must go to untried directions")
    ap.add_argument("--budget", default="1500", help="USD for the whole campaign")
    ap.add_argument("--unit-budget", default="40", help="USD per unit attempt")
    a = ap.parse_args()
    if a.rounds < 1 or a.agents < 1 or not 0 <= a.explore <= a.agents:
        ap.error("need rounds >= 1, agents >= 1 and 0 <= explore <= agents")
    Path(a.out).write_text(Campaign(a).toml())


if __name__ == "__main__":
    main()
