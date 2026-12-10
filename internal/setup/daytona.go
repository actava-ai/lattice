package setup

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// DaytonaKeyEnv is the variable a Daytona key is read from first; when it
// is set it is used over the key file.
const DaytonaKeyEnv = "DAYTONA_API_KEY"

// DaytonaAccount is what a Daytona key's check tells setup.
type DaytonaAccount struct {
	Concurrent int // sandboxes at once on the organization; 0 is no limit
}

// ErrDaytonaRefused is a key Daytona does not take (a 401): not a key of
// Daytona's current API.
var ErrDaytonaRefused = errors.New("daytona refused the key")

// DaytonaScopes is a key without the permissions lattice uses; the scopes
// it lacks, when Daytona said.
type DaytonaScopes []string

func (d DaytonaScopes) Error() string {
	if len(d) == 0 {
		return "the Daytona key lacks permissions lattice uses"
	}
	return "the Daytona key lacks " + strings.Join(d, ", ")
}

// daytonaTooSmall is an organization that runs fewer sandboxes at once
// than a pool needs: its hub and one pod.
type daytonaTooSmall int

func (n daytonaTooSmall) Error() string {
	return fmt.Sprintf("the Daytona organization runs %d sandbox at once; a pool needs 2", int(n))
}

// daytonaPerms are the permissions a key needs, as Daytona's key page
// names them.
const daytonaPerms = "sandbox, volume, image and limits"

const daytonaKeyName = "Daytona key"

// daytonaFound is where a Daytona key is, without reading it.
func (r *runner) daytonaFound() (string, bool) {
	if r.env.DaytonaKey == nil {
		return "", false
	}
	return r.env.DaytonaKey()
}

// daytonaCheckItem is the checklist's Daytona key line: offline, where
// the key would come from.
func daytonaCheckItem(env Env) Item {
	if env.DaytonaKey != nil {
		if src, ok := env.DaytonaKey(); ok {
			return Item{Name: daytonaKeyName, Detail: src, Level: OK}
		}
	}
	return Item{Name: daytonaKeyName, Detail: "not found", Fix: "lattice setup campaigns", Level: Warn}
}

// daytonaKey sees to a Daytona key that Daytona takes: the one found
// (DAYTONA_API_KEY or the key file) is checked as it is; else a pasted one
// is checked and only then kept. ok false is a skip; lines are the key's
// line for the provider note.
func (r *runner) daytonaKey(ctx context.Context) (ok bool, lines []string, err error) {
	src, found := r.daytonaFound()
	paste, key, tried := !found, "", false
	skipped := func() []string {
		d := "not found"
		if tried {
			d = "did not pass the check"
		}
		return r.st.noteItem(Item{Name: daytonaKeyName, Detail: d, Level: Warn})
	}
	for {
		if paste {
			k, err := r.pasteDaytonaKey(ctx, !tried)
			if err != nil || k == "" {
				return false, skipped(), err
			}
			key, paste = k, false
		}
		var a DaytonaAccount
		_, _, err := r.wait(ctx, "Checking the key with Daytona", func(ctx context.Context) (string, error) {
			var err error
			a, err = r.env.CheckDaytona(ctx, key)
			return "", err
		})
		tried = true
		if err == nil && a.Concurrent == 1 {
			err = daytonaTooSmall(a.Concurrent)
		}
		if err == nil {
			return r.daytonaKept(key, src, a)
		}
		next, err := r.daytonaFailed(ctx, err, key == "" && src == DaytonaKeyEnv)
		switch {
		case err != nil:
			return false, nil, err
		case next == 's':
			return false, skipped(), nil
		case next == 'p':
			key, paste = "", true
		}
	}
}

// pasteDaytonaKey asks for a key, masked, the first time with where to
// make one under it; "" skips.
func (r *runner) pasteDaytonaKey(ctx context.Context, first bool) (string, error) {
	return r.pasteKey(ctx, first, "Daytona", "Paste a key made at app.daytona.com/dashboard/keys", "with "+daytonaPerms+" permissions.")
}

// pasteKey asks for provider's key, masked, the first time under the
// lines saying where to make one; "" skips.
func (r *runner) pasteKey(ctx context.Context, first bool, provider string, where ...string) (string, error) {
	var notes []string
	if first {
		notes = where
	}
	return r.secret(ctx, provider+" API key", notes...)
}

