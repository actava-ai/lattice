package accounts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Each account's state comes from the shared parks, the campaigns' use and
// its login: a park rests it (parked when its sign-in failed), a brake
// slows it, a stale ChatGPT login keeps it on this machine, else it is ok.
func TestStatuses(t *testing.T) {
	now := time.Date(2026, 12, 6, 16, 0, 0, 0, time.Local)
	home := t.TempDir()
	stale := filepath.Join(CodexHome(home, "gpt"), "auth.json")
	if err := os.MkdirAll(filepath.Dir(stale), 0o700); err != nil {
		t.Fatal(err)
	}
	old := now.Add(-ShipFor - time.Hour).UTC().Format(time.RFC3339)
	if err := os.WriteFile(stale, []byte(`{"last_refresh":"`+old+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	as := []Account{
		{Name: "ok", Kind: OAuth, Max: 20}, {Name: "slow", Kind: OAuth}, {Name: "gpt", Kind: ChatGPT},
		{Name: "rest", Kind: APIKey}, {Name: "probe", Kind: OAuth}, {Name: "auth", Kind: OpenAIKey},
		{Name: "over", Kind: OAuth},
	}
	parks := map[string]Park{
		"rest":  {Until: now.Add(2 * time.Hour), Why: "failed: You've hit your 5-hour limit · resets 6pm"},
		"probe": {Until: now.Add(ProbePark), Why: "failed: lattice: You've hit your usage limit"},
		"auth":  {Until: now.Add(AuthPark), Why: "401 Unauthorized: invalid_api_key sk-proj-abcdefghijkl"},
		"over":  {Until: now.Add(-time.Minute), Why: "usage limit"}, // its time passed: ok
	}
	use := Usage{Running: map[string]int{"ok": 12, "slow": 3}, Braked: map[string]bool{"slow": true}}
	want := map[string]struct{ state, word, fix string }{
		"ok":    {StateOK, "ok", ""},
		"slow":  {StateSlowed, "slowed", ""},
		"gpt":   {StateLocal, "local only", "lattice accounts add gpt --codex signs it in afresh"},
		"rest":  {StateResting, "resting until 18:00", "lattice accounts unpark rest lets it run before then"},
		"probe": {StateResting, "resting until 16:05", "lattice accounts unpark probe tries it now"},
		"auth":  {StateParked, "parked until Dec 7 16:00", "lattice accounts add auth --codex --api-key signs it in again"},
		"over":  {StateOK, "ok", ""},
	}
	got := Statuses(home, as, parks, use, now)
	if len(got) != len(as) {
		t.Fatalf("%d statuses for %d accounts", len(got), len(as))
	}
	for _, s := range got {
		w := want[s.Name]
		if s.State != w.state || s.Word(now) != w.word || !strings.HasPrefix(s.Fix, w.fix) || (w.fix == "") != (s.Fix == "") {
			t.Errorf("%s: %q %q fix %q, want %q %q fix %q", s.Name, s.State, s.Word(now), s.Fix, w.state, w.word, w.fix)
		}
		if (s.State == StateOK) != (s.Reason == "") {
			t.Errorf("%s: %s with reason %q", s.Name, s.State, s.Reason)
		}
		if strings.Contains(s.Reason, "sk-") {
			t.Errorf("%s: reason shows a key: %q", s.Name, s.Reason)
		}
	}
	if got[0].Running != 12 || got[0].Max != 20 {
		t.Errorf("ok: %d of %d running, want 12 of 20", got[0].Running, got[0].Max)
	}
}

// What a tool said loses lattice's prefixes and anything shaped like a
// secret.
func TestSaid(t *testing.T) {
	for _, tc := range []struct{ note, want string }{
		{"failed: lattice: claude did not finish cleanly: You've hit your 5-hour limit · resets 9:40pm (UTC)", "You've hit your 5-hour limit · resets 9:40pm (UTC)"},
		{"failed: fleet: the agent did not finish cleanly: Invalid API key", "Invalid API key"},
		{"API Error: 401 token sk-ant-oat01-AbCdEf123 expired", "API Error: 401 token … expired"},
		{"Authorization: Bearer abc.def.ghi rejected", "Authorization: … rejected"},
		{"jwt eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.sig refused", "jwt … refused"},
		{"refresh token dGhpcyBpcyBhIGxvbmcgYmFzZTY0IHNlY3JldA== is invalid", "refresh token … is invalid"},
		{"", ""},
	} {
		if got := Said(tc.note); got != tc.want {
			t.Errorf("Said(%q) = %q, want %q", tc.note, got, tc.want)
		}
	}
	if got := Said(strings.Repeat("word ", 100)); len([]rune(got)) != saidMax || !strings.HasSuffix(got, "…") {
		t.Errorf("a long note is %d runes, want %d ending in …", len([]rune(got)), saidMax)
	}
}

func TestKindName(t *testing.T) {
	for kind, want := range map[string]string{OAuth: "Claude subscription", APIKey: "Claude API key", ChatGPT: "ChatGPT login", OpenAIKey: "OpenAI key", "other": "other"} {
		if got := KindName(kind); got != want {
			t.Errorf("KindName(%q) = %q, want %q", kind, got, want)
		}
	}
}
