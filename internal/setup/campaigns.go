package setup

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/actava-ai/lattice/internal/pool"
	"github.com/actava-ai/lattice/internal/poolctl"
	"github.com/actava-ai/lattice/internal/theme"
)

const modalInstall = "pip install modal && modal setup"

func credsItem(ok bool) Item {
	if ok {
		return Item{Name: "Modal credentials", Detail: "found", Level: OK}
	}
	return Item{Name: "Modal credentials", Detail: "not found", Fix: modalInstall, Level: Warn}
}

func binaryItem(env Env) Item {
	if env.PoolBinary() == nil {
		return Item{Name: "sandbox binary", Detail: "found", Level: OK}
	}
	home := ""
	if env.HomeSet {
		home = "LATTICE_HOME=" + tilde(env.Home) + " "
	}
	// A source checkout builds it; a release install comes with it. The
	// line names no home it can say as ~.
	if repo, ok := env.SourceRepo(); ok {
		return Item{Name: "sandbox binary", Detail: "not built", Fix: "cd " + repo + " && " + home + "make pool-binary", Level: Warn}
	}
	fix := strings.Replace(poolctl.InstallLine, "| sh", "| "+home+"sh", 1)
	return Item{Name: "sandbox binary", Detail: "not installed: the install line puts it there", Fix: fix, Level: Warn}
}

func detectCampaigns(env Env) []Item {
	cur, err := env.Current()
	switch {
	case err != nil:
		return []Item{{Name: "config.toml", Detail: err.Error(), Fix: "fix the file; see examples/config.toml.example", Level: Warn}}
	case len(cur.Pools) == 0:
		return []Item{{Name: "campaigns", Detail: "no pool: campaigns need Modal, Daytona or E2B", Fix: "lattice setup campaigns", Level: Warn}}
	}
	var names []string
	inUse := map[string]bool{}
	for _, p := range cur.Pools {
		names = append(names, p.Name+" ("+poolProvider(p)+")")
		inUse[providerOf(p.Provider)] = true
	}
	out := []Item{{Name: "pools", Detail: strings.Join(names, ", "), Level: OK}}
	if inUse[pool.ProviderModal] {
		out = append(out, credsItem(env.ModalCreds()))
	}
	if inUse[pool.ProviderDaytona] {
		out = append(out, daytonaCheckItem(env))
	}
	if inUse[pool.ProviderE2B] {
		out = append(out, e2bCheckItem(env))
	}
	return append(out, binaryItem(env))
}

// providerOf is p with "" read as Modal, the default.
func providerOf(p string) string {
	if p == "" {
		return pool.ProviderModal
	}
	return p
}

// providerName is a provider as the screens name it.
func providerName(p string) string {
	switch providerOf(p) {
	case pool.ProviderDaytona:
		return "Daytona"
	case pool.ProviderE2B:
		return "E2B"
	}
	return "Modal"
}

// poolProvider is p's provider as the screens name it, with the plan on
// E2B ("E2B Hobby"), which caps the pool.
func poolProvider(p Pool) string {
	if providerOf(p.Provider) == pool.ProviderE2B && p.E2BPlan != "" {
		return "E2B " + e2bPlanOf(p.E2BPlan).label
	}
	return providerName(p.Provider)
}

// askCampaigns is the campaigns step: a
// campaign runs on a pool at Modal, Daytona or E2B; the grid runs agents on
// this machine without one.
// An existing pool is kept unless the user changes it. A provider changed
// here from the review, or one not ready, has its check run again, and a
// new provider's sandboxes at once are asked again.
func askCampaigns(ctx context.Context, r *runner, back bool) error {
	was, wasOK := r.ans.provider, r.ans.providerOK
	var err error
	if len(r.cur.Pools) > 0 {
		err = r.askKeepPool(ctx, back)
	} else {
		err = r.askNewPool(ctx, back)
	}
	if err != nil {
		return err
	}
	moved := r.ans.provider != was
	if moved {
		r.ans.max = 0
	}
	if moved || !wasOK {
		r.asked = slices.DeleteFunc(r.asked, func(id string) bool { return id == "provider" || (moved && id == "max") })
	}
	return nil
}

