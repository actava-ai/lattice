#!/bin/sh
# Install lattice from a GitHub release.
#
#   curl -fsSL https://raw.githubusercontent.com/actava-ai/lattice/main/install.sh | sh
#   curl -fsSL .../install.sh | sh -s -- --dry-run
#
# Environment:
#   LATTICE_VERSION      release tag to install (vX.Y.Z); default: the latest release
#   LATTICE_INSTALL_DIR  where the binary goes; default: ~/.local/bin
#   LATTICE_SKIP_ATTEST  set to 1 to skip the provenance check
#   LATTICE_SKIP_POOL    set to 1 to leave out the sandbox binary
#   LATTICE_HOME         lattice's own directory; default: ~/.lattice
#   LATTICE_BASE_URL     where the releases are; default: this repo's on GitHub
#
# Downloads lattice-<os>-<arch> and SHA256SUMS, refuses on a checksum mismatch
# and, when gh is installed and signed in, on a failed provenance check
# (gh attestation verify). Installs without sudo and never edits shell rc
# files. Running it again replaces the binary in place.
#
# It also puts the Linux amd64 build in ~/.lattice/pools, checked the same
# way: that is what campaigns run in their sandboxes.
set -eu

REPO=actava-ai/lattice
DEFAULT_URL=https://github.com/$REPO/releases
BASE_URL=${LATTICE_BASE_URL:-$DEFAULT_URL}
BASE_URL=${BASE_URL%/}

say() { printf 'lattice-install: %s\n' "$*"; }
die() { printf 'lattice-install: error: %s\n' "$*" >&2; exit 1; }

# Downloads are HTTPS only. Plain HTTP is allowed for a port on this machine
# (http://127.0.0.1:<port> or http://localhost:<port>), which is how
# scripts/install_test.sh runs without the network. A URL with user
# information (user@host) is refused: it can make another host look local.
PROTO='=https'
case $BASE_URL in
*@*) die "LATTICE_BASE_URL must not contain '@'" ;;
https://*) ;;
http://127.0.0.1:* | http://localhost:*)
	port=${BASE_URL#http://*:}
	port=${port%%/*}
	case $port in
	'' | *[!0-9]*) die "LATTICE_BASE_URL must be https, or http://127.0.0.1:<port> or http://localhost:<port>" ;;
	esac
	PROTO='=http,https'
	;;
*) die "LATTICE_BASE_URL must be https, or http://127.0.0.1:<port> or http://localhost:<port>" ;;
esac

usage() {
	cat <<EOF
Install lattice from a GitHub release.

Usage: install.sh [--dry-run] [--help]

  --dry-run   show what would be downloaded and where it would go; change nothing

Environment:
  LATTICE_VERSION      release tag (vX.Y.Z); default: the latest release
  LATTICE_INSTALL_DIR  install directory; default: \$HOME/.local/bin
  LATTICE_SKIP_ATTEST  1 = skip the provenance check (gh attestation verify)
  LATTICE_SKIP_POOL    1 = leave out the sandbox binary campaigns run
  LATTICE_HOME         lattice's own directory; default: \$HOME/.lattice
  LATTICE_BASE_URL     releases URL, for a mirror; default: https://github.com/$REPO/releases
EOF
}

# Targets match .goreleaser.yaml: linux and darwin, amd64 and arm64.
detect_target() {
	os=$(uname -s)
	case $os in
	Linux) os=linux ;;
	Darwin) os=darwin ;;
	*) die "unsupported OS '$os': releases are built for linux and darwin (build from source: https://github.com/$REPO#install)" ;;
	esac
	arch=$(uname -m)
	case $arch in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) die "unsupported architecture '$arch': releases are built for amd64 and arm64 (build from source: https://github.com/$REPO#install)" ;;
	esac
	echo "$os-$arch"
}

if command -v curl >/dev/null 2>&1; then
	fetch() { curl -fsSL --proto "$PROTO" --tlsv1.2 -o "$2" "$1"; }
	# The redirect of /releases/latest names the tag: no API call, no rate limit.
	latest_tag() {
		u=$(curl -fsSLI --proto "$PROTO" --tlsv1.2 -o /dev/null -w '%{url_effective}' "$BASE_URL/latest") || return 1
		echo "${u##*/}"
	}
elif command -v wget >/dev/null 2>&1; then
	fetch() { wget -q -O "$2" "$1"; }
	# wget and wget2 print redirects differently, so ask the API instead. The
	# API is GitHub's own: it knows nothing of another LATTICE_BASE_URL.
	LATEST_FROM_API=1
	latest_tag() {
		wget -q -O - "https://api.github.com/repos/$REPO/releases/latest" |
			sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -n 1
	}
else
	die "need curl or wget"
fi

sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d' ' -f1
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | cut -d' ' -f1
	elif command -v openssl >/dev/null 2>&1; then
		openssl dgst -sha256 "$1" | sed 's/^.*= *//'
	else
		die "need sha256sum, shasum or openssl to verify the download"
	fi
}

