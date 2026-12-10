package main

// The wizard's view of the coding tools and of config.toml:
// lookups and reads only, nothing runs but the Daytona and E2B keys' checks.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/conf"
	"github.com/actava-ai/lattice/internal/daytonax"
	"github.com/actava-ai/lattice/internal/e2bx"
	"github.com/actava-ai/lattice/internal/lattice"
	"github.com/actava-ai/lattice/internal/prefs"
	"github.com/actava-ai/lattice/internal/setup"
	"github.com/actava-ai/lattice/internal/tools"
)

// codexCmd is the Codex CLI, looked up for the wizard's OpenAI hint.
const codexCmd = "codex"

// agentInstall is the line that installs each built-in tool, shown when a
// user ticks one that is missing; lattice never runs it.
var agentInstall = map[string]string{
	"claude":  setup.ClaudeInstall,
	"copilot": "npm install -g @github/copilot",
	"vibe":    "uv tool install mistral-vibe",
	"pi":      "npm install -g @mariozechner/pi-coding-agent",
	codexCmd:  codexSpec.Hint,
	"hermes":  "curl -fsSL https://hermes-agent.nousresearch.com/install.sh | bash",
}

// setupAgents are the tools the built-in profiles run, one row per
// command (copilot runs copilot and claude-copilot), claude first, each
// looked up as a spawn would.
func setupAgents(env doctorEnv) []setup.Agent {
	def, err := conf.Parse(tools.Defaults)
	if err != nil {
		return nil
	}
	pr, _ := prefs.Load()                            // a broken config.toml is lattice doctor's to report
	ps, _ := tools.LoadWith(env.home, pr.ToolsDoc()) // the built-in profiles load regardless
	f := &lattice.Lattice{Home: env.home, Exe: env.exe, Profiles: ps, Prefs: pr, LookCmd: env.look}
	var out []setup.Agent
	for _, n := range tools.Names(ps) {
		p := ps[n]
		if _, builtin := def[n]; !builtin || n == "fake" {
			continue
		}
		i := slices.IndexFunc(out, func(a setup.Agent) bool { return a.Command == p.Command })
		if i < 0 {
			out = append(out, setup.Agent{Command: p.Command, Install: agentInstall[p.Command],
				Installed: f.CheckCommand(n, p, prefs.DriverTmux) == nil})
			i = len(out) - 1
		}
		out[i].Profiles = append(out[i].Profiles, n)
	}
	slices.SortStableFunc(out, func(a, b setup.Agent) int {
		switch {
		case a.Command == "claude":
			return -1
		case b.Command == "claude":
			return 1
		}
		return 0
	})
	for i, a := range out { // the profile named after its command first
		slices.SortStableFunc(out[i].Profiles, func(x, y string) int {
			return b2i(y == a.Command) - b2i(x == a.Command)
		})
	}
	return out
}

// setupCurrent is what config.toml sets now.
func setupCurrent() (setup.Current, error) {
	pr, err := prefs.Load()
	if err != nil {
		return setup.Current{}, err
	}
	c := setup.Current{Profile: pr.DefaultProfile(), DefaultMode: pr.For("").Mode, ClaudeMode: pr.For("claude").Mode}
	_, c.ClaudeModeSet = pr.ToolsDoc()["claude"]["mode"]
	for _, n := range pr.PoolNames() {
		pc, err := pr.Pool(n)
		if err != nil {
			return c, err
		}
		local := "auto"
		switch {
		case pc.LocalAgents == 0:
			local = "off"
		case pc.LocalAgents > 0:
			local = strconv.Itoa(pc.LocalAgents)
		}
		c.Pools = append(c.Pools, setup.Pool{Name: n, Provider: pc.Provider, E2BPlan: pc.E2BPlan, Max: pc.Max, Local: local,
			GPU: pc.GPU != "" || pc.WorkerGPU != "", Region: pc.Region, Secrets: pc.Secrets})
	}
	return c, nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// checkDaytona is the wizard's Daytona key check: the key given, or with
// key "" the one DAYTONA_API_KEY or the key file holds, read for its
// scopes and its organization's sandboxes at once. Daytona's errors become
// the ones setup tells apart: refused, short of scopes, or not reached.
func checkDaytona(ctx context.Context, home, key string) (setup.DaytonaAccount, error) {
	if key == "" {
		k, _, err := daytonax.Key(home)
		if err != nil {
			return setup.DaytonaAccount{}, fmt.Errorf("read the Daytona key: %w", err)
		}
		key = k
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	a, err := daytonax.Check(ctx, key)
	var scopes daytonax.MissingScopes
	var api *daytonax.APIError
	switch {
	case errors.Is(err, daytonax.ErrUnauthorized):
		return setup.DaytonaAccount{}, setup.ErrDaytonaRefused
	case errors.As(err, &scopes):
		return setup.DaytonaAccount{}, setup.DaytonaScopes(scopes)
	case errors.As(err, &api) && api.Status == http.StatusForbidden:
		return setup.DaytonaAccount{}, setup.DaytonaScopes(nil)
	case errors.As(err, &api):
		why := strings.TrimSpace(api.Code + " " + api.Message)
		if why == "" {
			why = http.StatusText(api.Status)
		}
		return setup.DaytonaAccount{}, setup.DaytonaAnswered(why)
	case err != nil:
		return setup.DaytonaAccount{}, err
	}
	return setup.DaytonaAccount{Concurrent: a.Concurrent}, nil
}

// checkE2B is the wizard's E2B key check: the key given, or with key ""
// the one E2B_API_KEY or the key file holds. E2B's errors become the ones
// setup tells apart: refused, answered, or not reached.
func checkE2B(ctx context.Context, home, key string) error {
	if key == "" {
		k, _, err := e2bx.Key(home)
		if err != nil {
			return fmt.Errorf("read the E2B key: %w", err)
		}
		key = k
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	err := e2bx.Check(ctx, key)
	var api *e2bx.APIError
	switch {
	case errors.Is(err, e2bx.ErrUnauthorized):
		return setup.ErrE2BRefused
	case errors.As(err, &api):
		why := strings.TrimSpace(api.ErrorCode + " " + api.Message)
		if why == "" {
			why = http.StatusText(api.Status)
		}
		return setup.E2BAnswered(why)
	}
	return err
}
