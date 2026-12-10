package accounts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// entryHome is a home with the named accounts signed in, each of the kind
// its name says, and their secrets, which no output may show.
func entryHome(t *testing.T, names ...string) string {
	t.Helper()
	home := t.TempDir()
	kindOf := map[string]string{"sub": OAuth, "sub2": OAuth, "sub3": OAuth, "key": APIKey, "plus": ChatGPT, "okey": OpenAIKey}
	for _, n := range names {
		a := Account{Name: n, Kind: kindOf[n], Added: quotaNow}
		if a.Kind == ChatGPT {
			dir := CodexHome(home, n)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			auth := `{"tokens":{"access_token":"SECRETaccess","refresh_token":"SECRETrefresh"},"last_refresh":"` + quotaNow.Add(-time.Hour).UTC().Format(time.RFC3339) + `"}`
			if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(auth), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if n == "sub" {
			a.Max = 20
		}
		if err := Add(home, a, "sk-SECRET-"+n); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

// read keeps a reading of name taken age ago: the windows given as
// name, share, and hours until the reset (negative: it has passed).
func read(t *testing.T, home, name string, age time.Duration, ws ...Window) {
	t.Helper()
	if err := SaveReading(home, name, Reading{At: quotaNow.Add(-age), From: "a check", Windows: ws}); err != nil {
		t.Fatal(err)
	}
}

var (
	at1606  = quotaNow.Add(66 * time.Minute)
	thu0900 = time.Date(2026, 12, 10, 9, 0, 0, 0, time.Local)
)

// lattice accounts ls says, under each account, how much of its quota is
// used in plain words, for every mix of account kinds; --json carries the
// same; neither shows a secret.
func TestListLinesForEveryMix(t *testing.T) {
	for _, tc := range []struct {
		name  string
		accts []string
		setup func(t *testing.T, home string)
		use   Usage
		spend map[string]Spend
		want  []string // lines the list has, in this order
		not   []string
	}{
		{name: "no accounts: this machine stands in", want: []string{
			"this machine     no account signed in: the Claude login of this machine",
			"    quota not read yet: lattice accounts test reads it",
			"    Claude in the grid's left pane and the agents you start on this machine use this login. A",
			"    campaign's units never do: a campaign with goal units starts only once an account is signed in",
			"    (lattice accounts add NAME), and its units run under that."}},
		{name: "no accounts, this machine read", setup: func(t *testing.T, home string) {
			t.Helper()
			read(t, home, ThisMachine, 3*time.Minute, Window{Name: Week, Used: 0.07, Resets: thu0900})
		}, want: []string{"this machine ", "    week: 7% used, resets Thu 09:00", "    read 3 min ago"}},
		{name: "one Claude subscription", accts: []string{"sub"}, use: Usage{Running: map[string]int{"sub": 12}},
			setup: func(t *testing.T, home string) {
				t.Helper()
				read(t, home, "sub", 3*time.Minute, Window{Name: FiveHour, Used: 0.42, Resets: at1606}, Window{Name: Week, Used: 0.71, Resets: thu0900})
			},
			want: []string{"sub              Claude subscription claude  12 running  cap 20    ok",
				"    5-hour: 42% used, resets 16:06", "    week: 71% used, resets Thu 09:00", "    read 3 min ago"}},
		{name: "one Claude API key", accts: []string{"key"}, spend: map[string]Spend{"key": {Today: 12.4, Week: 133.27}},
			want: []string{"key              Claude API key      claude   0 running  no cap    ok",
				"    pay as you go: $12.40 through lattice today, $133.27 in the last 7 days"},
			not: []string{"quota not read", "read "}},
		{name: "one ChatGPT login", accts: []string{"plus"}, setup: func(t *testing.T, home string) {
			t.Helper()
			read(t, home, "plus", 90*time.Second, Window{Name: FiveHour, Used: 0.03, Resets: at1606}, Window{Name: Week, Used: 0, Resets: thu0900})
		}, want: []string{"plus             ChatGPT login       codex ", "    5-hour: 3% used, resets 16:06", "    week: 0% used, resets Thu 09:00", "    read 1 min ago"}},
		{name: "one OpenAI key", accts: []string{"okey"}, want: []string{"okey             OpenAI key          codex ", "    pay as you go"}, not: []string{"$", "quota not read"}},
		{name: "three subscriptions with different windows", accts: []string{"sub", "sub2", "sub3"}, setup: func(t *testing.T, home string) {
			t.Helper()
			read(t, home, "sub", 3*time.Minute, Window{Name: FiveHour, Used: 0.42, Resets: at1606}, Window{Name: Week, Used: 0.71, Resets: thu0900})
			read(t, home, "sub2", 2*time.Hour, Window{Name: Week, Used: 0.92, Resets: thu0900})
		}, want: []string{"sub ", "    5-hour: 42% used, resets 16:06", "    week: 71% used, resets Thu 09:00", "    read 3 min ago",
			"sub2 ", "    week: 92% used, resets Thu 09:00", "    read 2 h ago",
			"sub3 ", "    quota not read yet: lattice accounts test sub3 reads it"}},
		{name: "a mix of all four kinds", accts: []string{"sub", "key", "plus", "okey"}, setup: func(t *testing.T, home string) {
			t.Helper()
			read(t, home, "sub", 3*time.Minute, Window{Name: Week, Used: 0.71, Resets: thu0900})
			read(t, home, "plus", 3*time.Minute, Window{Name: FiveHour, Used: 1, Resets: at1606})
		}, want: []string{"key ", "    pay as you go: $0.00 through lattice today, $0.00 in the last 7 days", "okey ", "    pay as you go",
			"plus ", "    5-hour: used up, resets 16:06", "sub ", "    week: 71% used, resets Thu 09:00"}},
		{name: "resting with a reading: the quota, then the why and the fix", accts: []string{"sub"}, setup: func(t *testing.T, home string) {
			t.Helper()
			read(t, home, "sub", 3*time.Minute, Window{Name: FiveHour, Used: 1, Status: Rejected, Resets: quotaNow.Add(3*time.Hour + 5*time.Minute)})
			if err := SavePark(home, "sub", Park{Until: quotaNow.Add(3*time.Hour + 5*time.Minute), Why: "You've hit your 5-hour limit · resets 6:05pm"}, quotaNow); err != nil {
				t.Fatal(err)
			}
		}, want: []string{"resting until 18:05", "    5-hour: used up, resets 18:05", "    it reached its usage limit", "    lattice accounts unpark sub lets it run before then"}},
		{name: "a reading older than a day, its 5-hour window long reset", accts: []string{"sub"}, setup: func(t *testing.T, home string) {
			t.Helper()
			read(t, home, "sub", 50*time.Hour, Window{Name: FiveHour, Used: 0.42, Resets: quotaNow.Add(-46 * time.Hour)}, Window{Name: Week, Used: 0.71, Resets: thu0900})
		}, want: []string{"    5-hour: reset at Dec 5 17:00, not read since", "    week: 71% used, resets Thu 09:00", "    read 2 days ago"}, not: []string{"42%"}},
		{name: "a window the newest reading did not name says its own age", accts: []string{"sub"}, setup: func(t *testing.T, home string) {
			t.Helper()
			read(t, home, "sub", 2*time.Hour, Window{Name: FiveHour, Used: 0.42, Resets: at1606})
			read(t, home, "sub", 3*time.Minute, Window{Name: Week, Used: 0.71, Resets: thu0900})
		}, want: []string{"    5-hour: 42% used, resets 16:06, read 2 h ago", "    week: 71% used, resets Thu 09:00", "    read 3 min ago"}},
		{name: "a share that rounds to 100% is used up", accts: []string{"sub"}, setup: func(t *testing.T, home string) {
			t.Helper()
			read(t, home, "sub", 3*time.Minute, Window{Name: Week, Used: 0.996, Resets: thu0900})
		}, want: []string{"    week: used up, resets Thu 09:00"}, not: []string{"100%"}},
		{name: "a tool that reported no quota", accts: []string{"sub"}, setup: func(t *testing.T, home string) {
			t.Helper()
			read(t, home, "sub", 3*time.Minute)
		}, want: []string{"    its tool reported no quota", "    read 3 min ago"}},
		{name: "a failed read keeps the old reading and says what the tool said", accts: []string{"sub"}, setup: func(t *testing.T, home string) {
			t.Helper()
			read(t, home, "sub", 10*time.Minute, Window{Name: Week, Used: 0.71, Resets: thu0900})
			if err := SaveReadFailure(home, "sub", "failed: API Error: 529 overloaded, key sk-ant-SECRETSECRET", quotaNow.Add(-time.Minute)); err != nil {
				t.Fatal(err)
			}
		}, want: []string{"    week: 71% used, resets Thu 09:00", "    read 10 min ago", "    the last read failed 1 min ago: API Error: 529 overloaded, key …"}},
	} {
		home := entryHome(t, tc.accts...)
		if tc.setup != nil {
			tc.setup(t, home)
		}
		es, err := Entries(home, tc.use, tc.spend, quotaNow)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		text := strings.Join(ListLines(es, quotaNow), "\n")
		rest := text
		for _, want := range tc.want {
			i := strings.Index(rest, want)
			if i < 0 {
				t.Errorf("%s: list lacks %q (in this order):\n%s", tc.name, want, text)
				break
			}
			rest = rest[i+len(want):]
		}
		js, err := json.Marshal(es)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		for l := range strings.SplitSeq(text, "\n") {
			if utf8.RuneCountInString(l) > listWidth {
				t.Errorf("%s: a line of %d columns, over %d: %q", tc.name, utf8.RuneCountInString(l), listWidth, l)
			}
		}
		for _, bad := range append([]string{"SECRET", "oauth", "apikey", "chatgpt ", "openai-key"}, tc.not...) {
			if strings.Contains(text, bad) {
				t.Errorf("%s: list shows %q:\n%s", tc.name, bad, text)
			}
		}
		if strings.Contains(string(js), "SECRET") {
			t.Errorf("%s: json shows a secret: %s", tc.name, js)
		}
		var back []Entry
		if err := json.Unmarshal(js, &back); err != nil || len(back) != len(es) {
			t.Fatalf("%s: json does not read back: %v\n%s", tc.name, err, js)
		}
		if got := strings.Join(ListLines(back, quotaNow), "\n"); got != text {
			t.Errorf("%s: json carries other data than the list:\n%s\nwant\n%s", tc.name, got, text)
		}
	}
}

// --json names its fields for scripts: the state, each window's share and
// reset, when it was read and from what, an API key's spend.
func TestEntryJSONFields(t *testing.T) {
	home := entryHome(t, "sub", "key")
	read(t, home, "sub", 3*time.Minute, Window{Name: Week, Used: 0.71, Resets: thu0900, Status: "allowed"})
	es, err := Entries(home, Usage{Running: map[string]int{"sub": 12}}, map[string]Spend{"key": {Today: 1.5, Week: 9}}, quotaNow)
	if err != nil {
		t.Fatal(err)
	}
	js, err := json.Marshal(es)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"name":"key","kind":"apikey","kind_name":"Claude API key","running":0,"state":"ok","spend":{"today_usd":1.5,"week_usd":9}`,
		`"name":"sub","kind":"oauth","kind_name":"Claude subscription","running":12,"max":20,"state":"ok","quota":{"windows":[{"name":"week","used":0.71,"resets":"`,
		`"status":"allowed","at":"`, `"from":"a check"`,
	} {
		if !strings.Contains(string(js), want) {
			t.Errorf("json lacks %s:\n%s", want, js)
		}
	}
}

// A why or a fix longer than the list's width wraps between words, each
// line indented as the others.
func TestListLinesWrapTheWhyAndTheFix(t *testing.T) {
	e := Entry{Status: Status{Name: "sub", Kind: OAuth, State: StateParked, Until: quotaNow.Add(time.Hour),
		Reason: "its sign-in failed; it said: " + strings.Repeat("the token is no longer valid for this organization ", 3),
		Fix:    "lattice accounts add sub signs it in again; lattice accounts unpark sub tries it as it is, which helps only when the failure was passing"}}
	lines := ListLines([]Entry{e}, quotaNow)
	if len(lines) < 6 {
		t.Fatalf("nothing wrapped:\n%s", strings.Join(lines, "\n"))
	}
	for _, l := range lines[1:] {
		if !strings.HasPrefix(l, "    ") || strings.HasPrefix(l, "     ") || utf8.RuneCountInString(l) > listWidth || strings.HasSuffix(l, " ") {
			t.Errorf("a line under the account is not indented by four, or passes %d columns: %q", listWidth, l)
		}
	}
	if got, want := strings.Join(strings.Fields(strings.Join(lines[1:], " ")), " "), "quota not read yet: lattice accounts test sub reads it "+strings.TrimSpace(e.Reason)+" "+e.Fix; got != want {
		t.Errorf("wrapping changed the words:\n%s\nwant\n%s", got, want)
	}
}

// A quota file that does not parse is no readings, not no accounts: the
// accounts and their state still show, and the next reading replaces the
// file.
func TestUnreadableQuotaFileHidesNoAccount(t *testing.T) {
	home := entryHome(t, "sub", "key")
	if err := SavePark(home, "sub", Park{Until: quotaNow.Add(time.Hour), Why: "You've hit your 5-hour limit"}, quotaNow); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"{\"sub\": {\"windows\": [", "not json at all", "[1, 2]", ""} {
		if err := os.WriteFile(quotaPath(home), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		es, err := Entries(home, Usage{}, nil, quotaNow)
		if err != nil || len(es) != 2 || es[1].Name != "sub" || es[1].State != StateResting || es[1].Quota != nil {
			t.Fatalf("with quota.json %q: entries %+v, %v; want both accounts, sub resting, no readings", body, es, err)
		}
		if text := strings.Join(ListLines(es, quotaNow), "\n"); !strings.Contains(text, "resting until 16:00") || !strings.Contains(text, "quota not read yet") {
			t.Errorf("with quota.json %q the list is\n%s", body, text)
		}
		if err := SaveReading(home, "sub", Reading{At: quotaNow, Windows: []Window{{Name: Week, Used: 0.71, Resets: thu0900}}}); err != nil {
			t.Fatalf("with quota.json %q the next reading is not kept: %v", body, err)
		}
		if q, err := LoadQuota(home); err != nil || len(q) != 1 || q["sub"].Windows[0].Used != 0.71 {
			t.Errorf("with quota.json %q the next reading did not replace the file: %+v, %v", body, q, err)
		}
	}
}
