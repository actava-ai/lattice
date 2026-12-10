#!/bin/sh
# Prints the release notes for a version: the top "## YYYY-MM-DD" section of
# CHANGELOG.md, without its heading. A release's section is written when the
# version is cut, and its first bullet starts with "lattice vX.Y.Z"; anything
# else is refused, so a release never goes out under another version's notes.
#
# Usage: scripts/release-notes.sh vX.Y.Z [CHANGELOG.md]
set -eu

die() { printf 'release-notes: %s\n' "$*" >&2; exit 1; }

version=${1:-}
file=${2:-CHANGELOG.md}
case $version in
v[0-9]*.[0-9]*.[0-9]*) ;;
*) die "usage: release-notes.sh vX.Y.Z [CHANGELOG.md]" ;;
esac
[ -r "$file" ] || die "cannot read $file"

# The lines between the first dated heading and the next heading, with the
# blank lines at either end dropped.
notes=$(awk '
	/^## / {
		if (found) exit
		if ($0 ~ /^## [0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]/) found = 1
		next
	}
	found && /^<!--.*-->$/ { next }
	found { line[++n] = $0 }
	END {
		first = 1
		while (first <= n && line[first] ~ /^[[:space:]]*$/) first++
		while (n >= first && line[n] ~ /^[[:space:]]*$/) n--
		for (i = first; i <= n; i++) print line[i]
	}' "$file")
[ -n "$notes" ] || die "$file has no '## YYYY-MM-DD' section with entries"

first=$(printf '%s\n' "$notes" | grep -m 1 '^- ') || die "the top section of $file has no bullet"
case $first in
"- lattice $version" | "- lattice $version"[!0-9]*) ;;
*) die "the top section of $file is not for $version: its first bullet must start with 'lattice $version', and it starts '$(printf '%s' "$first" | cut -c1-60)'" ;;
esac

printf '%s\n' "$notes"
