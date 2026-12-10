package setup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/actava-ai/lattice/internal/pool"
	"github.com/actava-ai/lattice/internal/prefs"
	"github.com/actava-ai/lattice/internal/theme"
)

// edits are the config.toml keys the answers change, in the order they
// are written: [defaults], [profile.claude], then the pool.
func (r *runner) edits() []prefs.Edit {
	var out []prefs.Edit
	if r.ans.profile != "" && r.ans.profile != r.cur.Profile {
		out = append(out, prefs.Edit{Table: "defaults", Key: "profile", Value: strconv.Quote(r.ans.profile)})
	}
	out = append(out, permConfig(r.ans.perm, r.cur)...)
	if !r.ans.newPool() || r.ans.pool == "" {
		return out
	}
	t := "pools." + r.ans.pool
	var old *Pool
	for i, p := range r.cur.Pools {
		if p.Name == r.ans.pool {
			old = &r.cur.Pools[i]
		}
	}
	// provider first; Modal is the default, so a new Modal pool leaves it
	// out, and a switch back to Modal names it (prefs cannot delete a key).
	prov := providerOf(r.ans.provider)
	if (old == nil && prov != pool.ProviderModal) || (old != nil && providerOf(old.Provider) != prov) {
		out = append(out, prefs.Edit{Table: t, Key: "provider", Value: strconv.Quote(prov)})
	}
	if prov == pool.ProviderE2B && (old == nil || old.E2BPlan != r.ans.plan) {
		out = append(out, prefs.Edit{Table: t, Key: "e2b_plan", Value: strconv.Quote(r.ans.plan)})
	}
	if old == nil {
		out = append(out, prefs.Edit{Table: t, Key: "profile", Value: `"claude"`})
	}
	if old == nil || old.Max != r.ans.max {
		out = append(out, prefs.Edit{Table: t, Key: "max", Value: strconv.Quote(strconv.Itoa(r.ans.max))})
	}
	if old == nil || old.Local != r.ans.local {
		out = append(out, prefs.Edit{Table: t, Key: "local_agents", Value: strconv.Quote(r.ans.local)})
	}
	return out
}

// editLines are the edits as the review lists them: a table head before
// its keys, a new key marked + in Working, a changed one ~ in Waiting
// with the value it had.
func (r *runner) editLines(edits []prefs.Edit) []string {
	var out []string
	table := ""
	for _, e := range edits {
		if e.Table != table {
			if table != "" {
				out = append(out, "")
			}
			table = e.Table
			out = append(out, r.st.idle("["+table+"]"))
		}
		line := r.st.fg(theme.Working, false, "+") + " " + r.st.text(e.Key+" = "+e.Value)
		if old, ok := r.was(e); ok {
			line = r.st.fg(theme.Waiting, false, "~") + " " + r.st.text(e.Key+" = "+e.Value) + "  " + r.st.idle("was "+old)
		}
		out = append(out, line)
	}
	return out
}

// was is the value config.toml gives e's key now, when it sets one.
func (r *runner) was(e prefs.Edit) (string, bool) {
	c := r.cur
	switch {
	case e.Table == "defaults" && e.Key == "profile":
		return strconv.Quote(c.Profile), c.Profile != ""
	case e.Table == "defaults" && e.Key == "mode":
		return strconv.Quote(c.DefaultMode), c.DefaultMode != ""
	case e.Table == "profile.claude" && e.Key == "mode":
		return strconv.Quote(c.ClaudeMode), c.ClaudeModeSet
	}
	for _, p := range c.Pools {
		switch {
		case e.Table != "pools."+p.Name:
		case e.Key == "provider":
			return strconv.Quote(providerOf(p.Provider)), true
		case e.Key == "e2b_plan":
			return strconv.Quote(p.E2BPlan), p.E2BPlan != ""
		case e.Key == "max":
			return strconv.Quote(strconv.Itoa(p.Max)), true
		case e.Key == "local_agents":
			return strconv.Quote(p.Local), true
		}
	}
	return "", false
}

// review is the review screen: every config.toml change at once, then Save,
// Change something or Quit without saving. ok false ends the run with res.
func (r *runner) review(ctx context.Context, qs []question) (res Result, ok bool, err error) {
	for {
		edits := r.edits()
		if len(edits) == 0 {
			r.skip("Review")
			return Result{}, true, nil
		}
		if r.curErr != nil {
			r.space()
			r.say(r.st.failed("config.toml does not read, so nothing was written: " + r.curErr.Error()))
			return Result{}, true, nil //nolint:nilerr // a broken config.toml is shown; the run goes on without writing it
		}
		r.enter("Review")
		r.note(tilde(r.env.Config), theme.Idle, r.editLines(edits))
		v, err := r.choose(ctx, "Save these changes?", []option{
			{value: "save", label: "Save", rec: true},
			{value: "change", label: "Change something"},
			{value: "quit", label: "Quit without saving"},
		}, "save", frame{})
		switch {
		case err != nil:
			res, err := r.stopped(err)
			return res, false, err
		case v == "save":
			return Result{}, true, r.write(edits)
		case v == "quit":
			r.end(r.st.text("Nothing written to config.toml."))
			r.state.Wizard = WizardVersion
			return Result{Stopped: true}, false, r.saveState()
		}
		if err := r.change(ctx, qs); err != nil && !errors.Is(err, errBack) {
			res, err := r.stopped(err)
			return res, false, err
		}
	}
}

// change asks which answer to change, asks it again, and goes back to the
// review; Esc goes back to the review.
func (r *runner) change(ctx context.Context, qs []question) error {
	var opts []option
	for _, id := range r.asked {
		for _, q := range qs {
			if q.id == id && !q.action && q.label != "" {
				opts = append(opts, option{value: q.id, label: q.label})
			}
		}
	}
	if len(opts) == 0 {
		return nil
	}
	id, err := r.choose(ctx, "Change which answer?", opts, "", frame{back: true})
	if err != nil {
		return err
	}
	return r.redo(ctx, qs, id)
}

// write backs config.toml up, writes the edits in place and prints how
// to undo it.
func (r *runner) write(edits []prefs.Edit) error {
	path := r.env.Config
	old, err := os.ReadFile(path)
	exists := err == nil
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read %s: %w", path, err)
	}
	backup := ""
	if exists {
		backup = path + ".lattice-backup-" + r.env.Now().Format("20060102-150405")
		if err := os.WriteFile(backup, old, 0o600); err != nil {
			return fmt.Errorf("back up %s: %w", path, err)
		}
	}
	if err := prefs.SetKeys(path, edits); err != nil {
		return fmt.Errorf("save setup: %w", err)
	}
	undo := "Undo: rm " + tilde(path)
	if exists {
		undo = "Restore: cp " + tilde(backup) + " " + tilde(path)
	}
	r.fact("Saved to "+tilde(path), undo)
	return nil
}

// tilde writes the home directory as ~.
func tilde(p string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	if rel, err := filepath.Rel(home, p); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.Join("~", rel)
	}
	return p
}
