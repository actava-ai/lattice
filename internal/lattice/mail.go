package lattice

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/actava-ai/lattice/internal/acphost"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/mail"
	"github.com/actava-ai/lattice/internal/prefs"
	"github.com/actava-ai/lattice/internal/status"
	"github.com/actava-ai/lattice/internal/supervisor"
	"github.com/actava-ai/lattice/internal/worktree"
)

// ErrNotAgent is returned when the caller isn't a lattice agent.
var ErrNotAgent = fmt.Errorf("not a lattice agent (run inside a lattice pane or pass --as NAME)")

// Mail returns the mailbox store under <home>/mail, with the
// agent_mail policy wired in as implicit access.
func (f *Lattice) Mail() *mail.Store {
	m := mail.New(filepath.Join(f.Home, "mail"))
	repos := map[string]string{} // dir -> git common dir, per store
	policy := f.MailPolicy()
	m.Implicit = func(a, b string) bool {
		if mail.IsAdmiralBox(a) || mail.IsAdmiralBox(b) {
			// Admirals reach each other freely only under open.
			return a != b && mail.IsAdmiralBox(a) && mail.IsAdmiralBox(b) && policy == prefs.MailOpen
		}
		return f.mailReason(policy, a, b, repos) != ""
	}
	m.Hint = func(from, to string) string { return f.mailHint(policy, from, to, repos) }
	m.Peers = func(a string) []string {
		var out []string
		if mail.IsAdmiralBox(a) {
			for _, b := range f.AdmiralBoxes() {
				if b != mail.BoxOf(mail.AdmiralOf(a)) {
					out = append(out, b)
				}
			}
			return out
		}
		for _, ag := range f.Store.Load().Sorted() {
			if ag.Name != a {
				out = append(out, ag.Name)
			}
		}
		return out
	}
	return m
}

// MailPolicy is the effective agent_mail setting: team, open or ask. It
// rereads config.toml, so a long-running agent MCP server sees a change; a
// file that no longer parses keeps the value loaded at start.
func (f *Lattice) MailPolicy() string {
	if p, err := prefs.Load(); err == nil {
		return p.AgentMail()
	}
	return f.Prefs.AgentMail()
}

// mailReason says why a and b may message without a grant: "open" (policy),
// "team" (same team), "repo" (same repo, neither in a team) or "lead" (same
// repo, one of them leads a squad); "" = they must ask. Other agents in
// different teams, or one in a team and one not, ask under the team policy:
// teams can be different clients. A lead stays reachable so a
// hand-off need not go through the user, while its members stay private.
func (f *Lattice) mailReason(policy, a, b string, repos map[string]string) string {
	ag := f.Store.Load().Agents
	x, okA := ag[a]
	y, okB := ag[b]
	if !okA || !okB || a == b {
		return ""
	}
	// A leader and its own agents, and two agents of one squad, always
	// reach each other: the hierarchy is the grant.
	if f.SameSquad(a, b) {
		return "squad"
	}
	switch policy {
	case prefs.MailOpen:
		return "open"
	case prefs.MailAsk:
		return ""
	}
	var ta, tb string
	if f.Teams != nil {
		ta, _ = f.Teams.Of(a)
		tb, _ = f.Teams.Of(b)
	}
	if ta != "" && ta == tb {
		return "team"
	}
	if ra, rb := repoOf(x.Dir, repos), repoOf(y.Dir, repos); ra != "" && ra == rb {
		switch {
		case ta == "" && tb == "":
			return "repo"
		case x.Leader || y.Leader:
			return "lead"
		}
	}
	return ""
}

func repoOf(dir string, cache map[string]string) string {
	if dir == "" {
		return ""
	}
	if r, ok := cache[dir]; ok {
		return r
	}
	r, _ := worktree.CommonDir(dir)
	cache[dir] = r
	return r
}

