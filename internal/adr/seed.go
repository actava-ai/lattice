package adr

import "time"

// handedOut is the ADR numbers given out by hand on 2026-11-05, before this
// command existed, whose ADRs were not on main yet. The first claim on a
// machine records them so the new counter cannot re-issue a number someone is
// already writing. Each one drops out of the list by itself as its ADR lands
// on main.
var handedOut = []struct {
	N   int
	For string
}{
	{43, "lattice-task-card"},
	{44, "lattice-park"},
	{45, "lattice-stuck"},
	{46, "lattice-spend"},
	{47, "lattice-autotrust"},
	{48, "lattice-merge-cmd"},
	{49, "lattice-status-live"},
	{50, "lattice-adr-claim"},
}

var seedDay = time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC)

// fingerprint is an ADR only lattice's own DESIGN.md has. The hand-outs mean
// nothing in another repo, so a first claim there starts from that repo's own
// highest number instead of inheriting eight claims it can never release.
const fingerprint = 42

// seedFor returns the hand-written claims a fresh store starts from, and
// nothing at all unless main is lattice's own DESIGN.md.
func seedFor(onMain map[int]bool) []Claim {
	if !onMain[fingerprint] {
		return nil
	}
	out := make([]Claim, 0, len(handedOut))
	for _, h := range handedOut {
		out = append(out, Claim{N: h.N, For: h.For, Created: seedDay})
	}
	return out
}
