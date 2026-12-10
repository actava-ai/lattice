package main

// A unit opened in a campaign's view: its state, its findings,
// its summary and its whole step log, read from the results the campaign
// brought home when it has ended, else from this laptop for a local unit,
// else from the volume.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/findings"
	"github.com/actava-ai/lattice/internal/gridview"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/pool"
)

// Read limits: a unit's summary, its step log (the pod keeps its last
// 64 KiB, pod.progressTail) and the start of an evidence file.
const (
	summaryMax  = 64 << 10
	stepLogMax  = 128 << 10
	evidenceMax = 4 << 10
)

func (s *campaignSource) Detail(ctx context.Context, id string) (gridview.Detail, error) {
	st, err := s.state()
	if err != nil {
		return gridview.Detail{}, err
	}
	us := st.Units[id]
	d := gridview.Detail{Agent: us.Agent, Live: us.State == campaign.Running, Steps: true}
	d.Lines = append(d.Lines, unitStateLine(us)) // first: the view keeps it under its title
	if us.Note != "" {
		d.Lines = append(d.Lines, "last failure: "+us.Note)
	}
	for _, u := range s.spec.Units {
		if u.ID == id {
			live, _ := s.liveOf(us.Agent)
			d.Now = unitNowLine(u, us, live, time.Now())
			if u.Goal != "" {
				d.Lines = append(d.Lines, "tool: "+u.Tool+orModel(u.Model))
			}
			d.Lines = append(d.Lines, "goal: "+orDash(strings.TrimSpace(u.Goal+u.Cmd)))
			if len(u.Needs) > 0 {
				d.Lines = append(d.Lines, fmt.Sprintf("needs %d units: %s", len(u.Needs), strings.Join(u.Needs[:min(4, len(u.Needs))], ", ")))
			}
		}
	}
	for _, f := range campaign.FoldFeed(st, s.feedCopy()) {
		if f.Unit != id {
			continue
		}
		it := gridview.Item{ID: f.Short, Kind: f.Kind, Unit: id, State: gridview.Done, At: f.At, Text: f.Headline, Evidence: strings.TrimSpace(f.Evidence)}
		if f.Status != findings.Open {
			it.Status, it.Why = f.Status, f.Why
		} else if f.Importance == pool.High {
			it.State = gridview.Found
		}
		d.Items = append(d.Items, it)
	}
	// A file that cannot be read says so in the view; the rest still shows.
	// The results are read only once the campaign has ended or the unit has
	// stopped: `lattice campaign results` can bring them home mid-run, and a
	// running unit's copy there no longer changes.
	_, ended := s.hub()
	home := ended || us.State != campaign.Running
	text, err := s.answer(ctx, id, home, us.State == campaign.Done && s.resultsSay(us))
	if err != nil {
		d.Lines = append(d.Lines, "could not read summary.md: "+err.Error())
	}
	d.Files = strings.Split(strings.TrimRight(text, "\n"), "\n")
	if d.Log, d.LogAge, err = s.stepLog(ctx, id, home); err != nil {
		d.Lines = append(d.Lines, "could not read progress.log: "+err.Error())
	}
	return d, nil
}

// unitStateLine is a unit's state line: its state, attempt (and how many
// failed), spend, box and account.
func unitStateLine(us campaign.UnitState) string {
	where := "pod " + orDash(strings.TrimSpace(us.Box))
	if us.Box == campaign.LocalBox {
		where = gridview.LocalMark + " local"
	}
	if us.Account != "" {
		where += " · account " + us.Account
	}
	attempt := fmt.Sprintf("attempt %d", us.Attempts)
	if us.Fails > 0 {
		attempt += fmt.Sprintf(" (%d failed)", us.Fails)
	}
	return fmt.Sprintf("%s · %s · $%.3f · %s", us.State, attempt, us.SpendUSD, where)
}

// noSummary is a finished unit's line when its results came home without
// an answer: every unit, a shell line too, ends with a summary.md.
const noSummary = "no summary.md"

// wroteMax is the most file names a unit without an answer lists.
const wroteMax = 8

