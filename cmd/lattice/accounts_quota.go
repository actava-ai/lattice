package main

// Reading an account's quota: the one-word call `lattice
// accounts test` makes under an account also says how much of its
// allowance is used, and what it said is kept for `lattice accounts ls`,
// the grid and the MCP tool. The grid's accounts page makes the same call
// when the user presses r. No secret is kept or printed: the call gets it
// in its environment, and the record holds shares and times.

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/actava-ai/lattice/internal/accounts"
	"github.com/actava-ai/lattice/internal/campaign"
	"github.com/actava-ai/lattice/internal/logx"
	"github.com/actava-ai/lattice/internal/pod"
)

// accountCall is one one-word call under an account: what its tool said,
// what the call said of the account's quota (nil: nothing) and the error.
// tryAccount is the real one; tests give their own.
type accountCall func(ctx context.Context, a accounts.Account) (string, *accounts.Reading, error)

// callWaitDelay is how long an account's call, cut off, may take to let
// go of its output before lattice stops waiting for it.
const callWaitDelay = 2 * time.Second

// machineAccount stands for this machine's own Claude login.
var machineAccount = accounts.Account{Name: accounts.ThisMachine, Kind: accounts.Machine}

// testTargets are the accounts `lattice accounts test [name]` calls: the
// one named, else all; with none signed in, this machine's own login.
func testTargets(home string, args []string) ([]accounts.Account, error) {
	as, err := accounts.Load(home)
	if err != nil {
		return nil, err
	}
	if len(args) == 0 {
		if len(as) == 0 {
			return []accounts.Account{machineAccount}, nil
		}
		return as, nil
	}
	for _, a := range as {
		if a.Name == args[0] {
			return []accounts.Account{a}, nil
		}
	}
	return nil, fmt.Errorf("no account %s", args[0])
}

// checkAccount makes call under account a and keeps what it said of the
// account's quota (keepReading); a failed call leaves the old reading and
// notes what the tool said. A call the caller gave up on (the grid
// closing mid-read) is no failure of the account, and notes nothing. An
// API key has no quota to keep. It returns what the tool said and the
// call's error.
func checkAccount(ctx context.Context, home string, a accounts.Account, call accountCall) (string, error) {
	said, quota, err := call(ctx, a)
	if !accounts.Metered(a.Kind) {
		return said, err
	}
	switch {
	case err == nil:
		return said, keepReading(home, a, quota)
	case errors.Is(ctx.Err(), context.Canceled):
		return said, err
	}
	why := cmp.Or(said, err.Error())
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		why = "its tool gave no answer in time" // not "signal: killed"
	}
	if kept := accounts.SaveReadFailure(home, a.Name, why, time.Now().UTC()); kept != nil {
		return said, fmt.Errorf("%w (and its failure was not kept: %w)", err, kept)
	}
	return said, err
}

// keepReading keeps what a call that worked said of account a's quota: a
// reading replaces the one before it, and a call that named no quota
// (nil) is kept as that. An API key has no quota to keep.
func keepReading(home string, a accounts.Account, quota *accounts.Reading) error {
	if !accounts.Metered(a.Kind) {
		return nil
	}
	r := accounts.Reading{At: time.Now().UTC()}
	if quota != nil {
		r = *quota
	}
	r.From = "a check"
	if err := accounts.SaveReading(home, a.Name, r); err != nil {
		return fmt.Errorf("keep the quota of %s: %w", a.Name, err)
	}
	return nil
}

// quotaLinesOf is account a's quota as `lattice accounts ls` words it;
// none when it cannot be read back, which ls says.
func quotaLinesOf(home string, a accounts.Account, now time.Time) []string {
	es, err := campaign.Accounts(home, accounts.Usage{}, now)
	if err != nil {
		return nil
	}
	for _, e := range es {
		if e.Name == a.Name {
			return e.QuotaLines(now)
		}
	}
	return nil
}

// claudeSaid reads the output of a `claude -p --output-format stream-json`
// call: what Claude said last, the quota the stream reported, and whether
// the call failed. With no result on the stream (the CLI itself failed),
// what it said is the output's last line that is not an event.
func claudeSaid(out []byte) (said string, quota *accounts.Reading, failed bool) {
	res, _ := pod.Meter(bytes.NewReader(out), io.Discard, "") // reading from memory cannot fail
	if res.Seen {
		return res.Said, res.Quota, res.IsError
	}
	for _, l := range slices.Backward(strings.Split(strings.TrimSpace(string(out)), "\n")) {
		if l = strings.TrimSpace(l); l != "" && !json.Valid([]byte(l)) {
			return l, res.Quota, true
		}
	}
	return res.Said, res.Quota, true
}

// takeRollout reads the quota out of the newest rollout file a Codex run
// started at since wrote under codexHome, and removes that file and the
// date folders it left empty: the run was lattice's one-word check, not a
// session to keep. Nothing else in the login's folder is touched: not an
// older session, not Codex's own index of sessions, which may keep a line
// for the check. nil when the run wrote no rollout, or its rollout names
// no quota.
func takeRollout(codexHome string, since, now time.Time) *accounts.Reading {
	sessions := filepath.Join(codexHome, "sessions")
	newest, at := "", since.Truncate(time.Second) // a file system may keep whole seconds
	// A missing sessions folder walks nothing: the run wrote no rollout.
	_ = filepath.WalkDir(sessions, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasPrefix(d.Name(), "rollout-") || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil //nolint:nilerr // an unreadable folder holds no rollout of this run
		}
		if info, err := d.Info(); err == nil && !info.ModTime().Before(at) {
			newest, at = path, info.ModTime()
		}
		return nil
	})
	if newest == "" {
		return nil
	}
	defer func() {
		if os.Remove(newest) != nil {
			return // still there: its folders are not empty
		}
		// Its day, month and year, each only when nothing else is in it
		// (os.Remove refuses a folder that holds anything).
		dir := filepath.Dir(newest)
		for dir != sessions && strings.HasPrefix(dir, sessions+string(filepath.Separator)) {
			if os.Remove(dir) != nil {
				break
			}
			dir = filepath.Dir(dir)
		}
	}()
	f, err := os.Open(newest)
	if err != nil {
		return nil
	}
	defer f.Close()
	r, ok := accounts.CodexReading(f, now)
	if !ok {
		return nil
	}
	return &r
}

// writeAccountsJSON prints the accounts as `lattice accounts ls --json`
// does: each with its state, its quota record and, for an API key, what
// lattice spent under it.
func writeAccountsJSON(w io.Writer, es []accounts.Entry) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(es); err != nil {
		return fmt.Errorf("accounts ls: %w", err)
	}
	return nil
}

// quotaReader reads accounts' quota again for a grid source (r on the
// accounts page), with the call lattice accounts test makes.
type quotaReader struct {
	call accountCall // nil: tryAccount
}

// read makes the call under account name in home and keeps its reading.
func (q quotaReader) read(ctx context.Context, home, name string) error {
	as, err := accounts.Load(home)
	if err != nil {
		return err
	}
	if len(as) == 0 {
		as = []accounts.Account{machineAccount}
	}
	call := q.call
	if call == nil {
		call = tryAccount
	}
	for _, a := range as {
		if a.Name == name {
			_, err := checkAccount(ctx, home, a, call)
			return err
		}
	}
	return fmt.Errorf("no account %s", name)
}

// ReadQuota reads account name's quota again (r on the accounts page).
func (s *campaignSource) ReadQuota(ctx context.Context, name string) error {
	return quotaReader{}.read(ctx, logx.Home(), name)
}
