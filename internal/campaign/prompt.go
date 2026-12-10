package campaign

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/actava-ai/lattice/internal/pool"
)

// Prompt is a goal unit's full prompt, its paths under root.
func (r *Runner) Prompt(u Unit, root string) string {
	at := func(p string) string { return filepath.Join(root, strings.TrimPrefix(p, pool.Root)) }
	shared, units := at(pool.UnitDir(r.ID, u.ID)), at(pool.Root+"/runs/"+r.ID+"/units")
	dir := shared
	if r.UnitsLocal != "" && root == pool.Root { // a worker pod's, on a volume that cannot rename
		dir = filepath.Join(r.UnitsLocal, u.ID)
	}
	var b strings.Builder
	b.WriteString(u.Goal)
	b.WriteString("\n\nYou are unit " + u.ID + " of campaign " + r.ID + ". Write your findings, evidence and a short summary.md to " + dir + " (also $LATTICE_UNIT_DIR) as you go: update summary.md after each major step, not only at the end.")
	if dir != shared {
		b.WriteString(" That folder is on this machine; lattice copies it within seconds to " + shared + ", where other units and the person running this campaign read it, and copies your working folder into " + filepath.Join(shared, "work") + " every minute.")
	} else {
		b.WriteString(" lattice also copies your working folder into its work/ every minute.")
	}
	b.WriteString(" Each time you update summary.md, read " + filepath.Join(dir, SteerFile) + " if it exists: it holds what the person running this campaign has told you since you started, and it comes before your brief.")
	b.WriteString(" If that file is there when you begin, read it before anything else: it may say why this attempt runs again.")
	gather := " To read many units' files, run lattice pod gather '<glob>' (it reads 64 at a time and prints each with its path); reading them one by one is slow."
	if len(u.Needs) > 0 {
		b.WriteString(" The units you build on have finished; they wrote theirs to: " + needsText(u.Needs, func(id string) string { return at(pool.UnitDir(r.ID, id)) }) + "." + gather)
	}
	switch {
	case u.Peers == PeersRead:
		b.WriteString(" You may read other units' folders under " + units + " to coordinate: each has its files, work/ and progress.log, at most about a minute old. Form your own view and keep your own approach first; read theirs to avoid repeating work or to check yours, not to adopt it. Write only your own folder.")
		if len(u.Needs) == 0 {
			b.WriteString(gather)
		}
	case u.Peers == PeersFinished:
		b.WriteString(" You may read the folders of units that have finished, under " + units + ", but not those of units still running; " + at(pool.UnitsFile(r.ID)) + " marks each finished one \"Done\": true. Write only your own folder.")
		if len(u.Needs) == 0 {
			b.WriteString(gather)
		}
	case len(u.Needs) > 0:
		b.WriteString(" Apart from those, do not read other units' folders; write only your own.")
	case u.Peers == PeersHeadlines:
		b.WriteString(" Do not read other units' folders; write only your own.")
	default:
		b.WriteString(" Work independently: do not read other units' folders or their results while you work; lattice pod board shows you their blockers only. The campaign wants independent answers, and the units that combine them compare them. Write only your own folder.")
	}
	b.WriteString(" Record each finding when you find it, not at the end, with: lattice pod discover --evidence <file> \"<one-line headline>\"; the campaign's report gathers them. Add --importance high only for one the person running this campaign must act on now: a blocker, or a result that should change the plan. That is rare: at most one per unit, and most units have none. A flaw in your brief (a stale figure, a wrong premise) is not high unless it stops your work: correct it in summary.md, where the units that combine results will see it.")
	b.WriteString("\n\n" + boardText(u.Peers, len(u.Needs) > 0))
	return b.String()
}

// maxListedNeeds is how many needed units a prompt names one by one. Past
// it they are named by group and glob: a combining unit that needs 500
// units got a 27 KB prompt, which a worker pod's tmux refused to start
// ("command too long", seen live 2026-12-01).
const maxListedNeeds = 20

// needsText names the folders of the units in needs: each one when they are
// few, else one glob per group ("<units>/tech-* (100 units)").
func needsText(needs []string, dir func(id string) string) string {
	var out []string
	if len(needs) <= maxListedNeeds {
		for _, n := range needs {
			out = append(out, dir(n))
		}
		return strings.Join(out, ", ")
	}
	count := map[string]int{}
	var groups []string
	for _, n := range needs {
		g := n
		if i := strings.LastIndexByte(n, '-'); i > 0 && strings.Trim(n[i+1:], "0123456789") == "" {
			g = n[:i]
		}
		if count[g] == 0 {
			groups = append(groups, g)
		}
		count[g]++
	}
	for _, g := range groups {
		if count[g] == 1 {
			out = append(out, dir(g))
			continue
		}
		out = append(out, fmt.Sprintf("%s-* (%d units)", dir(g), count[g]))
	}
	return fmt.Sprintf("%d units, in %s", len(needs), strings.Join(out, ", "))
}
