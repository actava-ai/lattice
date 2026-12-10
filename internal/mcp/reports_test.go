package mcp

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/board"
	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/mail"
)

func TestReportRoundTrip(t *testing.T) {
	f := mailHome(t)
	var pasted []string
	box := ""
	f.SupPane = func() lattice.AdmiralView {
		return lattice.AdmiralView{Pane: "%sup", Idle: true, Box: true, Input: box}
	}
	f.TypeText = func(pane, text string) error { box += text; return nil }
	f.PressKeys = func(pane string, keys ...string) error { pasted = append(pasted, box); box = ""; return nil }
	ra := startRPC(t, NewAgent(f, "a"))
	sup := startRPC(t, New(f))
	sup.call("initialize", map[string]any{"protocolVersion": ProtocolVersion})

	if msg, isErr := ra.tool("lattice_report", map[string]any{"state": "finished", "summary": "x"}); !isErr || !strings.Contains(msg, "bad state") {
		t.Fatalf("bad state: %q", msg)
	}
	if msg, isErr := ra.tool("lattice_report", map[string]any{"state": "question", "summary": " \n\t "}); !isErr || !strings.Contains(msg, "empty report") {
		t.Fatalf("whitespace summary: %q", msg)
	}
	if msg, isErr := ra.tool("lattice_report", map[string]any{"state": "done", "summary": "nav fixed on feat/nav"}); isErr || msg != "reported done to the admiral" {
		t.Fatalf("report: %q", msg)
	}
	if len(pasted) != 1 || pasted[0] != "[lattice] report from a: done: nav fixed on feat/nav. Full text: call lattice_reports." {
		t.Fatalf("wake: %q", pasted)
	}
	st, _ := sup.tool("lattice_status", nil)
	if !strings.Contains(st, "| report\n") || !strings.Contains(st, "| done, 0s ago: nav fixed on feat/nav\n") {
		t.Fatalf("status report column: %q", st)
	}
	if !strings.HasSuffix(st, "\n\n(1 unread reports; lattice_reports reads them)\n- a done: nav fixed on feat/nav") {
		t.Fatalf("status suffix: %q", st)
	}
	br, _ := sup.tool("lattice_brief", nil)
	if !strings.Contains(br, "## Unread reports\n") || !strings.Contains(br, "a: done: nav fixed") || !strings.HasSuffix(br, "(1 unread reports; lattice_reports reads them)") {
		t.Fatalf("brief must list and not mark read: %q", br)
	}
	msg, isErr := sup.tool("lattice_reports", nil)
	if isErr || !strings.Contains(msg, " a: done: nav fixed on feat/nav\n") || strings.Contains(msg, "unread reports") {
		t.Fatalf("reports: %q", msg)
	}
	if msg, _ := sup.tool("lattice_reports", nil); msg != "no new reports" {
		t.Fatalf("second reports: %q", msg)
	}
	if msg, _ := sup.tool("lattice_reports", map[string]any{"all": true}); !strings.Contains(msg, "nav fixed") {
		t.Fatalf("reports all: %q", msg)
	}
	long := "split done\nsecond line: " + strings.Repeat("detail ", 40)
	ra.tool("lattice_report", map[string]any{"state": "blocked", "summary": long})
	if br, _ := sup.tool("lattice_brief", nil); !strings.Contains(br, "a: blocked: split done second line: detail") || strings.Contains(br, "\n    second line") || !strings.Contains(br, "…\n") {
		t.Fatalf("brief must show one capped headline: %q", br)
	}
	if msg, _ := sup.tool("lattice_reports", nil); !strings.Contains(msg, "a: blocked: split done\n    second line: detail") || !strings.Contains(msg, strings.Repeat("detail ", 39)+"detail\n") {
		t.Fatalf("reports must show full indented text: %q", msg)
	}
	ra.tool("lattice_report", map[string]any{"state": "progress", "summary": "tests next"})
	if len(pasted) != 2 {
		t.Fatalf("progress woke the admiral: %q", pasted)
	}
	if msg, _ := sup.tool("lattice_handoff", map[string]any{}); strings.Contains(msg, "unread reports") {
		t.Fatalf("handoff got the suffix: %q", msg)
	}
}

func TestReportsByNameHeadlinesAndCards(t *testing.T) {
	f := mailHome(t)
	f.Store.Update(func(b *board.Board) error {
		b.Agents["a"].Card = &board.Card{Goal: "goal-a"}
		b.Agents["b"].Card = &board.Card{Goal: "goal-b"}
		return nil
	})
	sup := startRPC(t, New(f))
	sup.call("initialize", map[string]any{"protocolVersion": ProtocolVersion})
	long := "a first\nsecond line " + strings.Repeat("x", 200)
	f.Mail().Report("a", "done", long)
	f.Mail().Report("b", "blocked", "b needs a key")
	f.Mail().Report("a", "progress", strings.Repeat("y", 300))

	msg, _ := sup.tool("lattice_reports", map[string]any{"name": "a"})
	if !strings.Contains(msg, "a: done: a first\n    second line") || strings.Contains(msg, "b: blocked") ||
		!strings.Contains(msg, "| goal-a |") || strings.Contains(msg, "goal-b") {
		t.Fatalf("name=a: %q", msg)
	}
	if msg, _ := sup.tool("lattice_reports", map[string]any{"name": "a"}); !strings.HasPrefix(msg, "no new reports from a") || strings.Contains(msg, "Task cards") {
		t.Fatalf("name=a again: %q", msg)
	}
	msg, _ = sup.tool("lattice_reports", map[string]any{"all": true})
	if strings.Contains(msg, "second line") || !strings.Contains(msg, "a: done: a first\n") || !strings.Contains(msg, strings.Repeat("y", 100)+"…\n") ||
		strings.Contains(msg, strings.Repeat("y", 120)) || !strings.Contains(msg, "name=<agent>") || !strings.Contains(msg, "goal-b") {
		t.Fatalf("all headlines: %q", msg)
	}
	if msg, _ := sup.tool("lattice_reports", map[string]any{"all": true, "name": "a"}); !strings.Contains(msg, "second line") || strings.Contains(msg, "b: blocked") || strings.Contains(msg, "goal-b") {
		t.Fatalf("all name=a: %q", msg)
	}
	msg, _ = sup.tool("lattice_reports", nil)
	if !strings.Contains(msg, "b: blocked: b needs a key") || strings.Contains(msg, "a first") || strings.Contains(msg, "goal-a") {
		t.Fatalf("b must still be unread, alone: %q", msg)
	}
	if msg, _ := sup.tool("lattice_reports", nil); msg != "no new reports" {
		t.Fatalf("no new reports must carry no cards: %q", msg)
	}
}

