package campaign

import (
	"context"
	"fmt"
	"time"
)

// A provider that ends every sandbox at a fixed age (E2B Hobby: an hour,
// the hub's among them) gives the campaign a deadline: from
// NoStarts no attempt starts, and an attempt still running at Cut is
// stopped and counted as cut, so a resume runs it again without using a
// retry. Cut leaves room before the sandboxes end to bring results home.

// Deadline is when a campaign's sandboxes run out of time; the zero
// Deadline is none.
type Deadline struct {
	Why      string    // what ends them, as status lines say it: "E2B Hobby hour"
	NoStarts time.Time // no attempt starts from here
	Cut      time.Time // attempts still running are stopped here
}

// HourMargins are how long before a sandbox's end its campaign stops
// starting attempts, and stops those still running: 55 and 58 minutes
// into an hour.
const (
	NoStartsBefore = 5 * time.Minute
	CutBefore      = 2 * time.Minute
)

// DeadlineAt is the deadline of sandboxes that end at end.
func DeadlineAt(why string, end time.Time) Deadline {
	return Deadline{Why: why, NoStarts: end.Add(-NoStartsBefore), Cut: end.Add(-CutBefore)}
}

// liftTimeUp lifts a time-up stop an earlier runner recorded when this
// runner has time left (a new hub, a new hour), or no deadline at all.
func (r *Runner) liftTimeUp() error {
	if r.st.TimeUp == "" {
		return nil
	}
	if d := r.Deadline; !d.NoStarts.IsZero() && !r.Now().Before(d.NoStarts) {
		return nil
	}
	return r.record(Event{At: r.Now().UTC(), Ev: EvTimeLifted, Note: "a new runner with time left"})
}

// deadline stops starts at NoStarts and cuts what still runs at Cut.
func (r *Runner) deadline(ctx context.Context, now time.Time) error {
	d := r.Deadline
	if d.NoStarts.IsZero() || now.Before(d.NoStarts) {
		return nil
	}
	if r.st.TimeUp == "" {
		fmt.Fprintf(r.Out, "lattice campaign: %s: no more units start; what runs has until %s, then what is done comes home\n",
			d.Why, d.Cut.Local().Format("15:04"))
		if err := r.record(Event{At: now, Ev: EvTimeUp, Note: d.Why}); err != nil {
			return err
		}
	}
	if now.Before(d.Cut) {
		return nil
	}
	var evs []Event
	for unit, us := range r.st.Units {
		if us.State != Running {
			continue
		}
		if err := r.Pool.StopAgent(ctx, us.Box, us.Agent); err != nil {
			fmt.Fprintf(r.Out, "lattice campaign: stop %s in %s at the %s: %v\n", us.Agent, us.Box, d.Why, err)
		}
		evs = append(evs, Event{At: now, Ev: EvFailed, Unit: unit, Attempt: us.Attempts, Agent: us.Agent, Box: us.Box, Cut: true,
			Note: "lost: stopped at the " + d.Why + "; a resume runs it again"})
	}
	return r.record(evs...)
}
