package setup

import "context"

// fixMachine is the fix flow on a required miss: tmux, the locale and
// ~/.local/bin as lattice doctor checks them. lattice installs nothing, so it
// waits for the user to fix them in another terminal.
func (r *runner) fixMachine(ctx context.Context, items []Item) ([]Item, error) {
	if !Required(items) {
		return items, nil
	}
	r.space()
	r.say(r.st.failed("The grid needs these first"))
	for _, it := range items {
		r.item(it)
	}
	for Required(items) {
		r.say(r.st.dim("Fix them in another terminal, then press Enter to check again."))
		r.hint("Enter checks again")
		if _, err := r.key(ctx, string(Enter)); err != nil {
			return nil, err
		}
		next := r.env.Machine(ctx)
		r.say(r.st.rail("Checked again:"))
		changed := false
		for i, it := range next {
			if i >= len(items) || items[i] != it {
				r.item(it)
				changed = true
			}
		}
		if !changed {
			r.say(r.st.dim("nothing changed"))
		}
		items = next
	}
	return items, nil
}
