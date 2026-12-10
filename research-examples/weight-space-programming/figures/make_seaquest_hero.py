"""Render a real frame of the hand-edited g2r2-002 network playing MinAtar Seaquest.

The image is decorative (a website card hero), but the frame is not a mock-up: it is
one state of an episode the network actually played, under the benchmark's own
protocol (official MinAtar 1.0.15, sticky actions 0.1, actions sampled from
softmax(logits)), with the environment and action RNG both seeded like the
leaderboard's "final" split.

This script imports the environment wrapper, the 6-channel input selector and the
policy loader from the wsp-minatar repository by path ($WSP_MINATAR, default
~/repos/wsp-minatar) and must run in that repository's uv environment, which has
minatar, numpy and matplotlib:

    cd "$WSP_MINATAR"
    uv run python <this repo>/research-examples/weight-space-programming/figures/make_seaquest_hero.py

It plays one episode, picks the busiest mid-game frame (player sub, fish and enemy
subs, divers, bullets, oxygen gauge), and draws the 10x10 grid as rounded squares on
a transparent background, right-aligned in a 4:3 canvas so a card can fade it in from
the left. Pass --frame to pin a different step.
"""

import argparse
import os
import sys
from pathlib import Path

import matplotlib

matplotlib.use("Agg")
import matplotlib.pyplot as plt  # noqa: E402
import numpy as np  # noqa: E402
from matplotlib.patches import FancyBboxPatch  # noqa: E402

WSP_REPO = Path(os.environ.get("WSP_MINATAR", "~/repos/wsp-minatar")).expanduser()
sys.path.insert(0, str(WSP_REPO))

from minatar import Environment  # noqa: E402

from wsp_minatar import policy  # noqa: E402
from wsp_minatar.evaluate import run_episodes  # noqa: E402
from wsp_minatar.games import get_game, unified_selector  # noqa: E402

WEIGHTS = WSP_REPO / "pilot_rescore" / "g2r2-002.npz"
OUT = Path(__file__).resolve().parent / "seaquest-hero.png"
CAP = 10_000

# Canvas: 4:3, the 10x10 grid against the right edge.
WIDTH_PX, HEIGHT_PX, DPI = 2000, 1500, 125
PITCH = HEIGHT_PX / 10.75  # one cell plus its gutter
GAUGE_GAP = 0.25 * PITCH  # sets the gauge row apart from the playfield
INSET = 0.08 * PITCH
RADIUS = 0.2 * (PITCH - 2 * INSET)

ACCENT = "#a82d5c"
GROUND = ("#ece6e3", 0.75)
STYLE = {  # channel -> (colour, alpha)
    "sub_front": (ACCENT, 1.0),
    "sub_back": (ACCENT, 0.72),
    "enemy_sub": ("#242023", 1.0),
    "enemy_fish": ("#7a7277", 1.0),
    "diver": ("#3f8f8a", 1.0),
    "oxygen_guage": (ACCENT, 0.36),
    "diver_guage": ("#3f8f8a", 0.3),
}
BULLETS = {"friendly_bullet": (ACCENT, 1.0), "enemy_bullet": ("#242023", 0.9)}
TRAIL_ALPHA = 0.16
MOVERS = ("enemy_sub", "enemy_fish", "diver")  # the objects that leave a trail cell


def play(params: dict, seed: int, episode: int) -> tuple[list[np.ndarray], float]:
    """Raw 10x10x10 states of episode `episode` of a run seeded like evaluate.run_episodes."""
    game = get_game("seaquest")
    env = Environment(game.name, sticky_action_prob=0.1)
    env.seed(seed)
    rng = np.random.default_rng(seed)
    sel = unified_selector(game).astype(np.float64)
    for ep in range(episode + 1):
        env.reset()
        states, total, t, done = [], 0.0, 0, False
        while not done and t < CAP:
            s = env.state()
            if ep == episode:
                states.append(s.copy())
            x = (s.astype(np.float64) @ sel > 0).reshape(-1).astype(np.float64)
            z = policy.logits(params, x)
            p = np.exp(z - z.max())
            r, done = env.act(int(rng.choice(6, p=p / p.sum())))
            total += r
            t += 1
    return states, total


def busyness(counts: dict[str, int]) -> float:
    enemies = counts["enemy_fish"] + counts["enemy_sub"]
    bullets = counts["friendly_bullet"] + counts["enemy_bullet"]
    return enemies + 2 * min(counts["diver"], 2) + 1.5 * bullets + 0.5 * min(counts["diver_guage"], 3)


