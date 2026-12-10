// Package ailattice holds files built into the lattice binary from the repo root.
package ailattice

import _ "embed"

// Changelog is CHANGELOG.md: lattice's user-facing changes, newest first.
//
//go:embed CHANGELOG.md
var Changelog string