// askNewPool asks for a provider when no pool is set up; the one whose
// credentials are already here is recommended.
func (r *runner) askNewPool(ctx context.Context, back bool) error {
	modal := option{value: pool.ProviderModal, label: "Modal", hint: "runs modal setup"}
	if r.env.ModalCreds() {
		modal.tag, modal.hint, modal.rec = "signed in", "", true
	}
	daytona := option{value: pool.ProviderDaytona, label: "Daytona", hint: "paste an API key"}
	if _, ok := r.daytonaFound(); ok {
		daytona.tag, daytona.hint, daytona.rec = "key found", "", !modal.rec
	}
	e2b := option{value: pool.ProviderE2B, label: "E2B", hint: "paste an API key"}
	if _, ok := r.e2bFound(); ok {
		e2b.tag, e2b.hint, e2b.rec = "key found", "", !modal.rec && !daytona.rec
	}
	def := r.ans.campaigns
	if def == "new" {
		def = r.ans.provider
	}
	v, err := r.choose(ctx, "Run campaigns in the cloud?", []option{
		{value: "later", label: "Not now", rec: !modal.rec && !daytona.rec && !e2b.rec}, modal, daytona, e2b,
	}, def, frame{notes: []string{"A campaign runs many agents in cloud sandboxes, on your own Modal, Daytona or E2B account."}, back: back})
	if err != nil {
		return err
	}
	r.ans.campaigns, r.ans.provider = "new", v
	if v == "later" {
		r.ans.campaigns, r.ans.provider = "later", ""
	}
	return nil
}

// askKeepPool shows the pool set up and asks to keep it; Change it asks
// its provider again, the current one recommended. Esc there goes back to
// Keep this pool?.
func (r *runner) askKeepPool(ctx context.Context, back bool) error {
	p := r.cur.Pools[0]
	r.note("Campaign pool", theme.Working, poolLines(r.st, p))
	def := r.ans.campaigns
	for {
		v, err := r.choose(ctx, "Keep this pool?",
			[]option{{value: "keep", label: "Keep it", rec: true}, {value: "change", label: "Change it"}}, def, frame{back: back})
		if err != nil {
			return err
		}
		if v == "keep" {
			r.ans.campaigns, r.ans.provider = v, ""
			return nil
		}
		cur := providerOf(p.Provider)
		pdef := r.ans.provider
		if pdef == "" {
			pdef = cur
		}
		prov, err := r.askWhichProvider(ctx, p, pdef)
		if errors.Is(err, errBack) {
			def = "change"
			continue
		}
		if err != nil {
			return err
		}
		r.ans.campaigns, r.ans.provider = v, prov
		r.ans.pool = p.Name // no rename: a new name would leave the old pool
		return nil
	}
}

// noGPUOn is why a pool with GPUs cannot move to provider: Daytona
// cannot run a GPU sandbox with a volume, E2B has none, and config.toml
// would not read.
func noGPUOn(provider string) []string {
	return []string{
		"This pool gives agents GPUs, which " + providerName(provider) + " cannot run:",
		"keep Modal, or remove gpu and worker_gpu from the pool first.",
	}
}

// askWhichProvider asks a kept pool's provider, the current one
// recommended. Daytona and E2B are refused for a pool with GPUs, with
// lines saying why, and the question stays.
func (r *runner) askWhichProvider(ctx context.Context, p Pool, def string) (string, error) {
	cur := providerOf(p.Provider)
	return r.chooseOnly(ctx, "Which provider?", []option{
		{value: pool.ProviderModal, label: "Modal", rec: cur == pool.ProviderModal},
		{value: pool.ProviderDaytona, label: "Daytona", rec: cur == pool.ProviderDaytona},
		{value: pool.ProviderE2B, label: "E2B", rec: cur == pool.ProviderE2B},
	}, def, frame{back: true}, func(v string) []string {
		if v != pool.ProviderModal && p.GPU {
			return noGPUOn(v)
		}
		return nil
	})
}

// carriedOver is the dim note under a pool moved to Daytona whose region
// or secrets stay in config.toml: there they name Daytona's.
func (r *runner) carriedOver() []string {
	if r.ans.campaigns != "change" || r.ans.provider != pool.ProviderDaytona {
		return nil
	}
	p := r.currentPool()
	if providerOf(p.Provider) == pool.ProviderDaytona || (p.Region == "" && len(p.Secrets) == 0) {
		return nil
	}
	return []string{"", r.st.idle("region and secrets carry over:"), r.st.idle("on Daytona they name a Daytona region and project secrets.")}
}

