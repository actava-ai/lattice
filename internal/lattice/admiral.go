package lattice

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/theme"

	"github.com/actava-ai/lattice/internal/board"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/mail"
	"github.com/actava-ai/lattice/internal/status"
	"github.com/actava-ai/lattice/internal/supervisor"
	"github.com/actava-ai/lattice/internal/todo"

	"github.com/actava-ai/lattice/internal/tmux"
)

// Several admirals on one lattice. The board's
// Agent.Admiral says who owns an agent ("" = main); an admiral's mailbox is
// mail/admiral (main) or mail/admiral.<name>.

// BadgeByOption holds the per-admiral split of the unread-report badge; it
// is set only while more than one admiral exists.
const BadgeByOption = "@lattice_reports_by"

// AdmiralNames is main followed by the registered admirals.
func (f *Lattice) AdmiralNames() []string { return supervisor.Names(f.Home) }

// AdmiralBoxes is the mailbox of every admiral, main first.
func (f *Lattice) AdmiralBoxes() []string {
	var out []string
	for _, n := range f.AdmiralNames() {
		out = append(out, mail.BoxOf(n))
	}
	return out
}

func (f *Lattice) isAdmiralBox(box string) bool {
	return slices.Contains(f.AdmiralBoxes(), box)
}

// OwnerOf is the admiral that owns an agent: "main" when the agent has no
// owner, is unknown, or its admiral has been closed.
func (f *Lattice) OwnerOf(agent string) string {
	a, ok := f.Store.Load().Agents[agent]
	if !ok {
		return board.Main
	}
	return f.liveOwner(a.Owner())
}

// liveOwner is o, or main when admiral o is gone.
func (f *Lattice) liveOwner(o string) string {
	if supervisor.Exists(f.Home, o) {
		return o
	}
	return board.Main
}

// AdmiralBoxOf is the mailbox an agent's reports go to when it has no leader.
func (f *Lattice) AdmiralBoxOf(agent string) string { return mail.BoxOf(f.OwnerOf(agent)) }

// ReportBox is where an agent's report is filed: its leader's box, else its
// owner's admiral box.
func (f *Lattice) ReportBox(name string) string {
	if up := f.ReportsTo(name); up != "" {
		return up
	}
	return f.AdmiralBoxOf(name)
}

// UnreadBy counts unread reports per admiral name.
func (f *Lattice) UnreadBy() map[string]int {
	out := map[string]int{}
	for _, n := range f.AdmiralNames() {
		c := 0
		for _, m := range f.Mail().Peek(mail.BoxOf(n)) {
			if m.Kind == mail.KindReport {
				c++
			}
		}
		out[n] = c
	}
	return out
}

