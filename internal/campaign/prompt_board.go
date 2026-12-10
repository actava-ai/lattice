package campaign

// boardSees is what lattice pod board shows a unit, by its peers setting;
// findings.Visible decides it, this says it.
var boardSees = map[string]string{
	PeersIndependent: "It shows you every unit's blockers and your own findings.",
	PeersFinished:    "It shows you every unit's blockers, your own findings, and the findings of units that have finished, with their evidence.",
	PeersHeadlines:   "It shows you every unit's blockers, your own findings, and the headlines of the other units' findings, without their evidence.",
	PeersRead:        "It shows you every unit's findings.",
}

// boardText is the prompt's paragraph on the findings board: how to read
// it, what peers lets the unit see on it, and how a unit files a blocker and
// takes back a finding of its own (c, e). It comes after the
// sentences on lattice pod discover and --importance high, which it refers to.
func boardText(peers string, needs bool) string {
	sees, ok := boardSees[peers]
	if !ok {
		sees = boardSees[PeersIndependent]
	}
	if needs && peers == PeersIndependent { // UnitAgent gives it the board as finished: its inputs' findings
		sees += " The board also shows the findings of units that have finished, the units you build on among them, with their evidence, so you can tell which still stand; read only the evidence of the units you build on."
	}
	return "The campaign's findings board lists the open findings you may see, flagged ones first, then newest, with their ids (⚠ marks a blocker, ★ one flagged high): run lattice pod board before you begin and each time you update summary.md (--all adds the withdrawn ones, --history <id> traces one). " +
		sees +
		" If a blocker on it also stops your work, do not file it again." +
		" A fault of the environment that stops your work (a missing file on the pod, a tool not installed, an account that fails) is not a result: file it with --kind blocker, and add --importance high as well only if you cannot go on until the person running this campaign fixes it: that is the blocker meant above." +
		" lattice pod discover prints the new finding's id." +
		" If a finding of yours turns out wrong, retract it (lattice pod retract <id> \"why\") or replace it (lattice pod discover --replaces <id> --evidence <file> \"<new headline>\"); do not leave it. You can retract or replace only your own findings; a flaw in your brief is still corrected in summary.md, as above."
}

// boardPeers is the peers setting the unit's board is built by: a unit that
// builds on others sees their findings, as an independent one otherwise
// sees none, so its board is the finished one.
func boardPeers(u Unit) string {
	if len(u.Needs) > 0 && (u.Peers == PeersIndependent || u.Peers == "") {
		return PeersFinished
	}
	return u.Peers
}