// The report column always says how old the report is, and marks a question
// or blocked report answered once the agent's next turn started; the status
// column reads a question still open as waiting.
func TestReportCellAgeAnsweredAndStatus(t *testing.T) {
	now := time.Now()
	asked := now.Add(-8 * time.Hour)
	a := &board.Agent{Status: "idle", TurnAt: asked.Add(-time.Minute),
		Report: &board.Report{State: "question", Summary: "which option?", At: asked}}
	if got := reportCellAt(a, now); got != "question, 8h ago: which option?" {
		t.Fatalf("open question cell %q", got)
	}
	if got := statusWord(a); got != "waiting (question)" {
		t.Fatalf("open question status %q", got)
	}
	a.TurnAt, a.Status = asked.Add(time.Minute), "working"
	if got := reportCellAt(a, now); got != "question (answered), 8h ago: which option?" {
		t.Fatalf("answered cell %q", got)
	}
	if got := statusWord(a); got != "working" {
		t.Fatalf("answered status %q", got)
	}
	a.Report = &board.Report{State: "done", Summary: "shipped", At: now.Add(-30 * time.Second)}
	if got := reportCellAt(a, now); got != "done, 30s ago: shipped" {
		t.Fatalf("done cell %q", got)
	}
}

// The admiral's unread reports keep a done's headline and its next:, risks:
// and decisions: lines; a question comes in full.
func TestRenderReportsShort(t *testing.T) {
	ms := []mail.Msg{
		{ID: "1", From: "a", Text: "done: shipped x\nlong detail\nnext: y\nrisks: z\ndecisions: w"},
		{ID: "2", From: "b", Text: "question: which?\ncontext line"},
	}
	got := RenderReportsShort(ms)
	for _, want := range []string{"a: done: shipped x\n    next: y\n    risks: z\n    decisions: w\n", "(+1 more lines: lattice_reports name=a all=true)", "b: question: which?\n    context line\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	if strings.Contains(got, "long detail") || strings.Contains(got, "name=b") {
		t.Errorf("kept a dropped line: %q", got)
	}
}

// A campaign's reports while it runs are a few lines and lattice_reports
// shows each whole, where an agent's progress report keeps its headline.
func TestReportsShowCampaignWatchReportsWhole(t *testing.T) {
	const digest = "wave fit ended: 3 done, 0 failed\n$1.00 this wave, $2.50 so far; 2 running, 4 waiting\n2 open findings, 1 high: ★ lr 3e-4 diverges at step 900"
	for _, tc := range []struct {
		name, from, state, text string
		whole                   bool
	}{
		{"a wave's digest", "campaign-c1", "progress", digest, true},
		{"twelve lines of digests", "campaign-c1", "progress", strings.TrimSuffix(strings.Repeat("wave ended\n", 12), "\n"), true},
		{"an agent's progress", "a", "progress", "halfway\ndetail one\ndetail two", false},
		{"a campaign's end report", "campaign-c1", "done", "c1 finished\nfit-001: ok\nfit-002: ok", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := mailHome(t)
			if _, err := f.Mail().ReportTo(tc.from, mail.Admiral, tc.state, tc.text); err != nil {
				t.Fatal(err)
			}
			sup := startRPC(t, New(f))
			got, isErr := sup.tool("lattice_reports", nil)
			if isErr {
				t.Fatalf("lattice_reports: %s", got)
			}
			lines := strings.Split(tc.text, "\n")
			whole := strings.Contains(got, tc.from+": "+tc.state+": "+strings.Join(lines, "\n    ")+"\n") && !strings.Contains(got, "more lines")
			if whole != tc.whole {
				t.Errorf("shown whole = %v, want %v:\n%s", whole, tc.whole, got)
			}
		})
	}
}

// Many waves ending in one step share a report: lattice_reports shows its
// first 12 lines and says how many more there are.
func TestReportsCapACampaignsLongReport(t *testing.T) {
	var lines []string
	for i := 1; i <= 15; i++ {
		lines = append(lines, fmt.Sprintf("wave %d ended: 3 done, 0 failed", i))
	}
	got := RenderReportsShort([]mail.Msg{{ID: "1", From: "campaign-c1", Text: "progress: " + strings.Join(lines, "\n")}})
	if !strings.Contains(got, "wave 12 ended") || strings.Contains(got, "wave 13 ended") {
		t.Errorf("want the first 12 lines only:\n%s", got)
	}
	if !strings.Contains(got, "(+3 more lines: lattice_reports name=campaign-c1 all=true)") {
		t.Errorf("no tail naming the 3 lines left out:\n%s", got)
	}
}
