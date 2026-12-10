package campaign

// Stale worker pods. A pod holds the account secrets it was
// started with. One a resumed campaign still runs may lack an account
// signed in since, or hold its old token: a cell there under that account
// fails its sign-in, and the account would rest a day for every campaign
// though it works. Such a pod takes no new attempts, finishes what it
// runs, and stops; a fresh pod takes its place.

// stale says whether box is a stale worker pod.
func (r *Runner) stale(box string) bool {
	return box != LocalBox && r.Stale != nil && r.Stale(box)
}
