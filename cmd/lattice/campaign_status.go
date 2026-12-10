package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/termui"
)

func campaignStatus(ctx context.Context, args []string) error {
	return campaignStatusAt(ctx, args, time.Now())
}

// campaignStatusAt is campaignStatus by the clock now, which a test pins:
// the pace is of the 10 minutes before it.
func campaignStatusAt(_ context.Context, args []string, now time.Time) error {
	fs := quietFlags("campaign status")
	asJSON := fs.Bool("json", false, "print JSON")
	if len(args) == 0 {
		return oneID(args)
	}
	if err := parseFlags(fs, args[1:]); err != nil {
		return err
	}
	spec, log, err := loadCampaign(args[0])
	if err != nil {
		return err
	}
	evs, err := log.Read()
	if err != nil {
		return err
	}
	st := campaign.Replay(spec, evs)
	sum := campaign.Status(logx.Home(), args[0], spec, st)
	if *asJSON {
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"schema": 1, "id": args[0], "summary": sum, "units": st.Units})
	}
	f := factsOf(sum, st, evs, true, now)
	if o := termui.New(os.Stdout); o.Rich {
		writeCampaignHead(os.Stdout, o, args[0], spec, sum, st, f)
		writeUnitsRich(os.Stdout, o, spec, st)
		return nil
	}
	fmt.Printf("campaign %s (pool %s): %s\n", args[0], spec.Pool, statusLine(args[0], sum, st))
	// What the dashboard says only on a wide screen: the cost of
	// a unit and, only while the campaign runs, the pace of the last 10
	// minutes (an ended one has none to keep).
	if f.perUnit != "" {
		fmt.Printf("  cost: %s\n", f.perUnit)
	}
	if f.pace != "" && sum.State == "running" {
		fmt.Printf("  pace: %s\n", f.pace)
	}
	if rules := spec.WatchLine(); rules != "" {
		fmt.Printf("  watch: %s\n", rules)
	}
	shown := 0
	for _, u := range spec.Units {
		us := st.Units[u.ID]
		if len(spec.Units) > 30 && us.State == campaign.Done && !us.Recovered() {
			continue // a big campaign lists only what is not plainly done
		}
		if shown++; shown > 60 {
			fmt.Println("  …")
			break
		}
		fmt.Printf("  %-28s %-8s attempts %d  fails %d  $%.3f  %s\n", u.ID, us.State, us.Attempts, us.Fails, us.SpendUSD, us.Note)
	}
	return nil
}

func campaignLs(_ context.Context, args []string) error {
	if len(args) > 0 {
		return extraArg(args[0])
	}
	ids, err := campaign.List(logx.Home())
	if err != nil {
		return err
	}
	if o := termui.New(os.Stdout); o.Rich {
		writeCampaignsRich(os.Stdout, o, ids)
		return nil
	}
	for _, id := range ids {
		spec, st, err := campaign.Current(logx.Home(), id)
		if err != nil {
			continue
		}
		fmt.Printf("%-20s pool %-10s %s\n", id, spec.Pool, statusLine(id, campaign.Status(logx.Home(), id, spec, st), st))
	}
	return nil
}

// statusLine is a campaign's summary line; one whose runner stopped says
// why, if it knows, and how to resume it.
func statusLine(id string, sum campaign.Summary, st *campaign.State) string {
	line := sum.Line()
	if sum.State != campaign.RunnerStopped {
		return line
	}
	dir := campaign.Dir(logx.Home(), id)
	if why := campaign.StartFailure(dir, st); why != "" {
		line += " · its start failed: " + why
	} else if b, ok := campaign.ReadBeat(dir); ok {
		line += " · last step " + span(time.Since(b.At)) + " ago"
	}
	return line + " (" + campaign.ResumeHint(id) + ")"
}