// askProvider sees to the chosen provider's credentials and the sandbox
// binary; a pool is asked for only when both are there, since one without
// them starts no campaign.
func askProvider(ctx context.Context, r *runner, _ bool) error {
	r.shown = nil
	var credsOK bool
	var creds []string
	var err error
	switch r.ans.provider {
	case pool.ProviderDaytona:
		credsOK, creds, err = r.daytonaKey(ctx)
	case pool.ProviderE2B:
		credsOK, creds, err = r.e2bKey(ctx)
	default:
		credsOK, err = r.modalCreds(ctx)
		creds = r.unshown(credsItem(credsOK))
	}
	if err != nil {
		return err
	}
	binOK, err := r.poolBinary(ctx)
	if err != nil {
		return err
	}
	r.ans.providerOK = credsOK && binOK
	tone, lines := theme.Working, append(creds, r.unshown(binaryItem(r.env))...)
	lines = append(lines, r.carriedOver()...)
	if !r.ans.providerOK {
		tone = theme.Waiting
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, r.st.idle("Campaigns left for later: lattice setup campaigns"))
	}
	r.note(providerName(r.ans.provider), tone, lines)
	return nil
}

// unshown is a check's lines for the provider note, none when its failure
// is already on screen above the note.
func (r *runner) unshown(it Item) []string {
	if it.Level != OK && r.shown[it.Name] {
		return nil
	}
	return r.st.noteItem(it)
}

// poolLines are a pool as the Campaign pool note shows it.
func poolLines(s Style, p Pool) []string {
	local := "Units also run on this machine when memory allows."
	switch p.Local {
	case "off":
		local = "Units run on " + providerName(p.Provider) + " only."
	case "auto", "":
	default:
		local = "Up to " + p.Local + " units also run on this machine."
	}
	return []string{s.text(p.Name) + s.idle(s.sep()+poolProvider(p)+s.sep()+fmt.Sprintf("up to %d sandboxes", p.Max)), s.idle(local)}
}

// modalCreds signs in to Modal through its CLI when that is installed,
// else shows the install line. A sign-in that ends with no credentials
// asks before it runs modal setup again.
func (r *runner) modalCreds(ctx context.Context) (bool, error) {
	defer r.dropCheck() // once found; a skip keeps its block first
	for !r.env.ModalCreds() {
		if !r.env.ModalCLI() {
			lines := r.st.item(credsItem(false))
			if k, err := r.recheck(ctx, lines, string(Enter)+"s", "Enter checks again", "s skips"); err != nil || k == 's' {
				r.keepCheck(lines, credsItem(false).Name)
				return false, err
			}
			continue
		}
		r.dropCheck()
		r.space()
		r.say(r.st.dim("Signing in to Modal: modal setup opens a browser."))
		err := r.env.Attach(ctx, "modal", "setup")
		r.walled = true
		switch {
		case err != nil:
			r.say(r.st.failed("Sign-in cancelled"))
		case r.env.ModalCreds():
			r.signed = append(r.signed, "Modal")
			continue
		default:
			r.item(Item{Name: "Modal credentials", Detail: "still not found after modal setup", Level: Fail})
		}
		if skip, err := r.again(ctx); err != nil || skip {
			return false, err
		}
	}
	return true, nil
}

// poolBinary waits for the sandbox binary: `make pool-binary` in a source
// checkout, the install line for a release install; lattice never builds or
// downloads it.
func (r *runner) poolBinary(ctx context.Context) (bool, error) {
	for {
		it := binaryItem(r.env)
		if it.Level == OK {
			r.dropCheck()
			return true, nil
		}
		it.Level = Fail // a provider was chosen: it cannot run without one
		lines := r.st.item(it)
		keys, hint := "s", []string{"s skips"}
		if it.Fix != "" {
			keys, hint = "s"+string(Enter), []string{"Enter checks again", "s skips"}
		}
		if k, err := r.recheck(ctx, lines, keys, hint...); err != nil || k == 's' {
			r.keepCheck(lines, it.Name)
			return false, err
		}
	}
}

// currentPool is the pool being changed, or a new one's defaults.
func (r *runner) currentPool() Pool {
	if r.ans.campaigns == "change" && len(r.cur.Pools) > 0 {
		return r.cur.Pools[0]
	}
	return Pool{Name: "main", Max: pool.DefaultMax, Local: "auto"}
}

func askPoolName(ctx context.Context, r *runner, back bool) error {
	def := r.ans.pool
	if def == "" {
		def = r.currentPool().Name
	}
	v, err := r.typed(ctx, "Pool name", def, func(s string) string {
		if !pool.ValidName(s) {
			return "Lowercase letters, digits and -, starting with a letter."
		}
		return ""
	}, frame{back: back})
	if err != nil {
		return err
	}
	r.ans.pool = v
	return nil
}

