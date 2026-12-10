package setup

// Readiness is what plain `lattice` and `lattice grid` read before the grid:
// the required checks, whether the lattice home
// is fresh, and the wizard version setup.json last recorded.
type Readiness struct {
	TTY    bool   // stdin and stdout are a terminal
	Items  []Item // tmux, locale, claude, sign-in: a Fail is a required miss
	Wizard int    // setup.json's wizard version, 0 for none

	State, Accounts, Pools, Campaigns bool // setup.json, and each that exists
}

// Fresh is a lattice home nobody set up: no setup.json, accounts, pools or
// campaigns.
func (r Readiness) Fresh() bool { return !r.State && !r.Accounts && !r.Pools && !r.Campaigns }

// Needed says whether the wizard runs before the grid: in a terminal, when
// a required item fails, the home is fresh, or this wizard was not shown.
func (r Readiness) Needed() bool {
	return r.TTY && (Required(r.Items) || r.Fresh() || r.Wizard < WizardVersion)
}
