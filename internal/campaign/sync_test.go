package campaign

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

const peersSpec = `
[campaign]
pool = "p"
[unit.solo]
count = "2"
goal = "think {i}"
[unit.chat]
goal = "talk"
peers = "read"
[unit.synth]
goal = "combine"
needs = ["solo"]
`

// Units work on their own by default; peers = "read" lets one read the
// others to coordinate; a combining unit reads its finished inputs only.
// Every prompt asks for work and findings as they come.
func TestPromptsSayWhatPeersAUnitReads(t *testing.T) {
	r := newRunner(t, peersSpec, newFakePool(), 4, 2)
	by := map[string]Unit{}
	for _, u := range r.Spec.Units {
		by[u.ID] = u
	}
	for id, want := range map[string][]string{
		"solo-001": {"Work independently: do not read other units' folders"},
		"chat":     {"You may read other units' folders", "Form your own view", "progress.log"},
		"synth":    {"have finished", "/runs/c/units/solo-001", "Apart from those, do not read"},
	} {
		p := r.Prompt(by[id], "/lattice")
		for _, w := range append(want, "as you go", "when you find it") {
			if !strings.Contains(p, w) {
				t.Errorf("%s's prompt lacks %q:\n%s", id, w, p)
			}
		}
	}
	if _, err := Parse(strings.Replace(peersSpec, `peers = "read"`, `peers = "all"`, 1)); err == nil {
		t.Error("peers = all parsed")
	}
}

// A sync round runs once a SyncEvery, over the worker pods that run cells.
func TestSyncRunsOnItsBeat(t *testing.T) {
	fp := newFakePool()
	fp.hold = map[string]bool{"fit-001": true}
	r := newRunner(t, wave, fp, 4, 5)
	clock := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	r.Now = func() time.Time { return clock }
	for range 8 {
		if _, err := r.Step(t.Context()); err != nil {
			t.Fatal(err)
		}
		clock = clock.Add(20 * time.Second)
	}
	if n := len(fp.syncs); n < 2 || n > 3 {
		t.Errorf("%d syncs over 160 s, want one a minute", n)
	}
	last := fp.syncs[len(fp.syncs)-1]
	if len(last) != 1 || last[0] != r.State().Units["fit-001"].Box {
		t.Errorf("last sync over %v, want only the box still running fit-001", last)
	}
}

// A unit that needs many units names them by group, so its prompt stays
// short enough for tmux to start it.
func TestNeedsTextGroupsManyUnits(t *testing.T) {
	dir := func(id string) string { return "/lattice/runs/c/units/" + id }
	var many []string
	for _, g := range []string{"tech", "news"} {
		for i := 1; i <= 250; i++ {
			many = append(many, fmt.Sprintf("%s-%03d", g, i))
		}
	}
	cases := []struct {
		name  string
		needs []string
		want  []string
		max   int
	}{
		{"few, each named", []string{"a", "fit-001"}, []string{"/lattice/runs/c/units/a", "/lattice/runs/c/units/fit-001"}, 200},
		{"many, by group", many, []string{"500 units", "/lattice/runs/c/units/tech-* (250 units)", "/lattice/runs/c/units/news-* (250 units)"}, 200},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := needsText(tc.needs, dir)
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("needsText lacks %q: %s", w, got)
				}
			}
			if len(got) > tc.max {
				t.Errorf("needsText is %d bytes, want at most %d", len(got), tc.max)
			}
		})
	}
}

func TestParsePeers(t *testing.T) {
	for _, v := range []string{"", "independent", "read", "finished", "headlines"} {
		if _, err := parsePeers(v, PeersIndependent); err != nil {
			t.Errorf("parsePeers(%q): %v", v, err)
		}
	}
	_, err := parsePeers("all", PeersIndependent)
	if err == nil {
		t.Fatal("peers = all parsed")
	}
	for _, w := range []string{"independent", "read", "finished", "headlines"} {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("error %q does not list %s", err, w)
		}
	}
}

func TestUnitAgentCarriesPeers(t *testing.T) {
	r := newRunner(t, peersSpec, newFakePool(), 4, 2)
	for _, u := range r.Spec.Units {
		if u.Goal == "" {
			continue
		}
		u.Peers = PeersHeadlines
		if a := r.UnitAgent(u, 1, LocalBox, nil); a.Peers != PeersHeadlines {
			t.Errorf("%s: agent Peers = %q", u.ID, a.Peers)
		}
		return
	}
	t.Fatal("no goal unit")
}

// A unit that builds on others and is otherwise independent gets the board
// as finished, so it sees its inputs' findings (R28); its prompt still
// follows the unit's own peers setting.
func TestUnitAgentBoardPeers(t *testing.T) {
	r := newRunner(t, peersSpec, newFakePool(), 4, 2)
	for _, c := range []struct {
		peers string
		needs []string
		want  string
	}{
		{PeersIndependent, []string{"a"}, PeersFinished},
		{"", []string{"a"}, PeersFinished},
		{PeersIndependent, nil, PeersIndependent},
		{PeersHeadlines, []string{"a"}, PeersHeadlines},
		{PeersRead, []string{"a"}, PeersRead},
	} {
		u := Unit{ID: "u", Goal: "g", Peers: c.peers, Needs: c.needs}
		if a := r.UnitAgent(u, 1, LocalBox, nil); a.Peers != c.want {
			t.Errorf("peers %q needs %v: agent Peers = %q, want %q", c.peers, c.needs, a.Peers, c.want)
		}
	}
}
