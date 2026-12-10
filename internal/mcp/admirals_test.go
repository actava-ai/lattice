package mcp

import (
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/board"
	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/mail"
	"github.com/actava-ai/lattice/internal/supervisor"
)

func admiralHome(t *testing.T) *lattice.Lattice {
	t.Helper()
	f := squadHome(t)
	if _, err := supervisor.Add(f.Home, "print", "", 3); err != nil {
		t.Fatal(err)
	}
	f.Store.Update(func(b *board.Board) error {
		b.Agents["p1"] = &board.Agent{Name: "p1", Profile: "fake", Dir: f.Home, Admiral: "print"}
		return nil
	})
	return f
}

// Main is refused writes on print's agent; reads still work. Without
// --admiral the server is main.
func TestAdmiralScopeRefusal(t *testing.T) {
	f := admiralHome(t)
	main := startRPC(t, NewAdmiral(f, ""))
	if msg, isErr := main.tool("lattice_close", map[string]any{"name": "p1", "confirmed": true}); !isErr || !strings.Contains(msg, "belongs to admiral print") {
		t.Fatalf("close: %q %v", msg, isErr)
	}
	if msg, isErr := main.tool("lattice_send", map[string]any{"name": "p1", "text": "x"}); !isErr || !strings.Contains(msg, "belongs to admiral print") {
		t.Fatalf("send: %q %v", msg, isErr)
	}
	if msg, _ := main.tool("lattice_status", nil); !strings.Contains(msg, "p1") {
		t.Fatalf("status hides p1: %q", msg)
	}
	if _, isErr := main.tool("lattice_handover", map[string]any{"name": "p1", "to": "main"}); !isErr {
		t.Fatal("main handed over print's agent")
	}
	// Giving away your own agent needs no confirmation.
	printAdm := startRPC(t, NewAdmiral(f, "print"))
	if msg, isErr := printAdm.tool("lattice_handover", map[string]any{"name": "p1", "to": "main"}); isErr {
		t.Fatalf("print could not give p1: %q", msg)
	}
	if got := f.Store.Load().Agents["p1"].Admiral; got != "" && got != board.Main {
		t.Fatalf("p1 still owned by %q", got)
	}
	if NewAdmiral(f, "").Me() != board.Main || NewAdmiral(f, "print").Me() != "print" {
		t.Fatal("identity")
	}
}

