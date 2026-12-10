package accounts

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// quotaNow is the fixtures' clock: Monday 7 December 2026, 15:00 here.
var quotaNow = time.Date(2026, 12, 7, 15, 0, 0, 0, time.Local)

// win is a window read at at.
func win(name string, used float64, resets, at time.Time) Window {
	return Window{Name: name, Used: used, Resets: resets, At: at}
}

func TestQuotaMerge(t *testing.T) {
	hour5 := quotaNow.Add(66 * time.Minute)                 // 16:06 today
	week := time.Date(2026, 12, 10, 9, 0, 0, 0, time.Local) // Thu 09:00
	earlier, later := quotaNow.Add(-2*time.Hour), quotaNow.Add(2*time.Hour)
	old := Quota{Reading: Reading{At: earlier, Plan: "max", From: "a check", Windows: []Window{
		win(FiveHour, 0.42, hour5, earlier), win(Week, 0.60, week, earlier)}}, FailedAt: earlier.Add(time.Minute), Failed: "401"}
	for _, tc := range []struct {
		name string
		in   Reading
		want string // the windows after, as "name used@read-hour"
		at   time.Time
	}{
		{"a reading replaces the older one", Reading{At: quotaNow, Windows: []Window{{Name: FiveHour, Used: 0.5, Resets: hour5}, {Name: Week, Used: 0.71, Resets: week}}},
			"5-hour 50@15 week 71@15", quotaNow},
		{"a window the new reading lacks stays while its reset is ahead", Reading{At: quotaNow, Windows: []Window{{Name: Week, Used: 0.71, Resets: week}}},
			"5-hour 42@13 week 71@15", quotaNow},
		{"and goes once its reset has passed", Reading{At: later, Windows: []Window{{Name: Week, Used: 0.72, Resets: week}}},
			"week 72@17", later},
		{"a reading that names no quota keeps the windows still ahead", Reading{At: quotaNow}, "5-hour 42@13 week 60@13", quotaNow},
		{"an older reading changes nothing", Reading{At: earlier.Add(-time.Hour), Windows: []Window{{Name: Week, Used: 0.01, Resets: week}}},
			"5-hour 42@13 week 60@13", earlier},
	} {
		got := old.merge(tc.in)
		var parts []string
		for _, w := range got.Windows {
			parts = append(parts, w.Name+" "+strings.TrimSuffix(w.Share(), "% used")+"@"+w.At.Local().Format("15"))
		}
		if s := strings.Join(parts, " "); s != tc.want || !got.At.Equal(tc.at) {
			t.Errorf("%s: windows %q read %s, want %q read %s", tc.name, s, got.At.Local().Format("15:04"), tc.want, tc.at.Local().Format("15:04"))
		}
		if newer := !tc.in.At.Before(old.At); newer && (got.Failed != "" || got.Plan != "max") {
			t.Errorf("%s: a reading forgets the failed read before it and keeps the plan: %+v", tc.name, got)
		}
	}
}