// wroteFiles is what a unit with no answer left in dir, by name, so its
// view says where its results are ("" when it left nothing). The user's
// steer notes and hidden files are not its work.
func wroteFiles(dir string) string {
	es, err := os.ReadDir(dir)
	if err != nil {
		return "" // nothing came home: the caller says so
	}
	var names []string
	for _, e := range es {
		n := e.Name()
		if n == campaign.SteerFile || strings.HasPrefix(n, ".") {
			continue
		}
		if e.IsDir() {
			n += "/"
		}
		names = append(names, n)
	}
	if len(names) > wroteMax {
		names = append(names[:wroteMax], fmt.Sprintf("and %d more", len(names)-wroteMax))
	}
	return strings.Join(names, ", ")
}

// answer is a unit's answer: from the results brought home, when home
// says to read them, else its summary.md. A done unit whose results say
// it left none (hollow) lists what it wrote; one that failed or stopped
// did not finish, so it is not told it forgot.
func (s *campaignSource) answer(ctx context.Context, id string, home, hollow bool) (string, error) {
	c, _ := s.hub()
	if home {
		dir := filepath.Join(campaign.ResultsDir(logx.Home(), s.id), id)
		if text := campaign.UnitText(dir, summaryMax); text != "" {
			return text, nil
		}
		if wrote := wroteFiles(dir); wrote != "" && hollow {
			return "(" + noSummary + "; it wrote " + wrote + ")", nil
		}
	}
	text, _, err := s.unitFile(ctx, id, "summary.md", summaryMax, false)
	if strings.TrimSpace(text) == "" && err == nil {
		text = "(no summary.md yet)"
		if c == nil {
			text = "(no answer came home)"
		}
	}
	return text, err
}

// stepLog is a unit's whole step log and how old it is: from
// the results when home says to read them, else from this laptop or the
// volume, where its pod copies it every minute.
func (s *campaignSource) stepLog(ctx context.Context, id string, home bool) (text, age string, err error) {
	if home {
		p := filepath.Join(campaign.ResultsDir(logx.Home(), s.id), id, "progress.log")
		if text, _, err := readLocal(p, stepLogMax, true); err == nil || !errors.Is(err, fs.ErrNotExist) {
			if _, ended := s.hub(); ended {
				return text, "brought home when the campaign ended", err
			}
			return text, "brought home with the results", err
		}
	}
	text, at, err := s.unitFile(ctx, id, "progress.log", stepLogMax, true)
	switch {
	case err != nil || text == "":
		return text, "", err
	case at.IsZero():
		return text, "at most a minute old", nil
	}
	return text, ageWords(time.Since(at)), nil
}

// ageWords is how old a copy is: "12 s old", "4 min old".
func ageWords(d time.Duration) string {
	if d < 2*time.Minute {
		return fmt.Sprintf("%d s old", int(max(0, d.Seconds())))
	}
	return fmt.Sprintf("%d min old", int(d.Minutes()))
}

// unitFile is a file of unit id's folder, at most n bytes (its end when
// end is set): this laptop's copy for a local unit (with when it was
// written), else the volume's while the campaign runs. A file that is in
// neither is "".
func (s *campaignSource) unitFile(ctx context.Context, id, name string, n int, end bool) (string, time.Time, error) {
	local := filepath.Join(localRoot(s.id), rel(pool.UnitDir(s.id, id)), name)
	text, at, err := readLocal(local, n, end)
	if err == nil || !errors.Is(err, fs.ErrNotExist) {
		return text, at, err
	}
	c, _ := s.hub()
	if c == nil {
		return "", time.Time{}, nil
	}
	text, err = c.ReadFile(ctx, pool.UnitDir(s.id, id)+"/"+name, n)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("read %s: %w", name, err)
	}
	return text, time.Time{}, nil
}