// Whoami returns the agent the caller runs as: override when set, else the
// @lattice_agent tag of $TMUX_PANE on this lattice's tmux server ("" if none).
func (f *Lattice) Whoami(override string) string {
	if override != "" {
		return override
	}
	pane := os.Getenv("TMUX_PANE")
	if pane == "" {
		return ""
	}
	// $TMUX is "<socket path>,<pid>,<session>": a pane id from another tmux
	// server would name an unrelated pane here.
	if sock, _, _ := strings.Cut(os.Getenv("TMUX"), ","); sock == "" || sock != f.T.SocketPath() {
		return ""
	}
	name, err := f.T.Run("display-message", "-p", "-t", pane, "#{@lattice_agent}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(name)
}

// Identity is Whoami, but inside an agent pane an override must name that
// same agent: one agent can't act as another by passing --as/--agent.
func (f *Lattice) Identity(override string) (string, error) {
	pane := f.Whoami("")
	if override != "" && pane != "" && override != pane {
		return "", fmt.Errorf("this pane is agent %q; it can't act as %q", pane, override)
	}
	if override != "" {
		return override, nil
	}
	return pane, nil
}

// UserOnly refuses user-side decisions (lattice access grant/deny/revoke) from
// inside an agent pane, so an agent can't grant itself as "user".
func (f *Lattice) UserOnly() error {
	if me := f.Whoami(""); me != "" {
		return fmt.Errorf("lattice access is for the user (this pane is agent %q); agents use lattice mail request/grant/deny/revoke", me)
	}
	return nil
}

// Me resolves the caller and checks it is on the board.
func (f *Lattice) Me(override string) (string, error) {
	me, err := f.Identity(override)
	if err != nil {
		return "", err
	}
	if me == "" {
		return "", ErrNotAgent
	}
	return me, f.onBoard(me)
}

func (f *Lattice) onBoard(names ...string) error {
	b := f.Store.Load()
	for _, n := range names {
		if mail.IsAdmiralBox(n) { // an admiral is not on the board: it is registered
			if !supervisor.Exists(f.Home, mail.AdmiralOf(n)) {
				return fmt.Errorf("no admiral %q", mail.AdmiralOf(n))
			}
			continue
		}
		if _, ok := b.Agents[n]; !ok {
			return fmt.Errorf("no agent %q", n)
		}
	}
	return nil
}

// Peer is one row of MailAgents.
type Peer struct {
	Name, Profile, Status, Dir string
	// Access: none, granted, denied, pending (you asked), pending (asks
	// you), or free (squad|team|repo|lead|open) for implicit access.
	Access string
}

// MailAgents lists the other agents on the board with my access state.
func (f *Lattice) MailAgents(me string) []Peer {
	m := f.Mail()
	repos := map[string]string{}
	policy := f.MailPolicy()
	var out []Peer
	for _, a := range f.Store.Load().Sorted() {
		if a.Name == me {
			continue
		}
		acc := "none"
		p, ok := m.PairOf(me, a.Name)
		if ok {
			acc = p.State
			if p.State == mail.Pending {
				acc = "pending (asks you)"
				if p.RequestedBy == me {
					acc = "pending (you asked)"
				}
			}
		}
		if !ok || p.State == mail.Pending {
			if r := f.mailReason(policy, me, a.Name, repos); r != "" {
				acc = "free (" + r + ")"
			}
		}
		out = append(out, Peer{Name: a.Name, Profile: a.Profile, Status: a.Status, Dir: a.Dir, Access: acc})
	}
	return out
}

// MailRequest asks for access to another agent on the board.
func (f *Lattice) MailRequest(me, to, reason string) (string, error) {
	if err := f.onBoard(me, to); err != nil {
		return "", err
	}
	st, err := f.Mail().Request(me, to, reason)
	if err == nil {
		f.nudge(me, to)
		f.announceAdmiral(me, to)
	}
	return st, err
}

// MailSend messages one agent or "*" (every peer I may message), with the
// default for needs-action: an ask to one agent wakes it, a broadcast is FYI.
func (f *Lattice) MailSend(me, to, text string) ([]string, error) {
	return f.MailSendAs(me, to, text, NeedsAction(to))
}

// NeedsAction is the default of lattice_msg_send's needs_action: true
// for a message to one agent, false for a "*" broadcast.
func NeedsAction(to string) bool { return to != "*" }

// MailSendAs messages one agent or "*". Mail that needs action nudges idle
// recipients; FYI mail is only queued: idle, done and parked agents see it on
// their next turn as the "(N unread)" note on any lattice tool result, so it
// never pays for a cold wake. Admiral boxes are woken either way.
func (f *Lattice) MailSendAs(me, to, text string, act bool) ([]string, error) {
	if to == "*" {
		if err := f.onBoard(me); err != nil {
			return nil, err
		}
	} else if err := f.onBoard(me, to); err != nil {
		return nil, err
	}
	rcpt, err := f.Mail().SendAs(me, to, text, !act)
	if err != nil {
		return nil, err
	}
	if act {
		f.nudge(me, rcpt...)
	} else {
		logx.For("mail").Info("queued FYI, no wake", "from", me, "recipients", len(rcpt))
	}
	f.announceAdmiral(me, rcpt...)
	return rcpt, nil
}

// AccessDecide is the user's grant/deny/revoke of a pair. Granting needs
// both agents on the board.
func (f *Lattice) AccessDecide(a, b, action string) error {
	if action == "grant" {
		if err := f.onBoard(a, b); err != nil {
			return err
		}
	}
	return f.Mail().Decide(a, b, action)
}

// nudge types one line into each idle recipient's pane, once per unread batch.
func (f *Lattice) nudge(from string, to ...string) {
	log := logx.For("mail")
	ag := f.Store.Load().Agents
	for _, r := range to {
		a, ok := ag[r]
		if !ok || a.Status != string(status.Idle) {
			continue
		}
		pane := f.paneOf(r)
		if pane == "" {
			continue
		}
		n, ok, err := f.Mail().ClaimNudge(r)
		if err != nil || !ok {
			continue
		}
		if a.ACP() {
			_, err = f.acpCall(r, acphost.Request{Op: acphost.OpPrompt, Text: NudgeLine(n, from)})
		} else {
			err = f.paste(pane, NudgeLine(n, from))
		}
		if err != nil {
			log.Warn("nudge failed", "agent", r, "err", err)
			continue
		}
		log.Info("nudged", "agent", r, "from", from, "unread", n)
	}
}

func (f *Lattice) paste(pane, text string) error {
	if f.Paste != nil {
		return f.Paste(pane, text)
	}
	return f.T.Paste(pane, text, true)
}

// NudgeLine is the line typed into an idle recipient's pane.
func NudgeLine(n int, from string) string {
	if n == 1 {
		return fmt.Sprintf("[lattice] 1 new message from %s. Read it with lattice_inbox (or: lattice mail inbox)", from)
	}
	return fmt.Sprintf("[lattice] %d new messages, the latest from %s. Read them with lattice_inbox (or: lattice mail inbox)", n, from)
}

// forgetMail revokes every grant of a closed agent; the mailbox stays.
func (f *Lattice) forgetMail(name string) {
	if err := f.Mail().ForgetAgent(name); err != nil {
		logx.For("mail").Warn("forget failed", "agent", name, "err", err)
	}
}
