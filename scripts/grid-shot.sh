#!/usr/bin/env bash
# Record docs/img/grid.gif, the README hero: lattice grid with a fake Claude on
# the left, and on the right the dashboard: the local agents, then a campaign
# that starts, fills its cells on this machine (⌂) and on Modal, records
# findings and ends on its summary line.
#
# Isolated: its own TMUX_TMPDIR, HOME and LATTICE_HOME,
# so a running lattice is never touched. No tokens: the console and the local
# agents are lattice's fake agent, and the campaign's units are shell lines. The
# campaign does run on Modal (a few cents of sandbox time): it needs Modal
# credentials in ~/.modal.toml and the Linux build (make pool-binary).
# Needs: tmux, python3 with Pillow + fontTools (PY=path/to/python).
set -eu
cd "$(dirname "$0")/.."
ROOT=$PWD
COLS=${SHOT_COLS:-200} ROWS=${SHOT_ROWS:-46} FONT=${SHOT_FONT:-14}
UNITS=${SHOT_UNITS:-300} SLOTS=${SHOT_SLOTS:-24}
# A campaign id of its own each time: the shared volume keeps a campaign's
# folder after it ends, and a reused id would show the last run's findings.
ID=survey-$(date +%H%M)
OUT=${SHOT_OUT:-docs/img} PY=${PY:-python3}
REAL_HOME=$HOME
make build >/dev/null
D=$(mktemp -d)
mkdir -m 700 "$D/tmux" "$D/home"
# A home of its own, so paths read ~/.lattice/... as they do for a user; Modal's
# credentials are linked in, never copied.
ln -s "$REAL_HOME/.modal.toml" "$D/home/.modal.toml"
mkdir -p "$D/home/.lattice/pools"
cp "$REAL_HOME/.lattice/pools/lattice-linux-amd64" "$D/home/.lattice/pools/"
export HOME="$D/home" TMUX_TMPDIR="$D/tmux" LATTICE_HOME="$D/home/.lattice"
unset TMUX LATTICE_ADMIRAL_PROFILE
B=$ROOT/bin/lattice
# The console's "claude" is the fake agent, so the left pane spends nothing.
printf '#!/bin/sh\nexec "%s" claude\n' "$ROOT/bin/fakeagent" > "$D/claude" # named claude, whatever flags follow
chmod +x "$D/claude"
printf '[claude]\ncommand = "%s"\npatterns = "fake"\n' "$D/claude" > "$LATTICE_HOME/tools.toml"
cat > "$D/config.toml" <<'EOF'
[defaults]
max_working = 0

[pools.demo]
cpu = "1"
memory = "2048"
max = "11"
timeout = "1h"
EOF
export LATTICE_CONFIG=$D/config.toml
SOCK=$D/tmux/tmux-$(id -u)
T="tmux -S $SOCK/lattice"
S="tmux -S $SOCK/lattice-test-shot"
# Every tmux call gets 5 s and three tries: a client whose reply got lost
# right after the recording client attached waited forever once (2026-12-01).
tx() {
  local srv=$1 p
  shift
  for _ in 1 2 3; do
    $srv "$@" </dev/null &
    p=$!
    for _ in $(seq 50); do
      if ! kill -0 "$p" 2>/dev/null; then wait "$p"; return; fi
      sleep 0.1
    done
    kill "$p" 2>/dev/null || true
  done
  echo "tmux $* did not answer" >&2
  return 1
}
cleanup() {
  "$B" campaign stop "$ID" >/dev/null 2>&1 || true
  "$B" pool down demo >/dev/null 2>&1 || true
  W=$("$B" watch --stop 2>/dev/null | sed -n 's/.*(pid \([0-9]*\)).*/\1/p')
  if [ -n "${W:-}" ]; then kill "$W" 2>/dev/null || true; fi
  if [ -n "${RUN:-}" ]; then kill "$RUN" 2>/dev/null || true; fi
  $S kill-server 2>/dev/null || true
  $T kill-server 2>/dev/null || true
  rm -rf "$D"
}
trap cleanup EXIT

# The campaign: UNITS shell units of a few seconds to half a minute each,
# some recording a finding, one flagged; six may run here, the rest in up to
# ten worker pods on Modal; a synthesis after them all.
{
  printf '[campaign]\npool = "demo"\nretries = "1"\nlocal = "6"\nslots = "%s"\n\n' "$SLOTS"
  printf '[unit.fit]\ncount = "%s"\n' "$UNITS"
  printf 'cmd = "sleep $((6 + 1{i} %% 23)); echo \\"fit {i}: score 0.$((70 + 1{i} %% 29))\\" > $LATTICE_UNIT_DIR/summary.md; if [ $((1{i} %% 5)) = 0 ]; then lattice pod discover \\"fit {i} beats the baseline by $((1{i} %% 7 + 2)) points\\"; fi; if [ \\"$(expr {i} + 0)\\" = 17 ]; then lattice pod discover --importance high \\"fit {i} contradicts the published value\\"; fi"\n\n'
  printf '[unit.synth]\ncmd = "sleep 4; echo \\"%s fits compared: median score 0.84\\" > $LATTICE_UNIT_DIR/summary.md"\nneeds = ["fit"]\n' "$UNITS"
} > "$D/survey.toml"