def pick_frame(states: list[np.ndarray], channels: dict[str, int]) -> int:
    """The busiest frame in the middle 60% of the episode that shows every kind of object."""
    n = len(states)
    best, best_score = None, -1.0
    for t in range(int(0.2 * n), int(0.8 * n)):
        counts = {name: int(states[t][..., i].sum()) for name, i in channels.items()}
        complete = (
            counts["sub_front"] and counts["enemy_fish"] and counts["enemy_sub"]
            and counts["enemy_fish"] + counts["enemy_sub"] >= 3
            and counts["diver"] and counts["oxygen_guage"]
        )
        score = busyness(counts)
        if complete and score > best_score:
            best, best_score = t, score
    if best is None:
        raise SystemExit("no frame in this episode shows every kind of object; try another --episode")
    return best


def cell_origin(row: int, col: int) -> tuple[float, float]:
    grid_w = 10 * PITCH
    left = WIDTH_PX - grid_w - 0.3 * PITCH
    top = (HEIGHT_PX - 10 * PITCH - GAUGE_GAP) / 2
    return left + col * PITCH, top + row * PITCH + (GAUGE_GAP if row == 9 else 0)


def square(ax, row: int, col: int, colour: str, alpha: float) -> None:
    x, y = cell_origin(row, col)
    size = PITCH - 2 * INSET
    ax.add_patch(FancyBboxPatch(
        (x + INSET, y + INSET), size, size, boxstyle=f"round,pad=0,rounding_size={RADIUS}",
        facecolor=colour, alpha=alpha, edgecolor="none", antialiased=True,
    ))


def bullet(ax, row: int, col: int, colour: str, alpha: float) -> None:
    x, y = cell_origin(row, col)
    w, h = 0.62 * PITCH, 0.11 * PITCH
    ax.add_patch(FancyBboxPatch(
        (x + (PITCH - w) / 2, y + (PITCH - h) / 2), w, h, boxstyle=f"round,pad=0,rounding_size={h / 2}",
        facecolor=colour, alpha=alpha, edgecolor="none", antialiased=True,
    ))


def trail_owner(state: np.ndarray, channels: dict[str, int], row: int, col: int) -> str | None:
    """The mover beside a trail cell, so the trail is drawn as a faint ghost of it."""
    for dc in (-1, 1):
        c = col + dc
        if 0 <= c < 10:
            for name in MOVERS:
                if state[row, c, channels[name]]:
                    return name
    return None


def render(state: np.ndarray, channels: dict[str, int], out: Path) -> None:
    fig = plt.figure(figsize=(WIDTH_PX / DPI, HEIGHT_PX / DPI), dpi=DPI)
    ax = fig.add_axes((0, 0, 1, 1))
    ax.set_xlim(0, WIDTH_PX)
    ax.set_ylim(HEIGHT_PX, 0)
    ax.set_axis_off()
    on = lambda name: zip(*np.nonzero(state[..., channels[name]]))  # noqa: E731

    for row in range(10):
        for col in range(10):
            square(ax, row, col, *GROUND)
    for row, col in on("trail"):
        owner = trail_owner(state, channels, row, col)
        if owner:
            square(ax, row, col, STYLE[owner][0], TRAIL_ALPHA)
    for name in ("oxygen_guage", "diver_guage", "diver", "enemy_fish", "enemy_sub", "sub_back", "sub_front"):
        for row, col in on(name):
            square(ax, row, col, *STYLE[name])
    for name, style in BULLETS.items():
        for row, col in on(name):
            bullet(ax, row, col, *style)

    fig.savefig(out, dpi=DPI, transparent=True)
    plt.close(fig)


def main() -> int:
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("--seed", type=int, default=0, help="environment and action RNG seed (final split: 0)")
    p.add_argument("--episode", type=int, default=0, help="episode index within the seeded run")
    p.add_argument("--frame", type=int, default=None, help="step to draw; default: the busiest mid-game frame")
    p.add_argument("--out", type=Path, default=OUT)
    a = p.parse_args()

    params = policy.load(WEIGHTS)
    channels = get_game("seaquest").channels
    states, score = play(params, a.seed, a.episode)
    # The replay must match the benchmark's own evaluator step for step.
    returns, lengths = run_episodes(params, "seaquest", a.episode + 1, a.seed)
    assert returns[a.episode] == score and lengths[a.episode] == len(states), "replay diverged from evaluate.py"

    frame = a.frame if a.frame is not None else pick_frame(states, channels)
    render(states[frame], channels, a.out)
    counts = {name: int(states[frame][..., i].sum()) for name, i in channels.items()}
    print(f"weights={WEIGHTS} seed={a.seed} episode={a.episode} frame={frame}/{len(states)} score={score:g}")
    print(f"objects at frame: {counts}")
    print(f"wrote {a.out}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