// askPoolMax is how many sandboxes run at once, the hub among them: the
// provider's plan limits, and on Daytona no more than the organization
// runs at once.
func askPoolMax(ctx context.Context, r *runner, back bool) error {
	cur := r.ans.max
	if cur == 0 {
		p := r.currentPool()
		cur = p.Max
		if providerOf(p.Provider) != providerOf(r.ans.provider) || (r.ans.provider == pool.ProviderE2B && p.E2BPlan != r.ans.plan) {
			cur = pool.DefaultMax // another provider's or plan's limit says nothing here
		}
	}
	opts := r.maxOptions()
	def := "other"
	switch c := r.maxCap(); {
	case slices.ContainsFunc(opts, func(o option) bool { return o.value == strconv.Itoa(cur) }):
		def = strconv.Itoa(cur)
	case c > 0 && cur > c:
		def = "" // more than the organization runs: the recommended choice
	}
	for {
		v, err := r.choose(ctx, "How many sandboxes at once?", opts, def, frame{back: back})
		if err != nil {
			return err
		}
		if v != "other" {
			r.ans.max, _ = strconv.Atoi(v)
			return nil
		}
		n, err := r.typed(ctx, "Sandboxes at once", strconv.Itoa(cur), func(s string) string {
			if n, err := strconv.Atoi(s); err != nil || n < 1 {
				return "A whole number, 1 or more."
			}
			return ""
		}, frame{back: true})
		if err == nil {
			m, _ := strconv.Atoi(n)
			r.setMax(m)
			return nil
		}
		if !errors.Is(err, errBack) {
			return err
		}
		def = "other"
	}
}

// maxOptions are the sandboxes-at-once choices for the provider asked.
func (r *runner) maxOptions() []option {
	other := option{value: "other", label: "Another number"}
	if r.ans.provider == pool.ProviderE2B {
		p := e2bPlanOf(r.ans.plan)
		n := strconv.Itoa(p.max)
		return []option{{value: n, label: "Up to " + n, hint: "E2B " + p.label, rec: true}, other}
	}
	if r.ans.provider != pool.ProviderDaytona {
		return []option{
			{value: "100", label: "Up to 100", hint: "Modal Starter", rec: true},
			{value: "5000", label: "Up to 5,000", hint: "Modal Team"},
			other,
		}
	}
	first := option{value: "100", label: "Up to 100", hint: "Daytona Starter", rec: true}
	if c := r.daytonaCap(); c > 0 && c < 100 {
		first = option{value: strconv.Itoa(c), label: "Up to " + strconv.Itoa(c), hint: "your organization's limit", rec: true}
	}
	return []option{first, other}
}

// daytonaCap is the most sandboxes a Daytona pool runs at once, its hub
// among them, as on every provider: the organization's limit; 0 when no
// limit was read.
func (r *runner) daytonaCap() int {
	if r.ans.provider != pool.ProviderDaytona || r.ans.limit < 2 {
		return 0
	}
	return r.ans.limit
}

// maxCap is the most sandboxes the pool asked for may run at once: the
// Daytona organization's limit, or the E2B plan's; 0 for none known.
func (r *runner) maxCap() int {
	if r.ans.provider == pool.ProviderE2B {
		return e2bPlanOf(r.ans.plan).max
	}
	return r.daytonaCap()
}

// setMax keeps a typed number, lowered to the cap with a line saying so.
func (r *runner) setMax(n int) {
	if c := r.maxCap(); c > 0 && n > c {
		why := fmt.Sprintf("lowered from %d: your organization runs %d at once", n, c)
		if r.ans.provider == pool.ProviderE2B {
			why = fmt.Sprintf("lowered from %d: E2B %s runs %d at once", n, e2bPlanOf(r.ans.plan).label, c)
		}
		r.fact(fmt.Sprintf("Sandboxes at once: %d", c), why)
		n = c
	}
	r.ans.max = n
}

func askPoolLocal(ctx context.Context, r *runner, back bool) error {
	def := r.ans.local
	if def == "" {
		def = r.currentPool().Local
	}
	v, err := r.choose(ctx, "Also run units on this machine?", []option{
		{value: "auto", label: "When memory allows", rec: true},
		{value: "off", label: "Never"},
	}, def, frame{back: back})
	if err != nil {
		return err
	}
	r.ans.local = v
	return nil
}
