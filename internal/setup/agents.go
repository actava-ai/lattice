package setup

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"github.com/actava-ai/lattice/internal/prefs"
	"github.com/actava-ai/lattice/internal/theme"
)

// Permission answers.
const (
	permAsk   = "ask"   // each tool's own default: [defaults] mode = ""
	permEdits = "edits" // [profile.claude] mode = "accept-edits"
	permAuto  = "auto"  // [defaults] mode = "auto"
)

// asksAgents: full setup, with more than one tool to choose from.
func (r *runner) asksAgents() bool { return r.full && len(r.agents) > 1 }

// asksProfile: more than one installed profile to choose from. With one,
// it is the default without asking, when config.toml names none.
func (r *runner) asksProfile() bool {
	choices := r.profileChoices()
	if len(choices) == 1 && r.ans.profile == "" && r.cur.Profile == "" {
		r.ans.profile = choices[0]
	}
	return len(choices) > 1
}

// profileChoices are the profiles of the installed tools ticked (all of
// them when the tools were not asked).
func (r *runner) profileChoices() []string {
	var out []string
	for _, a := range r.agents {
		if a.Installed && (r.ans.agents == nil || slices.Contains(r.ans.agents, a.Command)) {
			out = append(out, a.Profiles...)
		}
	}
	return out
}

// askAgents is the agents multi-select; it writes nothing and narrows
// the default agent's list.
func askAgents(ctx context.Context, r *runner, back bool) error {
	var opts []option
	var on []bool
	for _, a := range r.agents {
		o := option{value: a.Command, label: a.Command, tag: "installed"}
		if !a.Installed {
			o.tag, o.hint = "", "not installed"
			if a.Install != "" {
				o.hint += r.st.sep() + a.Install
			}
		}
		opts = append(opts, o)
		on = append(on, (r.ans.agents == nil && a.Installed) || slices.Contains(r.ans.agents, a.Command))
	}
	v, err := r.pick(ctx, "Which coding agents do you use?", opts, on, frame{back: back})
	if err != nil {
		return err
	}
	r.ans.agents = v
	if r.ans.profile != "" && !slices.Contains(r.profileChoices(), r.ans.profile) {
		r.ans.profile = ""
		r.asked = slices.DeleteFunc(r.asked, func(id string) bool { return id == "profile" })
	}
	return nil
}

// askProfile picks [defaults] profile.
func askProfile(ctx context.Context, r *runner, back bool) error {
	choices := r.profileChoices()
	def := r.ans.profile
	if def == "" {
		def = r.cur.Profile
	}
	if !slices.Contains(choices, def) {
		def = "claude"
	}
	opts := make([]option, len(choices))
	for i, c := range choices {
		opts[i] = option{value: c, label: c}
	}
	v, err := r.choose(ctx, "Which agent should Claude start when you don't name one?", opts, def, frame{back: back})
	if err != nil {
		return err
	}
	r.ans.profile = v
	return nil
}

// askPermissions picks how local agents ask; running everything without
// asking shows what that means and needs a yes, else it asks again.
// Answering acknowledges that the grid's Claude and campaign units always
// run with bypassPermissions.
func askPermissions(ctx context.Context, r *runner, back bool) error {
	for {
		def := r.ans.perm
		if def == "" {
			def = r.currentPerm()
		}
		opts := []option{
			{value: permAsk, label: "Each tool's default"},
			{value: permEdits, label: "Edit files, ask before commands", rec: true},
			{value: permAuto, label: "Do everything without asking"},
		}
		v, err := r.choose(ctx, "How much may local agents do without asking you?", opts, def,
			frame{notes: []string{"The grid's Claude and campaign units always run without asking."}, back: back})
		if err != nil {
			return err
		}
		if v == permAuto {
			r.note("Without asking", theme.Waiting, []string{
				r.st.text("Local agents will edit any file and run any command with no prompt."),
			})
			p := &confirmPrompt{said: "Yes, without asking"}
			err := r.ask(ctx, "Allow it?", p, frame{back: true})
			if errors.Is(err, errBack) || (err == nil && !p.yes) {
				continue
			}
			if err != nil {
				return err
			}
		}
		r.ans.perm = v
		r.state.BypassAckAt = r.env.Now().UTC()
		return nil
	}
}

// currentPerm is the answer config.toml already gives, else the
// recommended one.
func (r *runner) currentPerm() string {
	c := r.cur
	switch {
	case c.ClaudeMode == "accept-edits":
		return permEdits
	case c.DefaultMode == "auto" && c.ClaudeMode == "auto":
		return permAuto
	case c.DefaultMode == "" && c.ClaudeMode == "" && c.ClaudeModeSet:
		return permAsk
	}
	return permEdits
}

// permConfig are the config.toml keys a permission answer changes.
func permConfig(perm string, c Current) []prefs.Edit {
	dm, cm := c.DefaultMode, ""
	switch perm {
	case permAsk:
		dm = ""
	case permEdits:
		if dm == permAuto {
			dm = ""
		}
		cm = "accept-edits"
	case permAuto:
		dm, cm = permAuto, permAuto
	default:
		return nil
	}
	var out []prefs.Edit
	if dm != c.DefaultMode {
		out = append(out, prefs.Edit{Table: "defaults", Key: "mode", Value: strconv.Quote(dm)})
	}
	claude := dm // what claude runs in after the defaults change
	if c.ClaudeModeSet {
		claude = c.ClaudeMode
	}
	if cm != claude {
		out = append(out, prefs.Edit{Table: "profile.claude", Key: "mode", Value: strconv.Quote(cm)})
	}
	return out
}

// permSaid is a permission answer in Next steps.
func permSaid(perm string) string {
	switch perm {
	case permAsk:
		return "each tool asks as it does by default"
	case permAuto:
		return "runs everything without asking"
	}
	return "edits allowed, commands ask"
}