resolve_version() {
	if [ -n "${LATTICE_VERSION:-}" ]; then
		v=$LATTICE_VERSION
	else
		if [ "${LATEST_FROM_API:-}" = 1 ] && [ "$BASE_URL" != "$DEFAULT_URL" ]; then
			die "with wget and LATTICE_BASE_URL set, the latest release cannot be looked up: set LATTICE_VERSION=vX.Y.Z"
		fi
		v=$(latest_tag) || v=
		[ -n "$v" ] || die "could not find the latest release of $REPO (set LATTICE_VERSION=vX.Y.Z)"
	fi
	# The version becomes part of the download URL.
	case $v in
	*[!A-Za-z0-9.+-]*) die "not a release tag: '$v' (want vX.Y.Z)" ;;
	esac
	case $v in
	v[0-9]*.[0-9]*.[0-9]*) ;;
	[0-9]*.[0-9]*.[0-9]*) v=v$v ;;
	*) die "not a release tag: '$v' (want vX.Y.Z)" ;;
	esac
	echo "$v"
}

# Checks that the release workflow of $REPO built the binary.
# Without gh, or with gh signed out, the SHA-256 check is all there is.
verify_provenance() {
	if [ "${LATTICE_SKIP_ATTEST:-}" = 1 ]; then
		say "provenance not checked (LATTICE_SKIP_ATTEST=1)"
	elif ! command -v gh >/dev/null 2>&1; then
		say "provenance not checked (needs gh: https://cli.github.com)"
	elif ! gh auth token >/dev/null 2>&1; then
		say "provenance not checked (gh is not signed in: gh auth login)"
	elif gh attestation verify "$1" -R "$REPO" --signer-workflow "$REPO/.github/workflows/release.yml" >/dev/null; then
		say "provenance ok (built by $REPO release.yml)"
	else
		die "gh attestation verify failed for ${1##*/}; not installing (LATTICE_SKIP_ATTEST=1 relies on the SHA-256 check alone)"
	fi
}

# Downloads release asset $1 into $tmp and checks it; $url and $tmp are main's.
download() {
	fetch "$url/$1" "$tmp/$1" || die "download failed: $url/$1 (is $version a release with a ${1#lattice-} binary?)"
	want=$(awk -v f="$1" '$2 == f || $2 == "*" f { print $1; exit }' "$tmp/SHA256SUMS")
	[ -n "$want" ] || die "SHA256SUMS has no line for $1"
	got=$(sha256 "$tmp/$1")
	[ "$got" = "$want" ] || die "checksum mismatch for $1: SHA256SUMS says $want, the download is $got; not installing"
	say "sha256  ok ($1 $got)"
	verify_provenance "$tmp/$1"
	chmod 755 "$tmp/$1"
}

# Puts file $1 at $2. Copy next to the target, then rename: an upgrade
# replaces the file in one step, even while an old lattice is running from it.
put() {
	mkdir -p "${2%/*}" || die "cannot create ${2%/*} ($3)"
	cp "$1" "$2.new.$$" || die "cannot write to ${2%/*} ($3)"
	mv -f "$2.new.$$" "$2"
}

# Everything runs from main, called on the last line, so a download cut
# short by the network runs nothing.
main() {
	dry_run=0
	for arg in "$@"; do
		case $arg in
		--dry-run | -n) dry_run=1 ;;
		--help | -h) usage; exit 0 ;;
		*) usage >&2; die "unknown argument: $arg" ;;
		esac
	done

	target=$(detect_target)
	version=$(resolve_version)
	dir=${LATTICE_INSTALL_DIR:-${HOME:?HOME is not set}/.local/bin}
	asset=lattice-$target
	url=$BASE_URL/download/$version
	# What campaigns run in their sandboxes, on every host.
	pool_asset=lattice-linux-amd64
	pool=${LATTICE_HOME:-$HOME/.lattice}/pools/$pool_asset
	[ "${LATTICE_SKIP_POOL:-}" != 1 ] || pool=

	say "lattice $version for $target"
	say "from    $url/$asset"
	say "to      $dir/lattice"
	if [ -n "$pool" ]; then
		say "sandbox binary, for campaigns:"
		say "from    $url/$pool_asset"
		say "to      $pool"
	else
		say "sandbox binary left out (LATTICE_SKIP_POOL=1)"
	fi

	if [ "$dry_run" = 1 ]; then
		say "dry run: nothing downloaded or installed"
		exit 0
	fi

	tmp=$(mktemp -d 2>/dev/null || mktemp -d -t lattice-install)
	trap 'rm -rf "$tmp"' EXIT
	trap 'exit 130' INT TERM

	# Everything is downloaded and checked before anything is installed.
	fetch "$url/SHA256SUMS" "$tmp/SHA256SUMS" || die "download failed: $url/SHA256SUMS"
	download "$asset"
	# On linux/amd64 the binary just checked is the sandbox binary.
	[ -z "$pool" ] || [ "$asset" = "$pool_asset" ] || download "$pool_asset"

	put "$tmp/$asset" "$dir/lattice" "set LATTICE_INSTALL_DIR to a directory you can write"
	say "installed: $("$dir/lattice" version 2>/dev/null || echo "$dir/lattice")"
	if [ -n "$pool" ]; then
		put "$tmp/$pool_asset" "$pool" "set LATTICE_SKIP_POOL=1 to leave the sandbox binary out"
		say "installed: $pool (what campaigns run in their sandboxes)"
	fi

	case :${PATH:-}: in
	*:"$dir":*) ;;
	*)
		say "$dir is not on your PATH. Add it in your shell's rc file, e.g.:"
		say "  export PATH=\"$dir:\$PATH\""
		;;
	esac

	cat <<EOF

Next:
  lattice setup     check this machine and sign in (needs tmux 3.3+ and Claude Code)
  lattice --help    all commands; docs: https://lattice.actava.ai/docs/
EOF
}

main "$@"
