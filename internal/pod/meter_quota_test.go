package pod

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/pool"
)

// quotaText is a reading's windows as "name share reset-epoch".
func quotaText(r *accounts.Reading) string {
	if r == nil {
		return ""
	}
	var parts []string
	for _, w := range r.Windows {
		unix := int64(0)
		if !w.Resets.IsZero() {
			unix = w.Resets.Unix()
		}
		parts = append(parts, w.Name+" "+w.Share()+" "+time.Unix(unix, 0).UTC().Format("20060102T1504"))
	}
	return strings.Join(parts, "; ")
}

// The meter reads Claude Code's rate_limit_event (as Claude Code 2.1.337
// sent it on 2026-12-07) whatever of it is there, keeps the newest reading
// beside the spend file, and skips an event it cannot read without
// losing the run.
func TestMeterQuota(t *testing.T) {
	const result = `{"type":"result","subtype":"success","is_error":false,"total_cost_usd":0.01,"num_turns":1,"result":"OK"}`
	event := func(info string) string { return `{"type":"rate_limit_event","rate_limit_info":` + info + `}` }
	const seen = `{"status":"allowed","resetsAt":1796716800,"rateLimitType":"seven_day","overageStatus":"rejected","isUsingOverage":false,"unifiedWindows":{"seven_day":{"utilization":0.07,"resetsAt":1796716800,"status":"allowed"}}}`
	reset := time.Unix(1796716800, 0).UTC().Format("20060102T1504")
	for _, tc := range []struct {
		name   string
		stream []string
		want   string
	}{
		{"the event as seen", []string{event(seen), result}, "week 7% used " + reset},
		{"the top level only", []string{event(`{"status":"allowed_warning","resetsAt":1796716800,"rateLimitType":"five_hour","utilization":0.91}`), result}, "5-hour 91% used " + reset},
		{"no unifiedWindows and no share: nothing to keep", []string{event(`{"status":"allowed","resetsAt":1796716800,"rateLimitType":"seven_day"}`), result}, ""},
		{"garbage is skipped, the reading before it stays", []string{event(seen), event(`"oops"`), event(`{"unifiedWindows":7}`), `{"type":"rate_limit_event"}`, result}, "week 7% used " + reset},
		{"garbage alone", []string{event(`[1,2]`), result}, ""},
		{"the newest event wins", []string{event(seen), event(`{"unifiedWindows":{"seven_day":{"utilization":0.5,"resetsAt":1796716800},"five_hour":{"utilization":1,"resetsAt":1796716800,"status":"rejected"}}}`), result},
			"5-hour used up " + reset + "; week 50% used " + reset},
		{"no event (an API key, an old Claude Code)", []string{result}, ""},
		{"an event after the result still counts", []string{result, event(seen)}, "week 7% used " + reset},
	} {
		spend := filepath.Join(t.TempDir(), "spend")
		res, err := Meter(strings.NewReader(strings.Join(tc.stream, "\n")), io.Discard, spend)
		if err != nil || !res.Seen || res.IsError || res.Said != "OK" {
			t.Errorf("%s: the run is lost: %+v, %v", tc.name, res, err)
		}
		if got := quotaText(res.Quota); got != tc.want {
			t.Errorf("%s: reading %q, want %q", tc.name, got, tc.want)
		}
		b, err := os.ReadFile(QuotaFile(spend))
		if (err == nil) != (tc.want != "") {
			t.Errorf("%s: quota file: %q, %v", tc.name, b, err)
		}
	}
}

// The reading the meter keeps reaches the agent's status while the agent
// still runs, and stays on it when the agent ends.
func TestQuotaReachesTheStatus(t *testing.T) {
	p, root := newPod(t)
	p.Spec.Worker, p.Spec.Slots = true, 2
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- p.Run(ctx) }()
	defer func() {
		cancel()
		<-done
	}()
	poll(t, "the pod file", func() bool { r, _ := Index(root); return len(r.Pods) == 1 })
	unitDir := filepath.Join(root, "runs", "c", "units", "u1")
	agent := pool.Agent{Name: "u1", Campaign: "c", Unit: "u1", Attempt: 1, Dir: t.TempDir(), Argv: []string{"sh", "-c",
		`echo "$LATTICE_SPEND_FILE" > "$LATTICE_UNIT_DIR/where"; until [ -f "$LATTICE_UNIT_DIR/go" ]; do sleep 0.1; done; echo done > "$LATTICE_UNIT_DIR/summary.md"`}}
	if err := Enqueue(p.Local, []pool.Agent{agent}, time.Now()); err != nil {
		t.Fatal(err)
	}
	var spendFile string
	poll(t, "the agent to say where its spend file is", func() bool {
		b, _ := os.ReadFile(filepath.Join(unitDir, "where"))
		spendFile = strings.TrimSpace(string(b))
		return spendFile != ""
	})
	if st, _ := readStatus(t, root, "u1"); st.Quota != nil {
		t.Fatalf("a status with a reading before any was made: %+v", st.Quota)
	}
	stream := `{"type":"rate_limit_event","rate_limit_info":{"unifiedWindows":{"five_hour":{"utilization":0.42,"resetsAt":1796650000},"seven_day":{"utilization":0.71,"resetsAt":1796716800}}}}`
	if _, err := Meter(strings.NewReader(stream), io.Discard, spendFile); err != nil {
		t.Fatal(err)
	}
	var st pool.Status
	poll(t, "the reading on the running agent's status", func() bool {
		st, _ = readStatus(t, root, "u1")
		return st.Quota != nil
	})
	if st.Finished() || !strings.HasPrefix(quotaText(st.Quota), "5-hour 42% used ") || !strings.Contains(quotaText(st.Quota), "; week 71% used ") {
		t.Fatalf("running status: state %s, reading %q", st.State, quotaText(st.Quota))
	}
	if err := os.WriteFile(filepath.Join(unitDir, "go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	poll(t, "the agent to end", func() bool {
		st, _ = readStatus(t, root, "u1")
		return st.Finished()
	})
	if st.State != pool.Done || st.Quota == nil || len(st.Quota.Windows) != 2 {
		t.Errorf("ended status: state %s, reading %q", st.State, quotaText(st.Quota))
	}
}
