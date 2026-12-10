package campaign

// A campaign as a lattice: its groups ([unit.<group>]) are the
// rows of sites, its needs the bonds between them, and the rows go top to
// bottom from the inputs to the units nothing builds on. Bonds join
// groups, never units, so drawing them costs as much for 5000 units as
// for 10.

import (
	"fmt"
	"strings"
)

// Band is one row of the lattice: the units of one group, or of several
// one-unit groups at the same depth, merged so a hand-written campaign of
// many small groups does not make a band each.
type Band struct {
	// Name is the group's name; merged groups are "layer N" (N from 1).
	Name   string
	Groups []string
	// Depth is the longest chain of needs above it: 0 for an input.
	Depth int
	Units []string // its units, in the spec's order
	// Bond says in words what it needs of the band right above it ("synthesis
	// needs all 9 research"); "" when it needs nothing there.
	Bond string
	// Also names the other bands it needs, further up or beside: no line is
	// drawn to them, its header says them.
	Also []string
}

// Merged says the band holds several one-unit groups.
func (b Band) Merged() bool { return len(b.Groups) > 1 }

// groupOf is the group a unit counts in: its own ID when it has none.
func groupOf(u Unit) string {
	if u.Group == "" {
		return u.ID
	}
	return u.Group
}

// Layers is the spec's lattice, its bands top to bottom: by depth over the
// groups' needs (the longest path), then by where the group first shows in
// the spec. A group's units share their needs (parseGroup gives each the
// group's), so only its first unit's are read.
func Layers(s Spec) []Band {
	var order []string
	members := map[string][]string{}
	first := map[string]Unit{}
	unitGroup := make(map[string]string, len(s.Units))
	for _, u := range s.Units {
		g := groupOf(u)
		if _, ok := first[g]; !ok {
			order, first[g] = append(order, g), u
		}
		members[g] = append(members[g], u.ID)
		unitGroup[u.ID] = g
	}
	// The spec lists a unit after all it needs, so a group's needs are
	// placed before the group first shows.
	depth, deepest := map[string]int{}, 0
	for _, g := range order {
		d := 0
		for _, n := range first[g].Needs {
			if h, ok := unitGroup[n]; ok && h != g {
				d = max(d, depth[h]+1)
			}
		}
		depth[g], deepest = d, max(deepest, d)
	}
	byDepth := make([][]string, deepest+1)
	for _, g := range order {
		byDepth[depth[g]] = append(byDepth[depth[g]], g)
	}
	var bands []Band
	for d, gs := range byDepth {
		bands = append(bands, layerBands(d, gs, members)...)
	}
	bandOf := make(map[string]int, len(s.Units))
	for i, b := range bands {
		for _, id := range b.Units {
			bandOf[id] = i
		}
	}
	for i := range bands {
		bonds(bands, i, first, bandOf)
	}
	return bands
}

// layerBands are the bands of one depth: a band a group, the one-unit
// groups merged into one when there are two or more of them, placed where
// the first of them shows.
func layerBands(depth int, groups []string, members map[string][]string) []Band {
	singles := 0
	for _, g := range groups {
		if len(members[g]) == 1 {
			singles++
		}
	}
	var out []Band
	merged := -1
	for _, g := range groups {
		if len(members[g]) > 1 || singles < 2 {
			out = append(out, Band{Name: g, Groups: []string{g}, Depth: depth, Units: members[g]})
			continue
		}
		if merged < 0 {
			merged = len(out)
			out = append(out, Band{Name: fmt.Sprintf("layer %d", depth+1), Depth: depth})
		}
		out[merged].Groups = append(out[merged].Groups, g)
		out[merged].Units = append(out[merged].Units, members[g]...)
	}
	return out
}

// bonds fills band i's Bond and Also from its groups' needs: how many of
// its units need the band above, and how many of that band's units they
// need between them; in a merged band, whether they all need the same.
func bonds(bands []Band, i int, first map[string]Unit, bandOf map[string]int) {
	b := &bands[i]
	needed := map[int]map[string]bool{} // by band: the units needed there
	needers := map[int]int{}            // by band: how many of b's units need it
	firstSet := map[int]map[string]bool{}
	differ := map[int]bool{} // by band: b's groups need different units of it
	var touched []int
	for _, g := range b.Groups {
		size := 1
		if !b.Merged() {
			size = len(b.Units)
		}
		own := map[int]map[string]bool{}
		for _, n := range first[g].Needs {
			j, ok := bandOf[n]
			if !ok || j == i {
				continue
			}
			if needed[j] == nil {
				needed[j], touched = map[string]bool{}, append(touched, j)
			}
			if own[j] == nil {
				own[j], needers[j] = map[string]bool{}, needers[j]+size
			}
			needed[j][n], own[j][n] = true, true
		}
		for j, set := range own {
			if firstSet[j] == nil {
				firstSet[j] = set
			} else if !sameSet(firstSet[j], set) {
				differ[j] = true
			}
		}
	}
	for _, j := range touched {
		if j == i-1 {
			b.Bond = bondWords(*b, needers[j], bands[j], len(needed[j]), !differ[j])
			continue
		}
		b.Also = append(b.Also, bands[j].Name)
	}
}

func sameSet(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

// bondWords says a bond: k of down's units need m of up's, each the same
// ones (same) or not. "synthesis needs all 9 research", "every assay needs
// prep", "3 of report need 5 of 12 fit", and for the units of a merged
// band that need different ones, "units of layer 2 need data (3 between
// them)".
func bondWords(down Band, k int, up Band, m int, same bool) string {
	nd, nu := len(down.Units), len(up.Units)
	upName := up.Name
	if up.Merged() {
		upName = "units in " + up.Name
	}
	if !same {
		who := "units of " + down.Name
		if k < nd {
			who = fmt.Sprintf("%d of %s", k, down.Name)
		}
		return fmt.Sprintf("%s need %s (%d between them)", who, upName, m)
	}
	who, verb := down.Name, "needs"
	switch {
	case k < nd && k > 1:
		who, verb = fmt.Sprintf("%d of %s", k, down.Name), "need"
	case k < nd:
		who = "1 of " + down.Name
	case nd > 1 && down.Merged():
		who = "every unit of " + down.Name
	case nd > 1:
		who = "every " + down.Name
	}
	what := up.Name
	switch {
	case m < nu:
		what = fmt.Sprintf("%d of %d %s", m, nu, up.Name)
	case nu > 1:
		what = fmt.Sprintf("all %d %s", nu, up.Name)
	}
	if up.Merged() && !strings.HasPrefix(what, up.Name) {
		what = strings.Replace(what, up.Name, "in "+up.Name, 1)
	}
	return who + " " + verb + " " + what
}
