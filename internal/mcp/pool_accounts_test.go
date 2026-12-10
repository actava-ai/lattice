package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/campaign"
)

// lattice_pool accounts answers "how much quota is left" with the lines
// lattice accounts ls prints, from what was last read: it writes nothing,
// signs nothing in and shows no secret; with none signed in it says whose
// login stands in.
func TestPoolAccountsSaysTheQuota(t *testing.T) {
	f, s := spawnHome(t, "")
	msg, isErr := callText(t, s, "lattice_pool", map[string]any{"action": "accounts"})
	if isErr || !strings.Contains(msg, "this machine     no account signed in") || !strings.Contains(msg, "quota not read yet: lattice accounts test reads it") {
		t.Fatalf("accounts with none signed in: %q", msg)
	}
	now := time.Now()
	for name, kind := range map[string]string{"sub": accounts.OAuth, "key": accounts.APIKey} {
		if err := accounts.Add(f.Home, accounts.Account{Name: name, Kind: kind, Added: now}, "sk-ant-SECRETSECRETSECRET-"+name); err != nil {
			t.Fatal(err)
		}
	}
	if err := accounts.SaveReading(f.Home, "sub", accounts.Reading{At: now.Add(-3 * time.Minute), From: "a check", Windows: []accounts.Window{
		{Name: accounts.FiveHour, Used: 0.42, Resets: now.Add(2 * time.Hour)}, {Name: accounts.Week, Used: 0.71, Resets: now.Add(72 * time.Hour)}}}); err != nil {
		t.Fatal(err)
	}
	if err := accounts.SavePark(f.Home, "key", accounts.Park{Until: now.Add(time.Hour), Why: "failed: Invalid API key: Bearer SECRETbearer0123 (sk-ant-api03-SECRETkey)"}, now); err != nil {
		t.Fatal(err)
	}
	log := campaign.Log{Path: filepath.Join(campaign.Dir(f.Home, "c1"), "state.jsonl")}
	if err := log.Append(
		campaign.Event{At: now, Ev: campaign.EvStarted, Unit: "a", Attempt: 1, Account: "key"},
		campaign.Event{At: now, Ev: campaign.EvDone, Unit: "a", Attempt: 1, SpendUSD: 1.25},
	); err != nil {
		t.Fatal(err)
	}
	before := dirState(t, filepath.Join(f.Home, "accounts"))
	msg, isErr = callText(t, s, "lattice_pool", map[string]any{"action": "accounts"})
	if isErr {
		t.Fatalf("accounts: %q", msg)
	}
	rest := msg
	for _, want := range []string{
		"key ", "parked until ", "    pay as you go: $1.25 through lattice today, $1.25 in the last 7 days", "    its sign-in failed", "lattice accounts add key --api-key signs it in again",
		"sub ", "    5-hour: 42% used, resets ", "    week: 71% used, resets ", "    read 3 min ago",
	} {
		i := strings.Index(rest, want)
		if i < 0 {
			t.Fatalf("accounts lacks %q (in this order):\n%s", want, msg)
		}
		rest = rest[i+len(want):]
	}
	for _, leak := range []string{"SECRET", "sk-ant", "Bearer"} {
		if strings.Contains(msg, leak) {
			t.Errorf("the reply shows %q:\n%s", leak, msg)
		}
	}
	if after := dirState(t, filepath.Join(f.Home, "accounts")); after != before {
		t.Errorf("the read-only action changed the accounts' files:\n%s\nwas\n%s", after, before)
	}
	if !strings.Contains(poolToolDef.Description, "accounts: every signed-in account with its state and how much of its 5-hour and weekly allowance is used") ||
		!strings.Contains(poolToolDef.Description, "read-only: it makes no call and signs nothing in") {
		t.Error("the lattice_pool description does not say what accounts returns")
	}
	if tool, ok := IntegrationTool(CLIParity["accounts"]); !ok || tool != "lattice_pool" {
		t.Errorf("CLIParity[accounts] = %q, want lattice_pool's", CLIParity["accounts"])
	}
}

// dirState is every file under dir with its size and when it changed.
func dirState(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() {
			b.WriteString(path + " " + info.ModTime().Format(time.RFC3339Nano) + " " + info.Mode().String() + "\n")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}
