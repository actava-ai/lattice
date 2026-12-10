package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/gridview"
)

// staticSource serves one snapshot, to draw a frame of it.
type staticSource struct{ snap gridview.Snapshot }

func (s *staticSource) Snapshot(context.Context) (gridview.Snapshot, error) { return s.snap, nil }
func (s *staticSource) Detail(context.Context, string) (gridview.Detail, error) {
	return gridview.Detail{}, nil
}
func (s *staticSource) Peek(context.Context, string) (string, error) { return "", nil }
func (s *staticSource) Attach(string) *exec.Cmd                      { return nil }
func (s *staticSource) Every() time.Duration                         { return time.Hour }

// writeSpecCampaign is writeCampaign with a spec of its own.
func writeSpecCampaign(t *testing.T, home, id, spec, log string) {
	t.Helper()
	dir := campaign.Dir(home, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"campaign.toml": spec, "state.jsonl": log} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	release, err := campaign.HoldRunner(home, id) // a runner drives it: running, not stopped
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
}

const failingSpec = "[campaign]\npool = \"p\"\nretries = \"0\"\nbudget_usd = \"150\"\n\n[unit.a]\ncmd = \"true\"\n\n[unit.b]\ncmd = \"true\"\n\n[unit.c]\ncmd = \"true\"\n"

// A running campaign with a failed unit is a working cell with `· 1 ✖` in
// its line, its name drawn red, and a tile with a progress bar over
// "1/3 · 1 ✖ · $2.50 of $150"; the Stopped or failing list says "1 unit
// failed so far".
func TestHomeShowsAFailingRunningCampaignAsWorking(t *testing.T) {
	home := t.TempDir()
	log := `{"ev":"started","unit":"a","attempt":1}` + "\n" + `{"ev":"failed","unit":"a","note":"boom"}` + "\n" +
		`{"ev":"started","unit":"b","attempt":1}` + "\n" + `{"ev":"done","unit":"b","spend_usd":2.5}` + "\n"
	writeSpecCampaign(t, home, "wsp", failingSpec, log)
	snap, err := (&homeSource{home: home}).Snapshot(t.Context())
	if err != nil || len(snap.Cells) != 1 {
		t.Fatalf("snapshot: %v, %d cells", err, len(snap.Cells))
	}
	c := snap.Cells[0]
	if c.State != gridview.Working || !c.Alert || c.Word != "running" {
		t.Errorf("cell state %q alert %v word %q; want a working cell with an alert name", c.State, c.Alert, c.Word)
	}
	if !strings.Contains(c.Line, "· 1 ✖") || c.Bar == nil || c.Bar.Failed != 1 || c.Bar.Done != 1 || c.Bar.Planned != 3 {
		t.Errorf("line %q bar %+v", c.Line, c.Bar)
	}
	if c.Brief != "1/3 · 1 ✖ · $2.50 of $150" || c.BriefShort != "1/3 · 1 ✖ · $2.50" {
		t.Errorf("tile text %q, short %q", c.Brief, c.BriefShort)
	}
	if len(snap.Alerts) != 1 || snap.Alerts[0].Text != "1 unit failed so far" {
		t.Errorf("alerts %+v, want one saying 1 unit failed so far", snap.Alerts)
	}
}

func TestUnitsFailedGrammar(t *testing.T) {
	for n, want := range map[int]string{1: "1 unit failed", 2: "2 units failed", 1200: "1,200 units failed"} {
		if got := unitsFailed(n); got != want {
			t.Errorf("unitsFailed(%d) = %q, want %q", n, got, want)
		}
	}
}

// No two states of the home's cells share a word, or the legend would say
// the same word for different things; a plain running campaign has no
// alert or `✖`.
func TestHomeCellWordsAreOnePerState(t *testing.T) {
	var sums []campaign.Summary
	for _, state := range []string{"running", "finished", "stopped", "budget", campaign.RunnerStopped} {
		for _, fx := range []struct{ failed, skipped int }{{0, 0}, {1, 0}, {0, 2}} {
			sums = append(sums, campaign.Summary{State: state, Planned: 9, Done: 5, Failed: fx.failed, Skipped: fx.skipped})
		}
	}
	byWord := map[string]string{}
	for _, sum := range sums {
		w, st := homeWord(sum), homeCell(sum)
		if prev, ok := byWord[w]; ok && prev != st {
			t.Errorf("word %q is both %s and %s", w, prev, st)
		}
		byWord[w] = st
	}
	plain := homeCampaignCell(homeCampaign{id: "p", sum: campaign.Summary{State: "running", Planned: 4, Done: 1, Running: 2, Pending: 1}})
	if plain.Alert || strings.Contains(plain.Line, "✖") || plain.State != gridview.Working || plain.Brief != "1/4 · $0.00" {
		t.Errorf("plain running campaign: %+v", plain)
	}
}