// The store keeps one record per account: a reading merges into it, a
// failed read leaves the reading and notes what the tool said without any
// secret, and removing the account forgets both.
func TestQuotaStore(t *testing.T) {
	home := t.TempDir()
	week := quotaNow.Add(72 * time.Hour)
	if q, err := LoadQuota(home); err != nil || len(q) != 0 {
		t.Fatalf("no file: %v %v", q, err)
	}
	if err := SaveReading(home, "me", Reading{At: quotaNow, From: "a check", Windows: []Window{{Name: Week, Used: 0.71, Resets: week}}}); err != nil {
		t.Fatal(err)
	}
	if err := SaveReadFailure(home, "me", "failed: API Error: 401 for token sk-ant-oat01-SECRETSECRETSECRET", quotaNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	q, err := LoadQuota(home)
	if err != nil {
		t.Fatal(err)
	}
	me := q["me"]
	if len(me.Windows) != 1 || me.Windows[0].Used != 0.71 || !me.Windows[0].At.Equal(quotaNow) || me.From != "a check" {
		t.Errorf("after a failed read the reading is %+v, want the old one", me.Reading)
	}
	if me.Failed != "API Error: 401 for token …" || !me.FailedAt.Equal(quotaNow.Add(time.Minute)) {
		t.Errorf("failure %q at %v", me.Failed, me.FailedAt)
	}
	if err := Add(home, Account{Name: "me", Kind: OAuth}, "tok"); err != nil {
		t.Fatal(err)
	}
	if q, _ := LoadQuota(home); len(q) != 0 {
		t.Errorf("signing in again keeps a reading that may be another account's: %+v", q)
	}
}

// Campaigns, a check and the grid write at once: no writer loses
// another's reading.
func TestQuotaConcurrentWriters(t *testing.T) {
	home := t.TempDir()
	names := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	var wg sync.WaitGroup
	errs := make(chan error, len(names)*5)
	for _, n := range names {
		for i := range 5 {
			wg.Go(func() {
				errs <- SaveReading(home, n, Reading{At: quotaNow.Add(time.Duration(i) * time.Second), Windows: []Window{{Name: Week, Used: float64(i) / 10}}})
			})
		}
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	q, err := LoadQuota(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if got := q[n]; len(got.Windows) != 1 || got.Windows[0].Used != 0.4 || !got.At.Equal(quotaNow.Add(4*time.Second)) {
			t.Errorf("account %s: %+v, want its newest reading (40%%)", n, got.Reading)
		}
	}
}

func TestWindowWords(t *testing.T) {
	for _, tc := range []struct {
		w    Window
		want string
	}{
		{Window{Name: FiveHour, Used: 0.42, Resets: quotaNow.Add(66 * time.Minute)}, "42% used, resets 16:06"},
		{Window{Name: Week, Used: 0.71, Resets: time.Date(2026, 12, 10, 9, 0, 0, 0, time.Local)}, "71% used, resets Thu 09:00"},
		{Window{Name: Week, Used: 0.07, Resets: time.Date(2026, 12, 20, 9, 0, 0, 0, time.Local)}, "7% used, resets Dec 20 09:00"},
		{Window{Name: FiveHour, Used: 1, Resets: quotaNow.Add(3*time.Hour + 5*time.Minute)}, "used up, resets 18:05"},
		{Window{Name: FiveHour, Used: 0.3, Status: Rejected, Resets: quotaNow.Add(3*time.Hour + 5*time.Minute)}, "used up, resets 18:05"},
		{Window{Name: FiveHour, Used: 0.42}, "42% used"},
		// Nothing reads "100% used": a share that rounds to 100 is used up.
		{Window{Name: Week, Used: 0.996, Resets: quotaNow.Add(3*time.Hour + 5*time.Minute)}, "used up, resets 18:05"},
		{Window{Name: Week, Used: 0.995}, "used up"},
		{Window{Name: Week, Used: 0.994}, "99% used"},
		{Window{Name: Week, Used: 1.3}, "used up"},
		// A reset time behind now: the old share says nothing of the new window.
		{Window{Name: FiveHour, Used: 0.42, Resets: quotaNow.Add(-22*time.Hour - 54*time.Minute)}, "reset at 16:06 yesterday, not read since"},
		{Window{Name: FiveHour, Used: 0.42, Resets: quotaNow.Add(-time.Hour)}, "reset at 14:00, not read since"},
		{Window{Name: Week, Used: 0.9, Resets: time.Date(2026, 12, 3, 9, 0, 0, 0, time.Local)}, "reset at Dec 3 09:00, not read since"},
	} {
		if got := tc.w.Words(quotaNow); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.w, got, tc.want)
		}
	}
	for d, want := range map[time.Duration]string{20 * time.Second: "under a minute ago", 3 * time.Minute: "3 min ago", 2 * time.Hour: "2 h ago", 23*time.Hour + 59*time.Minute: "23 h ago",
		24 * time.Hour: "1 day ago", 30 * time.Hour: "1 day ago", 48 * time.Hour: "2 days ago", 50 * time.Hour: "2 days ago", 9 * 24 * time.Hour: "9 days ago"} {
		if got := Ago(d); got != want {
			t.Errorf("Ago(%s) = %q, want %q", d, got, want)
		}
	}
}