// lattice_reports leaves messages unread; lattice_inbox leaves reports unread.
func TestAdmiralSeparateReadMarks(t *testing.T) {
	f := admiralHome(t)
	st := f.Mail()
	if _, err := st.ReportTo("p1", "admiral.print", "done", "r1"); err != nil {
		t.Fatal(err)
	}
	if err := f.AccessDecide(mail.Admiral, "admiral.print", "grant"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Send(mail.Admiral, "admiral.print", "hello"); err != nil {
		t.Fatal(err)
	}
	pr := startRPC(t, NewAdmiral(f, "print"))
	if msg, _ := pr.tool("lattice_reports", nil); !strings.Contains(msg, "r1") {
		t.Fatalf("reports: %q", msg)
	}
	if len(st.PeekMsgs("admiral.print")) != 2 { // the grant notice and the hello
		t.Fatal("lattice_reports marked the message read")
	}
	if msg, _ := pr.tool("lattice_inbox", nil); !strings.Contains(msg, "hello") {
		t.Fatalf("inbox: %q", msg)
	}
	if len(st.Peek("admiral.print")) != 0 {
		t.Fatal("reports still unread after lattice_reports")
	}
	st.ReportTo("p1", "admiral.print", "done", "r2")
	pr.tool("lattice_inbox", nil)
	if len(st.Peek("admiral.print")) != 1 {
		t.Fatal("lattice_inbox marked a report read")
	}
}

// An empty to/from/name must not fall through to main's mailbox.
func TestAdmiralCallRejectsEmptyNames(t *testing.T) {
	f := admiralHome(t)
	pr := startRPC(t, NewAdmiral(f, "print"))
	for tool, in := range map[string]map[string]any{
		"lattice_msg_send":       {"to": "", "text": "hi"},
		"lattice_access_request": {"to": " ", "reason": "x"},
		"lattice_access_respond": {"from": "", "decision": "grant"},
		"lattice_access_revoke":  {"name": ""},
	} {
		if msg, isErr := pr.tool(tool, in); !isErr || !strings.Contains(msg, "required") {
			t.Errorf("%s: %q %v", tool, msg, isErr)
		}
	}
	if n := len(f.Mail().All()); n != 0 {
		t.Errorf("mail written: %d", n)
	}
}

// The status header names the admiral once more than one exists.
func TestAdmiralHeaderNamesAdmiral(t *testing.T) {
	f := admiralHome(t)
	for _, name := range []string{"", "print"} {
		s := NewAdmiral(f, name)
		want := "admiral " + s.Me() + ":"
		if got := s.admiralHeader(); !strings.HasPrefix(got, want) {
			t.Errorf("%q header %q, want prefix %q", name, got, want)
		}
	}
	solo := squadHome(t)
	if got := NewAdmiral(solo, "").admiralHeader(); !strings.HasPrefix(got, "admiral: ") {
		t.Errorf("single admiral header %q", got)
	}
}

// Unknown identity: reads work, every change is refused.
func TestUnknownAdmiralRefusesWrites(t *testing.T) {
	f := admiralHome(t)
	c := startRPC(t, NewAdmiral(f, Unknown))
	if msg, isErr := c.tool("lattice_status", nil); isErr || !strings.Contains(msg, "p1") {
		t.Fatalf("status: %q %v", msg, isErr)
	}
	for tool, a := range map[string]map[string]any{
		"lattice_send":  {"name": "p1", "text": "x"},
		"lattice_close": {"name": "p1", "confirmed": true},
		"lattice_spawn": {"name": "n1", "profile": "fake"},
	} {
		if msg, isErr := c.tool(tool, a); !isErr || !strings.Contains(msg, "admiral identity unknown") || !strings.Contains(msg, "lattice admiral restart --name <name>") {
			t.Errorf("%s: %q %v", tool, msg, isErr)
		}
	}
}

// Every admiral tool is refused under unknown identity unless it is one of
// the plain reads, so a write tool added later can't slip through.
func TestIdentityBoundCoversEveryWrite(t *testing.T) {
	reads := map[string]bool{"lattice_status": true, "lattice_peek": true, "lattice_info": true, "lattice_brief": true,
		"lattice_profiles": true, "lattice_sessions": true, "lattice_access": true, "lattice_touching": true, "lattice_changes": true, "lattice_instructions": true}
	for _, d := range toolDefs {
		if !reads[d.Name] && !identityBound[d.Name] {
			t.Errorf("%s is neither a read nor identity-bound", d.Name)
		}
	}
}

// a send to a closed agent names resume=true, only its owner may
// resume it, and closed records stay out of lattice_status.
func TestSendToClosedAgent(t *testing.T) {
	f := admiralHome(t)
	f.Store.Update(func(b *board.Board) error {
		b.AddClosed(&board.Agent{Name: "c1", Profile: "fake", Dir: f.Home + "/gone", SessionID: "SESSION1", Admiral: "print"}, "", time.Now())
		return nil
	})
	main := startRPC(t, NewAdmiral(f, ""))
	if msg, isErr := main.tool("lattice_send", map[string]any{"name": "c1", "text": "x", "resume": true}); !isErr || !strings.Contains(msg, "belongs to admiral print") {
		t.Fatalf("main resumed print's agent: %q %v", msg, isErr)
	}
	printAdm := startRPC(t, NewAdmiral(f, "print"))
	if msg, isErr := printAdm.tool("lattice_send", map[string]any{"name": "c1", "text": "x"}); !isErr || !strings.Contains(msg, "c1 closed at ") || !strings.Contains(msg, "pass resume=true to resume its last session") {
		t.Fatalf("refusal: %q %v", msg, isErr)
	}
	if msg, isErr := printAdm.tool("lattice_send", map[string]any{"name": "c1", "text": "x", "resume": true}); !isErr || !strings.Contains(msg, "is gone") {
		t.Fatalf("resume into a gone dir: %q %v", msg, isErr)
	}
	if msg, _ := printAdm.tool("lattice_status", nil); strings.Contains(msg, "c1") {
		t.Fatalf("status lists a closed agent: %q", msg)
	}
}

// a write on another admiral's agent names lattice_handover_request,
// which mails the owner (no access grant needed) and moves nothing.
func TestHandoverRequest(t *testing.T) {
	f := admiralHome(t)
	main := startRPC(t, NewAdmiral(f, ""))
	if msg, _ := main.tool("lattice_send", map[string]any{"name": "p1", "text": "x"}); !strings.Contains(msg, "lattice_handover_request") {
		t.Fatalf("refusal does not name the request tool: %q", msg)
	}
	if msg, isErr := main.tool("lattice_handover_request", map[string]any{"name": "p1"}); isErr {
		t.Fatalf("request: %q", msg)
	}
	ms := f.Mail().PeekMsgs("admiral.print")
	if len(ms) != 1 || !strings.Contains(ms[0].Text, "admiral main asks for p1; approve with lattice_handover p1 to=main") {
		t.Fatalf("print's inbox: %+v", ms)
	}
	if got := f.OwnerOf("p1"); got != "print" {
		t.Fatalf("request moved p1 to %q", got)
	}
	printAdm := startRPC(t, NewAdmiral(f, "print"))
	if msg, isErr := printAdm.tool("lattice_handover_request", map[string]any{"name": "p1"}); !isErr || !strings.Contains(msg, "already yours") {
		t.Fatalf("own agent: %q %v", msg, isErr)
	}
	if _, isErr := main.tool("lattice_handover_request", map[string]any{"name": "nope"}); !isErr {
		t.Fatal("unknown agent accepted")
	}
	if msg, isErr := printAdm.tool("lattice_handover", map[string]any{"name": "p1", "to": "main", "note": "ask the user about creds"}); isErr {
		t.Fatalf("handover: %q", msg)
	}
	if brief, _ := main.tool("lattice_brief", map[string]any{}); !strings.Contains(brief, "## Handovers") || !strings.Contains(brief, "Note from print: ask the user about creds") {
		t.Fatalf("main's brief lacks the handover: %q", brief)
	}
}