// BadgeBy is the split badge " ● main 1 · print 2 ": admirals with nothing
// unread are left out, and "" is returned for one admiral or no unread.
func (f *Lattice) BadgeBy() string {
	names := f.AdmiralNames()
	if len(names) < 2 {
		return ""
	}
	by := f.UnreadBy()
	var parts []string
	for _, n := range names {
		if by[n] > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", n, by[n]))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return " ● " + strings.Join(parts, " · ") + " "
}

// ErrOtherAdmiral is the refusal for a write on another admiral's agent.
func ErrOtherAdmiral(agent, owner string) error {
	return fmt.Errorf("%s belongs to admiral %s; ask for it with lattice_handover_request name=%s, or ask the user", agent, owner, agent)
}

// RequestHandover mails agent's owning admiral that admiral me asks for it.
// It needs no access grant and moves nothing: the owner
// approves with lattice_handover, or the user does. It returns the owner.
func (f *Lattice) RequestHandover(me, agent string) (string, error) {
	if me == "" {
		me = board.Main
	}
	a, ok := f.Store.Load().Agents[agent]
	if !ok {
		return "", fmt.Errorf("no agent %q", agent)
	}
	if a.LeadBy != "" {
		return "", fmt.Errorf("%s is in %s's squad: ask for the leader", agent, a.LeadBy)
	}
	owner := f.OwnerOf(agent)
	if owner == me {
		return "", fmt.Errorf("%s is already yours", agent)
	}
	text := fmt.Sprintf("admiral %s asks for %s; approve with lattice_handover %s to=%s", me, agent, agent, me)
	if _, err := f.Mail().Notice(mail.BoxOf(me), mail.BoxOf(owner), mail.KindHandover, text); err != nil {
		return "", err
	}
	f.announceAdmiral(mail.BoxOf(me), mail.BoxOf(owner))
	logx.For("lattice").Info("handover requested", "agent", agent, "owner", owner, "by", me)
	return owner, nil
}

// CheckScope refuses admiral me acting on an agent another admiral owns.
// me "" or "main" is main.
func (f *Lattice) CheckScope(me, agent string) error {
	b := f.Store.Load()
	var own string
	if a, ok := b.Agents[agent]; ok {
		own = f.liveOwner(a.Owner())
	} else if c, ok := b.ClosedRecord(agent, time.Now()); ok {
		own = f.liveOwner(c.Agent.Owner()) // only its owner may resume it
	} else {
		return nil // the caller's own "no agent" error is clearer
	}
	mine := me
	if mine == "" {
		mine = board.Main
	}
	if own != mine {
		return ErrOtherAdmiral(agent, own)
	}
	return nil
}

// Give hands an agent (and, for a leader, its squad) to another admiral.
// Their unread reports move with them; when none of the agent's own did
// (the giver had read them), its newest report is copied, so the receiver
// always learns where the agent stands. The receiver gets a handover notice
// with note, the giver's words, in its inbox without an access grant, a
// note becomes an open ask for it, and it is woken once. It
// returns how many reports the receiver got. from "" skips the owner check
// (the user's hand-over).
func (f *Lattice) Give(from, agent, to, note string) (int, error) {
	if !supervisor.Exists(f.Home, to) {
		return 0, fmt.Errorf("no admiral %q (lattice admiral ls)", to)
	}
	b := f.Store.Load()
	a, ok := b.Agents[agent]
	if !ok {
		return 0, fmt.Errorf("no agent %q", agent)
	}
	if a.LeadBy != "" {
		return 0, fmt.Errorf("%s is in %s's squad: hand over the leader", agent, a.LeadBy)
	}
	if from != "" && f.OwnerOf(agent) != from {
		return 0, ErrOtherAdmiral(agent, f.OwnerOf(agent))
	}
	old := f.OwnerOf(agent)
	if old == to || (old == board.Main && to == "") {
		return 0, fmt.Errorf("%s already belongs to %s", agent, to)
	}
	set := map[string]bool{agent: true}
	for _, m := range squadOf(b, agent) {
		set[m.Name] = true
	}
	if err := f.Store.Update(func(bd *board.Board) error {
		for n := range set {
			if x, ok := bd.Agents[n]; ok {
				x.SetOwner(to)
			}
		}
		return nil
	}); err != nil {
		return 0, err
	}
	reports := f.carryReports(mail.BoxOf(old), mail.BoxOf(to), agent, set)
	f.handoverNotice(from, old, to, agent, strings.TrimSpace(note), reports)
	logx.For("lattice").Info("agent handed over", "agent", agent, "from", old, "to", to, "reports", len(reports), "note", note != "")
	return len(reports), nil
}

// carryReports moves the unread reports of set from one admiral box to
// another and, when none is agent's own, copies agent's newest report.
func (f *Lattice) carryReports(from, to, agent string, set map[string]bool) []mail.Msg {
	moved, err := f.Mail().MoveReports(from, to, func(s string) bool { return set[s] })
	if err != nil {
		logx.For("lattice").Error("reports not moved", "from", from, "to", to, "err", err)
	}
	if slices.ContainsFunc(moved, func(m mail.Msg) bool { return m.From == agent }) {
		return moved
	}
	m, ok, err := f.Mail().CopyLatestReport(from, to, agent)
	if err != nil {
		logx.For("lattice").Error("latest report not copied", "agent", agent, "to", to, "err", err)
	}
	if ok {
		moved = append(moved, m)
	}
	return moved
}

// handoverNotice puts the handover in the receiver's inbox (no access grant
// needed, like a handover request), records a note as an open ask
// for the receiver, and wakes it once.
func (f *Lattice) handoverNotice(by, old, to, agent, note string, reports []mail.Msg) {
	who, noteBy := "admiral "+old, old
	if by == "" {
		who, noteBy = "the user (from admiral "+old+")", "the user"
	}
	text := fmt.Sprintf("%s handed you %s.", who, agent)
	if n := len(reports); n > 0 {
		last := reports[n-1]
		text += fmt.Sprintf(" %d report(s) came with it, latest from %s: %s (lattice_reports has the full text).", n, last.From, mail.FoldSummary(last.Text))
	}
	if ag, ok := f.Store.Load().Agents[agent]; ok && ag.OpenAsk() {
		text += fmt.Sprintf(" %s is waiting on an answer: lattice_answer or lattice_send.", agent)
	}
	if note != "" {
		text += fmt.Sprintf(" Note from %s: %s", noteBy, note)
		if _, _, err := f.AddItem(to, todo.Ask, fmt.Sprintf("%s (handover of %s, note from %s)", mail.FoldSummary(note), agent, noteBy), agent, ""); err != nil {
			logx.For("lattice").Error("handover note not added as open ask", "agent", agent, "to", to, "err", err)
		}
	}
	toBox := mail.BoxOf(to)
	id, err := f.Mail().Notice(mail.BoxOf(old), toBox, mail.KindHandover, text)
	if err != nil {
		logx.For("lattice").Error("handover notice not delivered", "agent", agent, "to", to, "err", err)
		return
	}
	// "message", not a report state: the wake line then points at lattice_inbox.
	f.wakeBox(toBox, id, noteBy, "message", fmt.Sprintf("[lattice] %s handed you %s. Read the handover with lattice_inbox, reports with lattice_reports.", noteBy, agent))
}

// moveReports re-files unread reports from one admiral box to another and
// wakes the receiver once.
func (f *Lattice) moveReports(from, to string, who func(string) bool, why string) int {
	moved, err := f.Mail().MoveReports(from, to, who)
	if err != nil {
		logx.For("lattice").Error("reports not moved", "from", from, "to", to, "err", err)
		return 0
	}
	if len(moved) == 0 {
		return 0
	}
	last := moved[len(moved)-1]
	state, _, _ := strings.Cut(last.Text, ": ")
	f.wakeBox(to, last.ID, last.From, state, fmt.Sprintf("[lattice] %s (%d unread). Full text: call lattice_reports.", why, len(moved)))
	return len(moved)
}

// CloseAdmiral returns a closed admiral's agents and unread reports to main
// and drops it from the registry. The caller closes its pane.
func (f *Lattice) CloseAdmiral(name string) (agents, reports int, err error) {
	if name == "" || name == board.Main {
		return 0, 0, fmt.Errorf("main cannot be closed")
	}
	if !supervisor.Exists(f.Home, name) {
		return 0, 0, fmt.Errorf("no admiral %q", name)
	}
	err = f.Store.Update(func(bd *board.Board) error {
		for _, a := range bd.Agents {
			if a.Owner() == name {
				a.SetOwner(board.Main)
				agents++
			}
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	reports = f.moveReports(mail.BoxOf(name), mail.Admiral, nil, fmt.Sprintf("admiral %s closed and handed back its agents", name))
	return agents, reports, supervisor.Remove(f.Home, name)
}

// AdmiralAgents lists an admiral's agents, sorted by name.
func (f *Lattice) AdmiralAgents(name string) []string {
	var out []string
	for _, a := range f.Store.Load().Agents {
		if f.OwnerOf(a.Name) == name {
			out = append(out, a.Name)
		}
	}
	sort.Strings(out)
	return out
}

// unreadFor is what an inbox's wake queue is pruned against: an admiral
// wakes for reports and for mail, anyone else for what Peek holds.
func (f *Lattice) unreadFor(box string) []mail.Msg {
	if mail.IsAdmiralBox(box) {
		return f.Mail().PeekAll(box)
	}
	return f.Mail().Peek(box)
}

// admiralView reads one admiral's pane: the @lattice_admiral-tagged sup pane.
func (f *Lattice) admiralView(name string) AdmiralView {
	if name == board.Main && f.SupPane != nil {
		return f.SupPane()
	}
	if name != board.Main && f.AdmiralPane != nil {
		return f.AdmiralPane(name)
	}
	pane, err := supervisor.FindPaneOf(f.T, Session+":main", name)
	if err != nil {
		return AdmiralView{}
	}
	prof := supervisor.CurrentOf(f.Home, f.T, Session+":main", name).Profile
	if prof == "" {
		prof = "copilot"
	}
	set := prof
	if p, ok := f.Profiles[prof]; ok && p.Patterns != "" {
		set = p.Patterns
	}
	text, err := f.T.Capture(pane, 0)
	if err != nil {
		return AdmiralView{Pane: pane}
	}
	ps := f.Patterns[set]
	st, ok := ps.Detect(text)
	in, box := ps.InputBox(text)
	return AdmiralView{Pane: pane, Idle: ok && st == status.Idle, Box: box, Input: in}
}

// AdmiralMsgLine is the wake line for mail from another admiral.
func AdmiralMsgLine(from string) string {
	return fmt.Sprintf("[lattice] message from admiral %s. Read it with lattice_inbox.", from)
}

// announceAdmiral queues a wake for a message or access mail that landed in
// an admiral's box. It uses the guarded wake path, never a bare paste.
func (f *Lattice) announceAdmiral(fromBox string, to ...string) {
	for _, box := range to {
		if !mail.IsAdmiralBox(box) {
			continue
		}
		ms := f.Mail().PeekAll(box)
		if len(ms) == 0 {
			continue
		}
		last := ms[len(ms)-1]
		f.wakeBox(box, last.ID, mail.AdmiralOf(fromBox), "message", AdmiralMsgLine(mail.AdmiralOf(fromBox)))
	}
}

// AdmiralPeers lists the other admirals with me's access state (box names
// as Name's mailbox): free under agent_mail = open, else granted, pending
// or none.
func (f *Lattice) AdmiralPeers(me string) []Peer {
	m := f.Mail()
	mine := mail.BoxOf(me)
	var out []Peer
	for _, n := range f.AdmiralNames() {
		box := mail.BoxOf(n)
		if box == mine {
			continue
		}
		acc := "none"
		p, ok := m.PairOf(mine, box)
		if ok {
			acc = p.State
			if p.State == mail.Pending {
				acc = "pending (asks you)"
				if p.RequestedBy == mine {
					acc = "pending (you asked)"
				}
			}
		}
		if (!ok || p.State == mail.Pending) && m.Implicit(mine, box) {
			acc = "free (open)"
		}
		prof := supervisor.LoadChoiceOf(f.Home, n)
		if a, ok := supervisor.Find(f.Home, n); ok && a.Profile != "" {
			prof = a.Profile
		}
		out = append(out, Peer{Name: n, Profile: prof, Access: acc})
	}
	return out
}

// MailRespond is an admiral granting or denying another admiral's pending
// request, with the other side woken to read the answer.
func (f *Lattice) MailRespond(me, from string, grant bool) error {
	if err := f.Mail().Respond(me, from, grant); err != nil {
		return err
	}
	f.announceAdmiral(me, from)
	return nil
}

// MailRevoke ends the access between two admirals and wakes the other side.
func (f *Lattice) MailRevoke(me, other string) error {
	if err := f.Mail().Revoke(me, other); err != nil {
		return err
	}
	f.announceAdmiral(me, other)
	return nil
}

// oneLine keeps an option value to one snapshot field: no tab, no newline.
func oneLine(s string) string { return strings.NewReplacer("\t", " ", "\n", " ").Replace(s) }

// MultiOption is the global tmux option that is "1" while the lattice has more
// than one admiral: borders and the badge only name admirals then.
const MultiOption = "@lattice_multi"

// syncAdmiralPanes tags every admiral pane with its name, colour and unread
// report count for the pane border. Only changes reach tmux.
// snap, when not nil, is this pass's tmux snapshot: the panes and their
// current values come from it.
func (f *Lattice) syncAdmiralPanes(snap *tmux.Snapshot) {
	var panes []tmux.PaneInfo
	if snap != nil {
		panes = snap.PanesOf(Session + ":main")
	} else {
		var err error
		if panes, err = f.T.PanesOf(Session + ":main"); err != nil {
			return
		}
	}
	by := f.UnreadBy()
	extra := extAdmiralBadge(f)
	for _, p := range panes {
		if p.Role != "sup" {
			continue
		}
		name := p.Admiral
		if name == "" {
			name = board.Main
		}
		want := map[string]string{
			"@lattice_admiral_name":   name,
			"@lattice_admiral_color":  theme.AdmiralColor(supervisor.Slot(f.Home, name)),
			"@lattice_admiral_unread": "",
			"@lattice_admiral_ext":    oneLine(extra[name]),
		}
		if by[name] > 0 {
			want["@lattice_admiral_unread"] = fmt.Sprint(by[name])
		}
		for k, v := range want {
			have, ok := snap.PaneOption(p.ID, k)
			if !ok {
				have = f.T.PaneOption(p.ID, k)
			}
			if have == v {
				continue
			}
			if v == "" {
				f.T.UnsetPaneOption(p.ID, k)
			} else {
				f.T.SetPaneOption(p.ID, k, v)
			}
		}
	}
}
