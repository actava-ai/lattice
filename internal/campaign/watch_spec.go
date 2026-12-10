package campaign

import (
	"cmp"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/conf"
)

// DefaultFailBurst is how many failed attempts within BurstWindow make a
// failure-burst report when the file does not say.
const DefaultFailBurst = 5

// Watch is what the runner watches for while a campaign runs,
// from its file's [campaign]:
//
//	unit_time = "120m"           # soft: past it a unit is overtime, and its owner is told once
//	unit_time_max = "180m"       # hard: the attempt is stopped and fails "timed out after 3h"
//	pause_on_fail = ["reflect-*"] # pause when a unit matching one fails out of retries
//	pause_on_fail_rate = "0.5"   # pause when more than this share of the last 10 attempts failed
//	fail_burst = "5"             # failed attempts in 10 min that make a report (0: no burst reports)
//
// A [unit.x] may set its own unit_time and unit_time_max. No limit and no
// pause rule is the default.
type Watch struct {
	UnitTime, UnitTimeMax time.Duration
	// PauseOnFail are globs (path.Match) over unit ids and group names.
	PauseOnFail     []string
	PauseOnFailRate float64
	FailBurst       int
}

func parseWatch(top map[string]conf.Value) (Watch, error) {
	var w Watch
	var err error
	if w.UnitTime, err = duration(top, "unit_time"); err != nil {
		return w, fmt.Errorf("campaign: %w", err)
	}
	if w.UnitTimeMax, err = duration(top, "unit_time_max"); err != nil {
		return w, fmt.Errorf("campaign: %w", err)
	}
	if w.FailBurst, err = count(top, "fail_burst", DefaultFailBurst); err != nil {
		return w, err
	}
	if v := strings.TrimSpace(conf.Str(top, "pause_on_fail_rate")); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f <= 0 || f >= 1 {
			return w, fmt.Errorf("campaign: pause_on_fail_rate %q: want a share above 0 and below 1, such as 0.5", v)
		}
		w.PauseOnFailRate = f
	}
	if _, ok := top["pause_on_fail"]; ok {
		w.PauseOnFail = conf.List(top, "pause_on_fail")
		if len(w.PauseOnFail) == 0 {
			return w, errors.New(`campaign: pause_on_fail: want a list of unit names or globs, such as ["reflect-*"]`)
		}
	}
	for _, g := range w.PauseOnFail {
		if _, err := path.Match(g, ""); err != nil {
			return w, fmt.Errorf("campaign: pause_on_fail %q: %w", g, err)
		}
	}
	return w, nil
}

// unitTimes is a group's soft and hard limits: its own, else [campaign]'s.
func unitTimes(id string, sec map[string]conf.Value, def unitDefaults) (soft, hard time.Duration, err error) {
	ownSoft, err1 := duration(sec, "unit_time")
	ownHard, err2 := duration(sec, "unit_time_max")
	if err := errors.Join(err1, err2); err != nil {
		return 0, 0, fmt.Errorf("campaign: unit %s: %w", id, err)
	}
	soft, hard = cmp.Or(ownSoft, def.time), cmp.Or(ownHard, def.timeMax)
	if soft > 0 && hard > 0 && hard < soft {
		return 0, 0, fmt.Errorf("campaign: unit %s: unit_time_max %s is under unit_time %s", id, Span(hard), Span(soft))
	}
	return soft, hard, nil
}

// duration reads k as a Go duration ("120m", "2h30m"); 0 when absent.
func duration(sec map[string]conf.Value, k string) (time.Duration, error) {
	v := strings.TrimSpace(conf.Str(sec, k))
	if v == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s %q: want a duration such as \"120m\" or \"2h\"", k, v)
	}
	return d, nil
}

// pausesOnFail says whether unit u failing out of retries pauses the
// campaign, and the rule that matched.
func (w Watch) pausesOnFail(u Unit) (string, bool) {
	for _, g := range w.PauseOnFail {
		if ok, _ := path.Match(g, u.ID); ok {
			return g, true
		}
		if ok, _ := path.Match(g, u.Group); ok {
			return g, true
		}
	}
	return "", false
}

// WatchLine is the campaign's limits and pause rules on one line ("units
// overtime at 2h, stopped at 3h, pauses when reflect-* fails"), "" when it
// has none.
func (s Spec) WatchLine() string { return strings.Join(s.WatchRules(), ", ") }

// WatchRules are the campaign's limits and pause rules, one each, nil
// when it has none: the grid's Keys page lists them a line each.
func (s Spec) WatchRules() []string {
	w := s.Watch
	var parts []string
	if w.UnitTime > 0 {
		parts = append(parts, "units overtime at "+Span(w.UnitTime))
	}
	if w.UnitTimeMax > 0 {
		parts = append(parts, "stopped at "+Span(w.UnitTimeMax))
	}
	own := 0
	for _, u := range s.Units {
		if u.Time != w.UnitTime || u.TimeMax != w.UnitTimeMax {
			own++
		}
	}
	if own > 0 {
		if own == 1 {
			parts = append(parts, "1 unit has its own time limits")
		} else {
			parts = append(parts, fmt.Sprintf("%d units have their own time limits", own))
		}
	}
	if len(w.PauseOnFail) > 0 {
		parts = append(parts, "pauses when "+strings.Join(w.PauseOnFail, " or ")+" fails")
	}
	if w.PauseOnFailRate > 0 {
		parts = append(parts, fmt.Sprintf("pauses when over %.0f%% of attempts fail", w.PauseOnFailRate*100))
	}
	return parts
}

// Span is a duration as the watch says it: "3h", "2h03m", "45m", "30s".
func Span(d time.Duration) string {
	d = d.Round(time.Second)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d%time.Hour < time.Minute:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
}

// Overtime is how long unit u's running attempt has run, and whether that
// is past its soft limit: its cell shows it.
func Overtime(u Unit, us UnitState, now time.Time) (time.Duration, bool) {
	if us.State != Running || u.Time <= 0 || us.Started.IsZero() {
		return 0, false
	}
	ran := now.Sub(us.Started)
	return ran, ran >= u.Time
}
