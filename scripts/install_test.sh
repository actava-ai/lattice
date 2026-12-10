#!/usr/bin/env bash
# End-to-end test of install.sh without the network: builds the four release
# binaries the way .goreleaser.yaml does, lays them out like a release, serves
# them on 127.0.0.1 and installs from there.
#
#   scripts/install_test.sh
#
# Checks that the installed binary runs and reports the version, that the
# sandbox binary (linux/amd64) lands in LATTICE_HOME/pools, that --dry-run
# installs nothing, that a SHA256SUMS that does not match either binary stops
# the install, that the provenance check runs when gh is signed in (a fake gh
# stands in, so nothing is asked of GitHub) and stops the install when it
# fails, and that a releases URL that is neither https nor a local port is
# refused. Needs go, python3 and curl.
set -euo pipefail
cd "$(dirname "$0")/.."
unset LATTICE_VERSION LATTICE_INSTALL_DIR LATTICE_SKIP_ATTEST LATTICE_SKIP_POOL LATTICE_BASE_URL LATTICE_HOME

version=v0.0.0-test
work=$(mktemp -d)
server=""
cleanup() {
  [[ -z $server ]] || kill "$server" 2>/dev/null || true
  rm -rf "$work"
}
trap cleanup EXIT

fail() { echo "install_test: FAIL: $*" >&2; exit 1; }

rel=$work/site/download/$version
mkdir -p "$rel"
for target in linux-amd64 linux-arm64 darwin-amd64 darwin-arm64; do
  CGO_ENABLED=0 GOOS=${target%-*} GOARCH=${target#*-} go build -trimpath \
    -ldflags "-s -w -X main.version=$version" -o "$rel/lattice-$target" ./cmd/lattice
done
sums() { if command -v sha256sum >/dev/null; then sha256sum "$@"; else shasum -a 256 "$@"; fi; }
(cd "$rel" && sums lattice-* >SHA256SUMS)

port=$(python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')
python3 -m http.server "$port" --bind 127.0.0.1 --directory "$work/site" >"$work/server.log" 2>&1 &
server=$!
base=http://127.0.0.1:$port
for _ in $(seq 50); do
  curl -fsS -o /dev/null "$base/download/$version/SHA256SUMS" 2>/dev/null && break
  kill -0 "$server" 2>/dev/null || fail "the test server stopped: $(cat "$work/server.log")"
  sleep 0.1
done

# A home of its own, so neither the installer nor the binary it runs touches yours.
# RUN_PATH, BASE and ATTEST change one run: the PATH install.sh sees, the
# releases URL, and whether the provenance check is skipped (1, the default)
# or runs (empty).
install() {
  env HOME="$work/home" LATTICE_HOME="$work/home/.lattice" PATH="${RUN_PATH:-$PATH}" LATTICE_BASE_URL="${BASE:-$base}" \
    LATTICE_VERSION=$version LATTICE_SKIP_ATTEST="${ATTEST-1}" LATTICE_INSTALL_DIR="$1" sh install.sh "${@:2}"
}
mkdir -p "$work/home"
pool=$work/home/.lattice/pools/lattice-linux-amd64
host=lattice-$(uname -s | tr '[:upper:]' '[:lower:]')-$(uname -m | sed -e 's/x86_64/amd64/' -e 's/aarch64/arm64/')

echo "== dry run"
out=$(install "$work/dry" --dry-run)
echo "$out"
[[ ! -e $work/dry/lattice && ! -e $pool ]] || fail "--dry-run installed a binary"
[[ $out == *"to      $pool"* ]] || fail "--dry-run does not show where the sandbox binary goes"

echo "== install"
out=$(install "$work/bin")
echo "$out"
got=$(env HOME="$work/home" LATTICE_HOME="$work/home/.lattice" "$work/bin/lattice" version)
[[ $got == "lattice $version"* ]] || fail "installed binary says '$got', want 'lattice $version ...'"
[[ $out == *"sha256  ok"* ]] || fail "the install did not report the checksum"
cmp -s "$pool" "$rel/lattice-linux-amd64" || fail "the sandbox binary is not the release's lattice-linux-amd64 at $pool"
[[ -x $pool ]] || fail "the sandbox binary is not executable"
if [[ $(uname -s)-$(uname -m) == Linux-x86_64 ]]; then
  got=$(env HOME="$work/home" LATTICE_HOME="$work/home/.lattice" "$pool" version)
  [[ $got == "lattice $version"* ]] || fail "the sandbox binary says '$got', want 'lattice $version ...'"
else
  echo "the sandbox binary is byte-identical to the release's; it runs only on linux/amd64, so 'version' is not run here"
fi
[[ $out == *"is not on your PATH"* ]] || fail "no PATH warning for a directory that is not on PATH"
[[ $out == *"lattice setup"* ]] || fail "the install did not name the next step"

echo "== install again (an upgrade replaces the binary)"
install "$work/bin" >/dev/null
[[ -z $(find "$work/bin" "$work/home/.lattice/pools" -name '*.new.*') ]] || fail "a temporary file was left behind"

echo "== without the sandbox binary"
rm -f "$pool"
out=$(LATTICE_SKIP_POOL=1 install "$work/nopool")
[[ -x $work/nopool/lattice && ! -e $pool ]] || fail "LATTICE_SKIP_POOL=1 did not leave the sandbox binary out"

echo "== a releases URL that is not https or a local port"
for url in "http://localhost:1@example.com" "http://example.invalid" "http://127.0.0.1"; do
  if out=$(BASE=$url install "$work/badurl" 2>&1); then
    fail "install accepted LATTICE_BASE_URL=$url"
  fi
  echo "$url: $out"
  [[ $out == *"LATTICE_BASE_URL must"* ]] || fail "the refusal of $url does not name LATTICE_BASE_URL"
  [[ ! -e $work/badurl/lattice && ! -e $pool ]] || fail "a binary was installed from $url"
done

# The provenance check, with a fake gh that records its calls. tools/ holds
# what install.sh needs and no gh, so the gh on this machine is never run.
mkdir -p "$work/tools" "$work/fakegh"
for t in sh curl awk cut sed head uname mktemp rm mkdir chmod cp mv cat sha256sum shasum; do
  ! p=$(command -v "$t") || ln -s "$p" "$work/tools/$t"
done
cat >"$work/fakegh/gh" <<'GH'
#!/bin/sh
echo "$*" >>"$FAKE_GH_LOG"
case "$1 $2" in
"auth token") exit "${FAKE_GH_AUTH:-0}" ;;
"attestation verify") exit "${FAKE_GH_VERIFY:-0}" ;;
esac
GH
chmod +x "$work/fakegh/gh"
export FAKE_GH_LOG=$work/gh.log
assets=$(printf '%s\n' "$host" lattice-linux-amd64 | sort -u)
verified() { grep -c "^attestation verify .*/$1 -R actava-ai/lattice --signer-workflow actava-ai/lattice/.github/workflows/release.yml\$" "$FAKE_GH_LOG" || true; }

