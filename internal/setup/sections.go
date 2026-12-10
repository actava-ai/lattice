package setup

import (
	"fmt"
	"slices"
)

// sections are the groups a whole run's questions are shown under, in
// order; each is a rail divider with its place in the run.
var sections = []string{"Checks", "Agents", "Permissions", "Campaigns", "Accounts", "Review"}

// mayRun says whether a section not reached yet can still have a
// question, from the answers so far.
func (r *runner) mayRun(sec string) bool {
	switch sec {
	case "Agents":
		return r.asksAgents() || len(r.profileChoices()) > 1
	case "Campaigns":
		return r.full
	case "Accounts":
		return r.full && (r.ans.campaigns == "" || r.asksAccounts())
	}
	return true
}

// count fixes the sections this run counts when its first divider shows,
// so the total never changes: a section that drops out later (Accounts
// once campaigns are left for later) shows as skipped in its place.
func (r *runner) count() {
	if r.counted != nil {
		return
	}
	r.counted = []string{}
	for _, s := range sections {
		if r.mayRun(s) {
			r.counted = append(r.counted, s)
		}
	}
}

// place is sec's place among the sections counted, and their number.
func (r *runner) place(sec string) (i, n int) {
	i = slices.Index(r.counted, sec) + 1
	return i, max(len(r.counted), i)
}

// enter shows sec's divider when the run moves into it, after a skipped
// line for each counted section before it the run passed by; a single
// step (lattice setup <step>) shows none.
func (r *runner) enter(sec string) {
	if r.single || sec == "" || sec == r.sec {
		return
	}
	if r.seen == nil {
		r.seen = map[string]bool{}
	}
	r.count()
	r.passBy(slices.Index(sections, sec))
	r.sec = sec
	i, n := r.place(sec)
	if i == 0 { // not counted: it joins the run at the end
		r.counted = append(r.counted, sec)
		i, n = r.place(sec)
	}
	r.seen[sec] = true
	r.space()
	r.say(r.st.section(sec, i, n, r.width()))
}

// passBy shows each counted section before sections[at] that the run did
// not enter as one collapsed line: `◇  Accounts 5/6 · skipped: why`.
func (r *runner) passBy(at int) {
	for _, s := range sections[:max(at, 0)] {
		if !slices.Contains(r.counted, s) || r.seen[s] {
			continue
		}
		r.seen[s] = true
		i, n := r.place(s)
		r.space()
		r.say(r.st.skippedSection(s, fmt.Sprintf("%d/%d", i, n), r.skipWhy(s)))
	}
}

// skip shows sec as skipped when the run ends without entering it (the
// review, with nothing to write).
func (r *runner) skip(sec string) {
	if r.single || r.counted == nil {
		return
	}
	r.passBy(slices.Index(sections, sec) + 1)
}

// skipWhy is why the run passed a counted section by.
func (r *runner) skipWhy(sec string) string {
	switch {
	case sec == "Accounts" && r.ans.campaigns == "later":
		return "campaigns are off"
	case sec == "Accounts":
		return "no campaign pool yet"
	case sec == "Review":
		return "nothing to change"
	}
	return "nothing to ask"
}
