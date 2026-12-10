package campaign

// How fast a running campaign goes: from the units that ended in
// the last PaceWindow, how many end a while, when the rest should be done
// and what they should cost. Estimates, and the view says so (~).

import "time"

// PaceWindow is how far back a pace looks; paceMinSpan is the least a
// window may span for a pace to be said: two units in the campaign's first
// seconds say little about the hours ahead.
const (
	PaceWindow  = 10 * time.Minute
	paceMinSpan = 2 * time.Minute
)

// Pace is the units that ended in the window, and what was spent in it.
type Pace struct {
	Ended    int           // units done, or failed out of attempts, in the window
	Span     time.Duration // the window: shorter while the campaign is younger
	SpendUSD float64       // spent in the window, on any attempt
}

// PaceOf is the campaign's pace at now from its log and its fold; false
// when fewer than two units ended in the window, or the window spans less
// than paceMinSpan: too little to say.
func PaceOf(evs []Event, st *State, now time.Time) (Pace, bool) {
	if len(evs) == 0 {
		return Pace{}, false
	}
	from := now.Add(-PaceWindow)
	if evs[0].At.After(from) {
		from = evs[0].At
	}
	p := Pace{Span: now.Sub(from)}
	lastFail := map[string]time.Time{}
	for _, e := range evs {
		if e.At.Before(from) || e.At.After(now) {
			continue
		}
		p.SpendUSD += e.SpendUSD
		switch e.Ev {
		case EvDone:
			p.Ended++
		case EvFailed:
			lastFail[e.Unit] = e.At
		}
	}
	for u := range lastFail { // a failure the unit retried is not its end
		if st.Units[u].State == Failed {
			p.Ended++
		}
	}
	if p.Ended < 2 || p.Span < paceMinSpan {
		return Pace{}, false
	}
	return p, true
}

// Per is how many units end in d at this pace.
func (p Pace) Per(d time.Duration) float64 {
	return float64(p.Ended) * float64(d) / float64(p.Span)
}

// ETA is when left more units should have ended.
func (p Pace) ETA(left int, now time.Time) time.Time {
	return now.Add(time.Duration(float64(p.Span) * float64(left) / float64(p.Ended)))
}

// AtEnd is what the campaign should have spent once left more units end.
func (p Pace) AtEnd(spent float64, left int) float64 {
	return spent + p.SpendUSD/float64(p.Ended)*float64(left)
}