// With a failing and a clean running campaign, a finished one and a
// finished-with-failures one, the legend shows each word once.
func TestHomeLegendHasNoRepeatedWords(t *testing.T) {
	home := t.TempDir()
	writeSpecCampaign(t, home, "bad", failingSpec, `{"ev":"started","unit":"a"}`+"\n"+`{"ev":"failed","unit":"a"}`+"\n")
	writeSpecCampaign(t, home, "good", failingSpec, "")
	allDone := `{"ev":"done","unit":"a"}` + "\n" + `{"ev":"done","unit":"b"}` + "\n" + `{"ev":"done","unit":"c"}` + "\n"
	writeCampaign(t, home, "ok", `{"ev":"done","unit":"a"}`+"\n", time.Minute)
	writeSpecCampaign(t, home, "ended", failingSpec, allDone)
	snap, _ := (&homeSource{home: home}).Snapshot(t.Context())
	src := &staticSource{snap: snap}
	out, err := gridview.Frame(t.Context(), src, 120, 40, "")
	if err != nil {
		t.Fatal(err)
	}
	legend, caption := "", false
	for l := range strings.SplitSeq(ansi.Strip(out), "\n") {
		if caption {
			legend, caption = l, false
		}
		caption = caption || strings.Contains(l, "most urgent first")
	}
	words := map[string]int{}
	for item := range strings.SplitSeq(legend, "   ") {
		if f := strings.Fields(item); len(f) >= 3 && f[0] != "one" {
			words[strings.Join(f[2:], " ")]++
		}
	}
	for w, n := range words {
		if n > 1 {
			t.Errorf("legend says %q %d times: %q", w, n, legend)
		}
	}
	if legend == "" {
		t.Errorf("no legend in:\n%s", out)
	}
}

// An empty home teaches in a few sentences, never six cards of zeros.
func TestEmptyHomeSaysOneSentence(t *testing.T) {
	snap, _ := (&homeSource{home: t.TempDir()}).Snapshot(t.Context())
	if len(snap.Stats) != 0 || snap.Home == nil || snap.Home.Earlier != 0 {
		t.Fatalf("stats %v, home %+v", snap.Stats, snap.Home)
	}
	out, _ := gridview.Frame(t.Context(), &staticSource{snap: snap}, 80, 24, "")
	// A view that refreshes on time does not say its age.
	if strings.Contains(out, "Units queued") || !strings.Contains(ansi.Strip(out), "No campaigns yet") || strings.Contains(ansi.Strip(out), "updated") {
		t.Errorf("empty home:\n%s", ansi.Strip(out))
	}
	if n := len(strings.Split(strings.TrimRight(out, "\n"), "\n")); n > 24 {
		t.Errorf("empty home is %d rows on 24", n)
	}
}

// An ended campaign's line leaves out its state, which the state column
// shows; a running one says how many work.
func TestHomeLineLeavesOutTheEndedState(t *testing.T) {
	for _, tc := range []struct {
		sum  campaign.Summary
		want string
	}{
		{campaign.Summary{State: "finished", Planned: 3, Done: 3}, "3/3 done · $0.00"},
		{campaign.Summary{State: "stopped", Planned: 9, Done: 4, SpentUSD: 1.5}, "4/9 done · $1.50"},
		{campaign.Summary{State: "running", Planned: 3, Done: 1, Running: 2, Failed: 1}, "2 working · 1/3 done · 1 ✖ · $0.00"},
	} {
		if got := homeLine(tc.sum); got != tc.want {
			t.Errorf("homeLine = %q, want %q", got, tc.want)
		}
	}
}