// daytonaKept keeps a pasted key that passed the check (the file is
// written only now) and says where the key is and what the organization
// runs.
func (r *runner) daytonaKept(key, src string, a DaytonaAccount) (bool, []string, error) {
	r.ans.limit = a.Concurrent
	if key != "" {
		if err := r.env.SaveDaytonaKey(key); err != nil {
			return false, nil, fmt.Errorf("save the Daytona key: %w", err)
		}
		src, _ = r.daytonaFound()
	}
	fact, note := src, src
	if a.Concurrent > 0 {
		fact += r.st.sep() + fmt.Sprintf("%d sandboxes at once on this organization", a.Concurrent)
		note += r.st.sep() + fmt.Sprintf("%d sandboxes at once", a.Concurrent)
	}
	if key != "" {
		r.fact("Daytona key saved", fact)
	} else {
		r.space()
		r.item(Item{Name: daytonaKeyName, Detail: src, Level: OK})
	}
	return true, r.st.noteItem(Item{Name: daytonaKeyName, Detail: note, Level: OK}), nil
}

// daytonaFailed says why a key failed and reads what next: 's' skips, 'p'
// pastes another key, 'a' checks the same key again (Daytona not reached,
// or DAYTONA_API_KEY, which a pasted key cannot replace).
func (r *runner) daytonaFailed(ctx context.Context, err error, env bool) (rune, error) {
	head, more := daytonaWhy(err)
	return r.keyFailed(ctx, head, more, daytonaRefusal(err), DaytonaKeyEnv, env)
}

// keyFailed shows a failed key check, head over the lines more, and reads
// what next: 's' skips, 'p' pastes another key (refused: another key is
// what helps), 'a' checks the same key again (the provider not reached,
// or a key from the variable envVar, which a pasted key cannot replace).
func (r *runner) keyFailed(ctx context.Context, head string, more []string, refused bool, envVar string, env bool) (rune, error) {
	next, again := 'p', "Enter pastes again"
	if !refused {
		next, again = 'a', "Enter tries again"
	}
	if env && next == 'p' {
		more = append(more, envVar+" is set and is used over a pasted key: fix or unset it.")
		next, again = 'a', "Enter checks again"
	}
	lines := []string{r.st.failed(head)}
	for _, l := range more {
		lines = append(lines, r.st.dim(l))
	}
	k, err := r.recheck(ctx, lines, string(Enter)+"s", again, "s skips")
	r.keepCheck(lines, "")
	if err != nil || k == 's' {
		return 's', err
	}
	return next, nil
}

// DaytonaAnswered is a check Daytona answered with an error that is not
// about the key (a 500, a quota): it was reached, and trying again may help.
type DaytonaAnswered string

func (d DaytonaAnswered) Error() string { return "daytona answered: " + string(d) }

// daytonaRefusal says Daytona answered and will not take the key (as
// against not being reached): another key is what helps.
func daytonaRefusal(err error) bool {
	var scopes DaytonaScopes
	var small daytonaTooSmall
	return errors.Is(err, ErrDaytonaRefused) || errors.As(err, &scopes) || errors.As(err, &small)
}

// daytonaWhy is a failed check as a short head and the lines under it,
// each short enough not to wrap.
func daytonaWhy(err error) (string, []string) {
	var scopes DaytonaScopes
	var small daytonaTooSmall
	switch {
	case errors.Is(err, ErrDaytonaRefused):
		return "Daytona refused the key.", []string{"Make a new one at app.daytona.com/dashboard/keys:", "keys from before Daytona's current API do not work."}
	case errors.As(err, &scopes):
		more := "Make one with " + daytonaPerms + " permissions."
		if len(scopes) > 0 {
			more = "Make one with " + daytonaPerms + " permissions; it lacks " + strings.Join(scopes, ", ") + "."
		}
		return "The key cannot create sandboxes.", []string{more}
	case errors.As(err, &small):
		return fmt.Sprintf("Your Daytona organization runs %d sandbox at once; a pool needs 2.", int(small)),
			[]string{"One is its hub, one its pod: raise the limit at app.daytona.com."}
	}
	if a, ok := errors.AsType[DaytonaAnswered](err); ok {
		return "Daytona answered: " + string(a) + ".", []string{"Nothing was saved."}
	}
	if ue, ok := errors.AsType[*url.Error](err); ok {
		err = ue.Err // the cause, without the method and the address
	}
	return "Could not reach Daytona: " + err.Error() + ".", []string{"Nothing was saved."}
}
