package mcp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/pool"
	"github.com/actava-ai/lattice/internal/sysx"
)

// runWait is how long run waits for the orchestrator to write its campaign
// directory, or to fail, before it answers.
const runWait = 15 * time.Second

// poolRun starts a campaign from the TOML in text (name: its id) as a
// background `lattice campaign run`, so the admiral can start remote work and
// `lattice grid` shows it. With no text it resumes campaign name. A campaign
// must name a budget: it spends money until it ends.
func poolRun(s *Server, a args) (string, error) {
	id := a.Name
	if strings.TrimSpace(a.Text) == "" {
		if id == "" {
			return "", errors.New("text: the campaign file (TOML), or name alone to resume a campaign")
		}
		if _, _, err := campaign.Load(s.F.Home, id); err != nil {
			return "", err
		}
		return startCampaign(s, id, "resume", id)
	}
	spec, err := campaign.Parse(a.Text)
	if err != nil {
		return "", fmt.Errorf("campaign file: %w", err)
	}
	if spec.Budget <= 0 {
		return "", errors.New(`campaign file: set budget_usd under [campaign] (and unit_budget_usd for goal units): a campaign spends until it ends`)
	}
	if id == "" {
		id = "c" + time.Now().Format("0102-1504")
	}
	if !pool.ValidName(id) || len(id) > 20 {
		return "", fmt.Errorf("name %q: a campaign id is lowercase letters, digits and -, at most 20", id)
	}
	if _, err := os.Stat(campaign.Dir(s.F.Home, id)); err == nil {
		return "", fmt.Errorf("campaign %s exists: pick another name, or run with name=%s and no text to resume it", id, id)
	}
	dir := filepath.Join(s.F.Home, "campaign-files")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("campaign file: %w", err)
	}
	file := filepath.Join(dir, id+".toml")
	if err := os.WriteFile(file, []byte(a.Text), 0o600); err != nil {
		return "", fmt.Errorf("campaign file: %w", err)
	}
	return startCampaign(s, id, "run", file, "--id", id, "--admiral", s.Admiral)
}

// startCampaign is StartCampaign with the server's home and binary.
func startCampaign(s *Server, id, verb string, args ...string) (string, error) {
	return StartCampaign(s.F.Home, s.F.Exe, id, verb, args...)
}

// StartCampaign runs `exe campaign <verb> args...` detached, its output
// in campaign-files/<id>.log under home, and waits until the campaign's log
// exists or the process ends. The grid starts a retried campaign's runner
// through it too.
func StartCampaign(home, exe, id, verb string, args ...string) (string, error) {
	logPath := filepath.Join(home, "campaign-files", id+".log")
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return "", fmt.Errorf("campaign log: %w", err)
	}
	out, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return "", fmt.Errorf("campaign log: %w", err)
	}
	defer out.Close()
	cmd := exec.Command(exe, append([]string{"campaign", verb}, args...)...) //nolint:noctx // the orchestrator outlives this call: it runs until the campaign ends
	sysx.Detach(cmd)
	cmd.Env = sysx.DropOwner(nil)
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("start the campaign: %w", err)
	}
	since := time.Now().UTC()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	state := filepath.Join(campaign.Dir(home, id), "state.jsonl")
	deadline := time.After(runWait)
	for {
		select {
		case err := <-done:
			if _, serr := os.Stat(state); serr == nil && err == nil {
				return fmt.Sprintf("campaign %s: ran and ended already; see lattice_pool campaign name=%s", id, id), nil
			}
			if err == nil {
				err = errors.New("exit 0")
			}
			b, _ := os.ReadFile(logPath)
			return "", fmt.Errorf("campaign %s ended at once (%w): %s", id, err, strings.ReplaceAll(lastLines(strings.TrimSpace(string(b)), 5), "\n", " | "))
		case <-deadline:
			return fmt.Sprintf("campaign %s: %s, still starting (log %s). The user sees it with `lattice grid`; follow it with lattice_pool campaign name=%s.", id, verb, logPath, id), nil
		case <-time.After(500 * time.Millisecond):
			if started(state, since) {
				return fmt.Sprintf("campaign %s: started (pid %d, log %s). The user sees it live with `lattice grid`; follow it with lattice_pool campaign name=%s, stop it with lattice_pool stop.", id, cmd.Process.Pid, logPath, id), nil
			}
		}
	}
}

// started reports whether the campaign's log exists and holds no failed
// start since this call began: a runner whose start fails writes the log
// with its end event, and the process's exit then says why.
func started(state string, since time.Time) bool {
	if _, err := os.Stat(state); err != nil {
		return false
	}
	evs, err := campaign.Log{Path: state}.Read()
	if err != nil {
		return false
	}
	for _, e := range evs {
		if e.Ev == campaign.EvEnded && !e.At.Before(since.Truncate(time.Second)) {
			return false
		}
	}
	return true
}

// resultsWait bounds bringing a campaign's results home on demand.
const resultsWait = 3 * time.Minute

// poolResults is a finished campaign's report and units' answers (name=id,
// agent=one unit), read from the copy its orchestrator brought home; a
// campaign from before that copy existed is fetched off the volume first.
func poolResults(s *Server, a args) (string, error) {
	if a.Name == "" {
		return "", errors.New("name: the campaign id (lattice_pool campaigns)")
	}
	var unit []string
	if a.Agent != "" {
		unit = []string{a.Agent}
	}
	text, err := campaign.ResultsText(s.F.Home, a.Name, unit...)
	if err == nil {
		return text, nil
	}
	if _, serr := os.Stat(campaign.ResultsDir(s.F.Home, a.Name)); serr == nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), resultsWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.F.Exe, append([]string{"campaign", "results", a.Name, "--fetch"}, unit...)...)
	cmd.Env = sysx.DropOwner(nil)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("bring %s's results home: %w: %s", a.Name, err, lastLines(strings.TrimSpace(string(out)), 5))
	}
	return string(out), nil
}
