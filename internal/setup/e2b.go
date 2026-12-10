package setup

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"time"

	"github.com/actava-ai/lattice/internal/e2bx"
	"github.com/actava-ai/lattice/internal/pool"
)

// E2BKeyEnv is the variable an E2B key is read from first; when it is set
// it is used over the key file.
const E2BKeyEnv = "E2B_API_KEY"

// ErrE2BRefused is a key E2B does not take (a 401).
var ErrE2BRefused = errors.New("e2b refused the key")

// E2BAnswered is a check E2B answered with an error that is not about the
// key (a 500): it was reached, and trying again may help.
type E2BAnswered string

func (e E2BAnswered) Error() string { return "e2b answered: " + string(e) }

// e2bPlan is an E2B plan as setup offers it: an API key cannot read its
// own plan's limits, so the user says which it is. Its limits are
// e2bx.Plans', the ones the pool is fitted to.
type e2bPlan struct {
	value, label, hint string
	max                int // sandboxes at once
}

var e2bPlans = []e2bPlan{planOf(pool.E2BHobby), planOf(pool.E2BPro)}

// planOf is e2bx's plan v as setup shows it: "10 sandboxes, 1 hour each".
func planOf(v string) e2bPlan {
	p := e2bx.Plans[v]
	hours := int(p.MaxLife / time.Hour)
	life := fmt.Sprintf("%d hours", hours)
	if hours == 1 {
		life = "1 hour"
	}
	return e2bPlan{value: v, label: p.Name, hint: fmt.Sprintf("%d sandboxes, %s each", p.Concurrent, life), max: p.Concurrent}
}

// e2bPlanOf is the plan named v; Hobby for one not known.
func e2bPlanOf(v string) e2bPlan {
	if i := slices.IndexFunc(e2bPlans, func(p e2bPlan) bool { return p.value == v }); i >= 0 {
		return e2bPlans[i]
	}
	return e2bPlans[0]
}

const (
	e2bKeyName = "E2B key"
	e2bKeyPage = "console.e2b.dev/?tab=keys"
)

// e2bFound is where an E2B key is, without reading it.
func (r *runner) e2bFound() (string, bool) {
	if r.env.E2BKey == nil {
		return "", false
	}
	return r.env.E2BKey()
}

// e2bCheckItem is the checklist's E2B key line: offline, where the key
// would come from.
func e2bCheckItem(env Env) Item {
	if env.E2BKey != nil {
		if src, ok := env.E2BKey(); ok {
			return Item{Name: e2bKeyName, Detail: src, Level: OK}
		}
	}
	return Item{Name: e2bKeyName, Detail: "not found", Fix: "lattice setup campaigns", Level: Warn}
}

// asksPlan: E2B was chosen for a new or changed pool.
func (r *runner) asksPlan() bool {
	return (r.ans.campaigns == "new" || r.ans.campaigns == "change") && r.ans.provider == pool.ProviderE2B
}

// askE2BPlan asks which E2B plan the key's team is on, the kept pool's
// recommended. Another plan than the one answered before asks sandboxes
// at once again: the plan caps it.
func askE2BPlan(ctx context.Context, r *runner, back bool) error {
	kept := ""
	if p := r.currentPool(); providerOf(p.Provider) == pool.ProviderE2B {
		kept = p.E2BPlan
	}
	var opts []option
	for _, p := range e2bPlans {
		opts = append(opts, option{value: p.value, label: p.label, hint: p.hint, rec: p.value == kept})
	}
	def := r.ans.plan
	if def == "" {
		def = kept
	}
	v, err := r.choose(ctx, "Which E2B plan?", opts, def, frame{
		notes: []string{"An E2B key cannot read its own plan, so lattice asks:", "the plan caps sandboxes at once and how long each runs."},
		back:  back,
	})
	if err != nil {
		return err
	}
	if r.ans.plan != "" && r.ans.plan != v {
		r.ans.max = 0
		r.asked = slices.DeleteFunc(r.asked, func(id string) bool { return id == "max" })
	}
	r.ans.plan = v
	return nil
}

// e2bKey sees to an E2B key that E2B takes: the one found (E2B_API_KEY
// or the key file) is checked as it is; else a pasted one is checked and
// only then kept. ok false is a skip; lines are the key's line for the
// provider note.
func (r *runner) e2bKey(ctx context.Context) (ok bool, lines []string, err error) {
	src, found := r.e2bFound()
	paste, key, tried := !found, "", false
	skipped := func() []string {
		d := "not found"
		if tried {
			d = "did not pass the check"
		}
		return r.st.noteItem(Item{Name: e2bKeyName, Detail: d, Level: Warn})
	}
	for {
		if paste {
			k, err := r.pasteKey(ctx, !tried, "E2B", "Paste a key made at "+e2bKeyPage)
			if err != nil || k == "" {
				return false, skipped(), err
			}
			key, paste = k, false
		}
		_, _, err := r.wait(ctx, "Checking the key with E2B", func(ctx context.Context) (string, error) {
			return "", r.env.CheckE2B(ctx, key)
		})
		tried = true
		if err == nil {
			return r.e2bKept(key, src)
		}
		head, more := e2bWhy(err)
		next, err := r.keyFailed(ctx, head, more, errors.Is(err, ErrE2BRefused), E2BKeyEnv, key == "" && src == E2BKeyEnv)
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

// e2bKept keeps a pasted key that passed the check (the file is written
// only now) and says where the key is.
func (r *runner) e2bKept(key, src string) (bool, []string, error) {
	if key != "" {
		if err := r.env.SaveE2BKey(key); err != nil {
			return false, nil, fmt.Errorf("save the E2B key: %w", err)
		}
		src, _ = r.e2bFound()
		r.fact("E2B key saved", src)
	} else {
		r.space()
		r.item(Item{Name: e2bKeyName, Detail: src, Level: OK})
	}
	plan := e2bPlanOf(r.ans.plan)
	note := src + r.st.sep() + plan.label + ": " + plan.hint
	return true, r.st.noteItem(Item{Name: e2bKeyName, Detail: note, Level: OK}), nil
}

// e2bWhy is a failed check as a short head and the lines under it.
func e2bWhy(err error) (string, []string) {
	if errors.Is(err, ErrE2BRefused) {
		return "E2B refused the key.", []string{"Make a new one at " + e2bKeyPage + "."}
	}
	if a, ok := errors.AsType[E2BAnswered](err); ok {
		return "E2B answered: " + string(a) + ".", []string{"Nothing was saved."}
	}
	if ue, ok := errors.AsType[*url.Error](err); ok {
		err = ue.Err // the cause, without the method and the address
	}
	return "Could not reach E2B: " + err.Error() + ".", []string{"Nothing was saved."}
}