# Local agents for the dashboard's first cell.
for n in api-auth web-nav infra-dns docs ci-cache search-idx billing-fix db-migrate e2e-flaky deploy-cfg; do "$B" spawn --fake "$n" /tmp >/dev/null; done
sleep 2
"$B" send --force api-auth '!wait refactor auth middleware' >/dev/null
"$B" send --force web-nav '!work add search endpoint' >/dev/null
"$B" send --force infra-dns '!work bump dependencies' >/dev/null
"$B" send --force docs '!done tidy README' >/dev/null
"$B" send --force ci-cache '!work update deploy config' >/dev/null
"$B" send --force search-idx '!work rebuild the index' >/dev/null
"$B" send --force billing-fix '!wait add tests for board store' >/dev/null
"$B" send --force db-migrate '!work write migration' >/dev/null
"$B" send --force e2e-flaky '!error fix flaky e2e' >/dev/null
"$B" send --force deploy-cfg '!done update deploy config' >/dev/null

"$B" grid --no-attach >/dev/null
$S new-session -d -x "$COLS" -y "$ROWS" -s shot "env TERM=xterm-256color tmux -S $SOCK/lattice attach -t lattice-grid"
sleep 4
CON=$(tx "$T" list-panes -t lattice-grid -F '#{pane_id} #{@lattice_grid_name}' | awk '$2=="claude"{print $1; exit}')
DASH=$(tx "$T" list-panes -t lattice-grid -F '#{pane_id} #{@lattice_grid_name}' | awk '$2=="dashboard"{print $1; exit}')
mkdir -p "$D/frames" "$OUT"
k=0
grab() { # grab N frames, one every SEC seconds
  for _ in $(seq "$1"); do
    k=$((k + 1))
    tx "$S" capture-pane -e -p -t shot > "$D/frames/$(printf %04d $k).ans"
    sleep "$2"
  done
}
tx "$T" send-keys -t "$CON" "!work run a $UNITS-unit survey on Modal, using this machine too" Enter
grab 4 0.5
tx "$T" send-keys -t "$DASH" Enter # open the local agents
grab 5 0.5
tx "$T" send-keys -t "$DASH" Escape
grab 2 0.5
"$B" campaign run "$D/survey.toml" --id "$ID" --admiral grid >"$D/run.log" 2>&1 &
RUN=$!
# The dashboard opens the campaign as it starts; frames until it ends.
for _ in $(seq 240); do
  grab 1 1
  if ! kill -0 "$RUN" 2>/dev/null; then break; fi
done
tx "$T" send-keys -t "$CON" "!done run a $UNITS-unit survey on Modal" Enter
grab 4 0.6
tx "$T" send-keys -t "$DASH" Tab # into the findings
grab 3 0.6
tx "$T" send-keys -t "$DASH" f   # flagged only
grab 4 0.6
echo "captured $k frames; the campaign's last lines:"
grep -v '^[0-9][0-9]:' "$D/run.log" | tail -5
# A frozen capture (an attached client that stopped redrawing) would make a
# still picture of a GIF: stop instead.
distinct=$(for f in "$D"/frames/*.ans; do cksum < "$f"; done | sort -u | wc -l | tr -d ' ')
echo "distinct frames: $distinct"
if [ "$distinct" -lt 10 ]; then echo "the capture froze: only $distinct distinct frames" >&2; exit 1; fi

"$PY" scripts/ansi2png.py --frames "$FONT" "$COLS" "$ROWS" "$D"/frames/*.ans
"$PY" - "$OUT/grid.gif" "$D"/frames/*.png <<'PYEOF'
import sys
from PIL import Image
out, paths = sys.argv[1], sys.argv[2:]
frames = [Image.open(p).convert("RGB") for p in paths]
pal = frames[len(frames) // 2].quantize(colors=64, method=Image.Quantize.MEDIANCUT)
q = [f.quantize(palette=pal, dither=Image.Dither.NONE) for f in frames]
d = [600] * len(q)
d[-1] = 3000  # hold the last frame
q[0].save(out, save_all=True, append_images=q[1:], duration=d, loop=0, optimize=True)
print("wrote", out, len(q), "frames")
PYEOF
# The same frames as a video, when ffmpeg is there: 600 ms a frame.
if command -v ffmpeg >/dev/null; then
  ffmpeg -loglevel error -y -framerate 5/3 -pattern_type glob -i "$D/frames/*.png" \
    -vf "pad=ceil(iw/2)*2:ceil(ih/2)*2,fps=30" -c:v libx264 -pix_fmt yuv420p -movflags +faststart "$OUT/grid.mp4"
  echo "wrote $OUT/grid.mp4"
fi
