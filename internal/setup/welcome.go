package setup

import (
	"context"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/logo"
)

// welcomeLines follow the mark: the word after the line's name, then two
// dim lines under it.
var welcomeLines = [3]string{
	"setup",
	"Coding agents side by side here, campaigns of hundreds in the cloud.",
	"About a minute. Ctrl-C quits; nothing is saved until the end.",
}

// header is the largest mark the terminal's width fits, the cube beside the
// word (the splash, else the medium one), when it draws Unicode, then
// "setup" and the two dim lines under it. A narrower or ASCII terminal gets
// the 1-row mark with "setup" after its word and the dim lines set under the
// word. The mark's rows are cut to the width; the dim lines wrap.
func (r *runner) header() []string {
	w := r.width() - 1
	var out []string
	indent := ""
	if s, ok := logo.Fit(w, logo.Splash.Height()); !r.st.ascii && ok && s != logo.Line {
		out = append(strings.Split(logo.Render(s, false), "\n"), "", r.st.bold(welcomeLines[0]))
	} else {
		indent = strings.Repeat(" ", ansi.StringWidth(logo.Plain(logo.Line, true)[0])-len("lattice"))
		out = []string{logo.Render(logo.Line, r.st.ascii) + " " + r.st.bold(welcomeLines[0])}
	}
	for i := range out {
		out[i] = ansi.Truncate(out[i], w, "")
	}
	for _, l := range welcomeLines[1:] {
		for _, p := range wrapHang(r.st.idle(l), w-len(indent), 0) {
			out = append(out, indent+p)
		}
	}
	return out
}

// welcome is the mark with the title and two dim lines beside it, the
// rail opened, and the first question: quick, full, or,
// where the home already works, keep it.
func (r *runner) welcome(ctx context.Context) (string, error) {
	works := r.works(ctx)
	r.say("")
	r.sayHeader()
	r.say("")
	r.say(r.st.top(""))
	opts := []option{
		{value: "quick", label: "Quick setup", hint: "Claude, default agent, permissions", rec: !works},
		{value: "full", label: "Full setup", hint: "also cloud campaigns and their accounts"},
	}
	def := "quick"
	if works {
		opts = append(opts, option{value: "keep", label: "Keep my setup", hint: "open the grid"})
		def = "keep"
	}
	return r.choose(ctx, "How do you want to set up?", opts, def, frame{})
}

// works says the lattice home was set up before and nothing required is
// missing, so Keep my setup is offered.
func (r *runner) works(ctx context.Context) bool {
	_, set, _ := LoadState(r.env.Home)
	as, _ := r.env.Accounts()
	if !set && len(as) == 0 && len(r.cur.Pools) == 0 {
		return false
	}
	if Required(r.env.Machine(ctx)) || r.env.Claude(ctx).Level == Fail {
		return false
	}
	r.loadAuth(ctx)
	return r.auth.LoggedIn || r.authErr != nil
}