func TestTightest(t *testing.T) {
	q := &Quota{Reading: Reading{At: quotaNow, Windows: []Window{
		{Name: FiveHour, Used: 0.95, Resets: quotaNow.Add(-time.Minute)}, // passed: not counted
		{Name: Week, Used: 0.71, Resets: quotaNow.Add(time.Hour)},
		{Name: "Opus week", Used: 0.2, Status: Rejected, Resets: quotaNow.Add(time.Hour)},
	}}}
	if w, ok := q.Tightest(quotaNow); !ok || w.Name != "Opus week" {
		t.Errorf("tightest %+v %v, want the refused window", w, ok)
	}
	if _, ok := (*Quota)(nil).Tightest(quotaNow); ok {
		t.Error("no record has a tightest window")
	}
}

func TestClaudeReading(t *testing.T) {
	for _, tc := range []struct {
		name, info, want string
		bad              bool
	}{
		{"the event Claude Code 2.1.337 sent",
			`{"status":"allowed","resetsAt":1796716800,"rateLimitType":"seven_day","overageStatus":"rejected","isUsingOverage":false,"unifiedWindows":{"seven_day":{"utilization":0.07,"resetsAt":1796716800,"status":"allowed"}}}`,
			"week 7% used 1796716800 allowed", false},
		{"both windows", `{"unifiedWindows":{"seven_day":{"utilization":0.71,"resetsAt":1796716800},"five_hour":{"utilization":0.42,"resetsAt":1796650000,"status":"allowed_warning"}}}`,
			"5-hour 42% used 1796650000 allowed_warning; week 71% used 1796716800 ", false},
		{"the top level only", `{"status":"allowed_warning","resetsAt":1796650000,"rateLimitType":"five_hour","utilization":0.91}`,
			"5-hour 91% used 1796650000 allowed_warning", false},
		{"a refusal with no share", `{"status":"rejected","resetsAt":1796650000,"rateLimitType":"seven_day_opus"}`,
			"Opus week used up 1796650000 rejected", false},
		{"the top level beside other windows", `{"status":"rejected","rateLimitType":"overage","utilization":1,"unifiedWindows":{"five_hour":{"utilization":0.1}}}`,
			"5-hour 10% used 0 ; extra usage used up 0 rejected", false},
		{"the Sonnet week", `{"unifiedWindows":{"seven_day_sonnet":{"utilization":0.5}}}`, "Sonnet week 50% used 0 ", false},
		{"the Opus week", `{"unifiedWindows":{"seven_day_opus":{"utilization":0.5}}}`, "Opus week 50% used 0 ", false},
		{"the week with extra usage", `{"unifiedWindows":{"seven_day_overage_included":{"utilization":0.5}}}`, "week+extra 50% used 0 ", false},
		{"a window lattice does not know keeps its words", `{"unifiedWindows":{"thirty_day,promo":{"utilization":0.5}}}`, "thirty day promo 50% used 0 ", false},
		{"allowed with no share says nothing", `{"status":"allowed","rateLimitType":"seven_day"}`, "", false},
		{"nothing at all", `{}`, "", false},
		{"not an object", `"oops"`, "", true},
		{"a share that is not a number", `{"unifiedWindows":{"seven_day":{"utilization":"much"}}}`, "", true},
	} {
		r, err := ClaudeReading([]byte(tc.info), quotaNow)
		if (err != nil) != tc.bad {
			t.Errorf("%s: err %v", tc.name, err)
			continue
		}
		if got := windowsText(r.Windows, true); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// windowsText is ws as "name share reset-epoch [status]", "; " between
// them; the epoch is 0 for a window with no reset time.
func windowsText(ws []Window, status bool) string {
	var parts []string
	for _, w := range ws {
		unix := int64(0)
		if !w.Resets.IsZero() {
			unix = w.Resets.Unix()
		}
		p := fmt.Sprintf("%s %s %d", w.Name, w.Share(), unix)
		if status {
			p += " " + w.Status
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, "; ")
}

func TestCodexReading(t *testing.T) {
	const limits = `"rate_limits":{"primary":{"used_percent":3.0,"window_minutes":300,"resets_at":1796644343},"secondary":{"used_percent":0.0,"window_minutes":10080,"resets_at":1797231143},"plan_type":"plus"}`
	count := func(body string) string {
		return `{"timestamp":"2026-12-07T23:00:00Z","type":"event_msg","payload":{"type":"token_count","info":null` + body + `}}`
	}
	for _, tc := range []struct {
		name, rollout, want string
		found               bool
	}{
		{"the token_count line", `{"type":"session_meta","payload":{}}` + "\n" + count(","+limits) + "\n", "plus: 5-hour 3% used 1796644343; week 0% used 1797231143", true},
		{"no rate limits", count("") + "\n" + `{"type":"event_msg","payload":{"type":"agent_message"}}` + "\n", "", false},
		{"two token_count lines: the last wins", count(","+limits) + "\n" +
			count(`,"rate_limits":{"primary":{"used_percent":55.5,"window_minutes":300,"resets_at":1796644343},"secondary":null}`) + "\n",
			": 5-hour 56% used 1796644343", true},
		{"a later line without limits keeps the last that had them", count(","+limits) + "\n" + count("") + "\n", "plus: 5-hour 3% used 1796644343; week 0% used 1797231143", true},
		{"other window lengths", count(`,"rate_limits":{"primary":{"used_percent":10,"window_minutes":180},"secondary":{"used_percent":20,"window_minutes":43200}}`) + "\n",
			": 3 h 10% used 0; 30 d 20% used 0", true},
		{"garbage", "not json\n{\n", "", false},
	} {
		r, ok := CodexReading(strings.NewReader(tc.rollout), quotaNow)
		if ok != tc.found {
			t.Errorf("%s: found %v", tc.name, ok)
			continue
		}
		if !ok {
			continue
		}
		if got := r.Plan + ": " + windowsText(r.Windows, false); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// A window's name goes after a comma on the accounts line ("● me 12/20,
// week 71% used") and in an 11-column name column on the page: no name
// lattice gives holds a comma, and none it knows is longer than 11.
func TestWindowNamesHaveNoCommaAndFitTheirColumn(t *testing.T) {
	want := map[string]string{"five_hour": "5-hour", "seven_day": "week", "seven_day_opus": "Opus week", "seven_day_sonnet": "Sonnet week",
		"seven_day_overage_included": "week+extra", "overage": "extra usage"}
	if len(claudeNames) != len(want) {
		t.Errorf("claudeNames has %d names, this test pins %d: pin the new one", len(claudeNames), len(want))
	}
	names := []string{claudeName("some_new,window"), claudeName("a,b,c"), codexName(nil)}
	for kind, name := range want {
		if got := claudeName(kind); got != name {
			t.Errorf("claudeName(%s) = %q, want %q", kind, got, name)
		}
		if n := len([]rune(claudeName(kind))); n > 11 {
			t.Errorf("claudeName(%s) is %d characters, over the page's 11", kind, n)
		}
		names = append(names, claudeName(kind))
	}
	for _, minutes := range []float64{300, 10080, 180, 90, 1440, 43200, 0} {
		names = append(names, codexName(&minutes))
	}
	for _, name := range names {
		if strings.ContainsAny(name, ",") || name == "" {
			t.Errorf("window name %q is empty or holds a comma", name)
		}
	}
}
