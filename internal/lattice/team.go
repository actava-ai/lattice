package lattice

import (
	"fmt"
	"sort"
	"strings"

	"github.com/actava-ai/lattice/internal/acphost"
	"github.com/actava-ai/lattice/internal/board"
	"github.com/actava-ai/lattice/internal/logx"
)

// Result is what a team action did to one member.
type Result struct {
	Agent string
	OK    bool
	Note  string // why it was skipped, or how a send was delivered
}

// FormatResults renders results as one line: "sent: a1, a2 (steered); skipped: a3 (not running)".
func FormatResults(verb string, rs []Result) string {
	var ok, skip []string
	for _, r := range rs {
		switch {
		case r.OK && r.Note != "" && r.Note != DeliveryWord(acphost.DeliverySent):
			ok = append(ok, r.Agent+" ("+r.Note+")")
		case r.OK:
			ok = append(ok, r.Agent)
		default:
			skip = append(skip, r.Agent+" ("+r.Note+")")
		}
	}
	if len(ok) == 0 && len(skip) == 0 {
		return "team has no members"
	}
	var parts []string
	if len(ok) > 0 {
		parts = append(parts, verb+": "+strings.Join(ok, ", "))
	}
	if len(skip) > 0 {
		parts = append(parts, "skipped: "+strings.Join(skip, ", "))
	}
	return strings.Join(parts, "; ")
}

// livePanes maps agent name to its pane id, skipping panes whose process exited.
func (f *Lattice) livePanes() map[string]string {
	out := map[string]string{}
	ps, _ := f.T.ListPanes("")
	for _, p := range ps {
		if p.Agent != "" && !p.Dead {
			out[p.Agent] = p.ID
		}
	}
	return out
}

// TeamMember is one member in a listing.
type TeamMember struct {
	Name    string `json:"name"`
	Running bool   `json:"running"`
}

// TeamRow is one team in a listing.
type TeamRow struct {
	Name    string       `json:"name"`
	Color   string       `json:"color"`
	Members []TeamMember `json:"members"`
}

// TeamList returns every team, sorted, with running members marked.
func (f *Lattice) TeamList() []TeamRow {
	live := f.livePanes()
	tf := f.Teams.Load()
	out := []TeamRow{}
	for _, n := range tf.Names() {
		t := tf.Teams[n]
		r := TeamRow{Name: n, Color: t.Color, Members: []TeamMember{}}
		for _, m := range t.Members {
			_, ok := live[m]
			r.Members = append(r.Members, TeamMember{Name: m, Running: ok})
		}
		out = append(out, r)
	}
	return out
}

// TeamSend steers text to every running member (Steer).
// Unless confirmed, a member on a prompt is skipped: Enter would answer it.
func (f *Lattice) TeamSend(team, text string, confirmed bool) ([]Result, error) {
	ms, err := f.Teams.Members(team)
	if err != nil {
		return nil, err
	}
	live := f.livePanes()
	var rs []Result
	for _, m := range ms {
		_, ok := live[m]
		if !ok {
			rs = append(rs, Result{m, false, "not running"})
			continue
		}
		if !confirmed {
			if w, err := f.Prompting(m); err != nil || w != "" {
				if w != "" {
					f.Intervene(m, board.KindConfirmRefused, "team_send")
				}
				rs = append(rs, Result{m, false, waitingNote(w, err)})
				continue
			}
		}
		if r, code := f.SendBlock(m, true); r != "" {
			f.Intervene(m, board.KindSendRefused, code)
			rs = append(rs, Result{m, false, "not sent: " + r + "; lattice_send name=" + m + " force=true types it anyway"})
			continue
		}
		d, err := f.Steer(m, text)
		if err != nil {
			rs = append(rs, Result{m, false, err.Error()})
			continue
		}
		f.Intervene(m, board.KindDeliver, d)
		rs = append(rs, Result{Agent: m, OK: true, Note: DeliveryWord(d)})
	}
	logx.For("lattice").Info("team send", "team", team, "bytes", len(text), "members", len(ms))
	return rs, nil
}

// TeamClose closes every member on the board. The team stays (empty).
func (f *Lattice) TeamClose(team string) ([]Result, error) {
	ms, err := f.Teams.Members(team)
	if err != nil {
		return nil, err
	}
	onBoard := f.Store.Load().Agents
	var rs []Result
	for _, m := range ms {
		if _, ok := onBoard[m]; !ok {
			rs = append(rs, Result{m, false, "not on the board"})
			continue
		}
		if err := f.Close(m); err != nil {
			rs = append(rs, Result{m, false, err.Error()})
			continue
		}
		rs = append(rs, Result{Agent: m, OK: true})
	}
	return rs, nil
}

// MovedNote describes agents Add moved from another team ("" if none).
func MovedNote(moved map[string]string) string {
	if len(moved) == 0 {
		return ""
	}
	var ns []string
	for a, from := range moved {
		ns = append(ns, fmt.Sprintf("%s from %s", a, from))
	}
	sort.Strings(ns)
	return " (moved " + strings.Join(ns, ", ") + ")"
}
