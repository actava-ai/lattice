#!/usr/bin/env bash
# make dev: tmux "lattice-dev" on its own socket: TUI (auto-rebuild) | shell, log pane below.
set -u
cd "$(dirname "$0")/.."
ROOT=$PWD
T="tmux -L lattice-dev"
mkdir -p "$HOME/.lattice/logs"
touch "$HOME/.lattice/logs/lattice.log" "$HOME/.lattice/logs/dev.log"
if ! $T has-session -t lattice-dev 2>/dev/null; then
  $T new-session -d -s lattice-dev -n dev -x 220 -y 60 -c "$ROOT" \
    "$HOME/.local/bin/watchfiles --filter all --ignore-paths bin,.git,.dev --sigint-timeout 2 '$ROOT/scripts/dev-cycle.sh' $ROOT/cmd $ROOT/internal"
  $T split-window -d -v -l 15 -t lattice-dev:dev -c "$ROOT" \
    "tail -n 50 -F $HOME/.lattice/logs/dev.log $HOME/.lattice/logs/lattice.log"
  $T split-window -d -h -l 70 -t lattice-dev:dev.0 -c "$ROOT"
  $T set-option -t lattice-dev mouse on
fi
if [ -t 0 ]; then
  exec env -u TMUX $T attach -t lattice-dev
fi
echo "lattice-dev running: tmux -L lattice-dev attach -t lattice-dev"