echo "== provenance: gh signed in, verify passes"
: >"$FAKE_GH_LOG"
out=$(ATTEST="" RUN_PATH=$work/fakegh:$work/tools install "$work/attest-ok")
cat "$FAKE_GH_LOG"
for a in $assets; do
  [[ $(verified "$a") == 1 ]] || fail "$a was verified $(verified "$a") times, want once"
done
[[ $(grep -c '^attestation verify' "$FAKE_GH_LOG") == $(wc -w <<<"$assets" | tr -d ' ') ]] || fail "gh attestation verify ran for something else too"
[[ $out == *"provenance ok"* && -x $work/attest-ok/lattice && -x $pool ]] || fail "a verified install did not finish: $out"

echo "== provenance: gh signed in, verify fails"
rm -f "$pool"
: >"$FAKE_GH_LOG"
if out=$(ATTEST="" FAKE_GH_VERIFY=1 RUN_PATH=$work/fakegh:$work/tools install "$work/attest-bad" 2>&1); then
  fail "install succeeded although gh attestation verify failed"
fi
echo "$out" | grep -e error
[[ $out == *"gh attestation verify failed"* ]] || fail "the refusal does not name the provenance check"
[[ $(grep -c '^attestation verify' "$FAKE_GH_LOG") == 1 ]] || fail "the install went on after a failed verify"
[[ ! -e $work/attest-bad/lattice && ! -e $pool ]] || fail "a binary was installed despite the failed provenance check"

echo "== provenance: gh not signed in"
: >"$FAKE_GH_LOG"
out=$(ATTEST="" FAKE_GH_AUTH=1 RUN_PATH=$work/fakegh:$work/tools install "$work/attest-out")
grep -q '^auth token' "$FAKE_GH_LOG" || fail "gh was not asked whether it is signed in"
! grep -q '^attestation verify' "$FAKE_GH_LOG" || fail "gh attestation verify ran while signed out"
[[ $out == *"gh is not signed in"* && -x $work/attest-out/lattice ]] || fail "a signed-out gh did not fall back to the checksum: $out"

echo "== provenance: no gh"
: >"$FAKE_GH_LOG"
out=$(ATTEST="" RUN_PATH=$work/tools install "$work/attest-none")
[[ ! -s $FAKE_GH_LOG ]] || fail "gh ran although it is not on PATH"
[[ $out == *"provenance not checked (needs gh"* && -x $work/attest-none/lattice ]] || fail "no gh did not fall back to the checksum: $out"

# Each binary's line in turn: a wrong checksum for either stops the install
# before anything is put in place.
rm -f "$pool"
cp "$rel/SHA256SUMS" "$work/SHA256SUMS"
for bad in "$host" lattice-linux-amd64; do
  echo "== tampered SHA256SUMS line for $bad"
  awk -v f="$bad" '$2 == f { $1 = "00000000" substr($1, 9) } { print $1 "  " $2 }' "$work/SHA256SUMS" >"$rel/SHA256SUMS"
  if out=$(install "$work/tampered" 2>&1); then
    fail "install succeeded with a SHA256SUMS that does not match $bad"
  fi
  echo "$out" | grep -e error
  [[ $out == *"checksum mismatch for $bad"* ]] || fail "the refusal does not name the checksum of $bad"
  [[ ! -e $work/tampered/lattice && ! -e $pool ]] || fail "a binary was installed despite the checksum mismatch for $bad"
done

echo "install_test: ok"