// readLocal is n bytes of the file at p, its start (its end, for a log,
// with end set), and when it was written.
func readLocal(p string, n int, end bool) (string, time.Time, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("read %s: %w", filepath.Base(p), err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", time.Time{}, fmt.Errorf("read %s: %w", filepath.Base(p), err)
	}
	cut := info.Size() > int64(n)
	if cut && end {
		if _, err := f.Seek(info.Size()-int64(n), io.SeekStart); err != nil {
			return "", time.Time{}, fmt.Errorf("read %s: %w", filepath.Base(p), err)
		}
	}
	b, err := io.ReadAll(io.LimitReader(f, int64(n)))
	if err != nil {
		return "", time.Time{}, fmt.Errorf("read %s: %w", filepath.Base(p), err)
	}
	text := string(b)
	switch {
	case cut && end:
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			text = text[i+1:] // from the first whole line
		}
		text = "… (the start is cut: the last " + fmt.Sprint(n>>10) + " KiB of " + p + ")\n" + text
	case cut:
		text += "\n… (cut at " + fmt.Sprint(n>>10) + " KiB: the file is " + p + ")"
	}
	return text, info.ModTime(), nil
}

// Evidence is the start of a finding's evidence file when it is on this
// laptop: in the results the campaign brought home, or a local unit's
// folder. Anything else is on the volume: "".
func (s *campaignSource) Evidence(_ context.Context, it gridview.Item) (string, error) {
	for _, p := range s.evidencePaths(it) {
		text, _, err := readLocal(p, evidenceMax, false)
		if err == nil || !errors.Is(err, fs.ErrNotExist) {
			return text, err
		}
	}
	return "", nil
}

// evidencePaths is where a finding's evidence would be on this laptop. A
// path on the volume maps into the results and the local mirror; a
// relative one is taken from its unit's folder. None leaves those folders.
func (s *campaignSource) evidencePaths(it gridview.Item) []string {
	results, mirror := campaign.ResultsDir(logx.Home(), s.id), localRoot(s.id)
	units := path.Dir(pool.UnitDir(s.id, "x")) + "/"
	ev := it.Evidence
	var out []string
	if path.IsAbs(ev) {
		ev = path.Clean(ev)
		if r, ok := strings.CutPrefix(ev, units); ok {
			out = append(out, inside(results, r))
		}
		if r, ok := strings.CutPrefix(ev, pool.Root+"/"); ok {
			out = append(out, inside(mirror, r))
		}
	} else {
		out = append(out, inside(filepath.Join(results, it.Unit), ev), inside(filepath.Join(mirror, rel(pool.UnitDir(s.id, it.Unit))), ev))
	}
	var keep []string
	for _, p := range out {
		if p != "" {
			keep = append(keep, p)
		}
	}
	return keep
}

// inside is r under base, or "" when r would leave it.
func inside(base, r string) string {
	p := filepath.Join(base, filepath.FromSlash(r))
	if !strings.HasPrefix(p, filepath.Clean(base)+string(filepath.Separator)) {
		return ""
	}
	return p
}

// History is a finding's replace chain and every change aimed at it, a line
// each, oldest first: time, short id, who, then its headline or the
// action, its status when it was withdrawn, and the replace links.
func (s *campaignSource) History(_ context.Context, id string) ([]string, error) {
	st, err := s.state()
	if err != nil {
		return nil, fmt.Errorf("read the campaign log: %w", err)
	}
	var lines []string
	for _, f := range findings.History(s.feedCopy(), campaign.FoldUnits(st), id) {
		lines = append(lines, historyLine(f))
		if f.Replaces != "" {
			lines = append(lines, "    replaces "+f.Replaces)
		}
		if f.ReplacedBy != "" {
			lines = append(lines, "    replaced by "+f.ReplacedBy)
		}
	}
	if len(lines) == 0 {
		return []string{"no history for " + id}, nil
	}
	return lines, nil
}

func historyLine(f findings.Finding) string {
	what := f.Headline
	if what == "" {
		what = f.Action
	}
	l := fmt.Sprintf("%s %s %s", f.At.Local().Format("15:04"), f.Who(), what)
	if f.Short != "" { // a change record has none
		l = fmt.Sprintf("%s %s %s %s", f.At.Local().Format("15:04"), f.Short, f.Who(), what)
	}
	if f.Status != findings.Open {
		l += " — " + f.Status
		if f.Why != "" {
			l += ": " + f.Why
		}
	}
	return l
}
