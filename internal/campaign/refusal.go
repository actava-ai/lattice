package campaign

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// A campaign refused before it started (its preflight failed)
// has no directory, so its id is free to run again once the fault
// is fixed. Why it was refused is kept by id beside the files campaigns are
// started from, so asking about the id says why instead of "no such
// campaign".

func refusalPath(home, id string) string {
	return filepath.Join(home, "campaign-files", id+".refused")
}

// SetRefusal keeps why campaign id did not start.
func SetRefusal(home, id, why string) error {
	p := refusalPath(home, id)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return fmt.Errorf("campaign %s: keep why it did not start: %w", id, err)
	}
	if err := os.WriteFile(p, []byte(strings.TrimRight(why, "\n")+"\n"), 0o600); err != nil {
		return fmt.Errorf("campaign %s: keep why it did not start: %w", id, err)
	}
	return nil
}

// Refusal is why campaign id did not start, "" when it was not refused.
func Refusal(home, id string) string {
	b, err := os.ReadFile(refusalPath(home, id))
	if err != nil {
		return ""
	}
	return strings.TrimRight(string(b), "\n")
}

// ClearRefusal forgets an earlier refusal of id: it is being started again.
func ClearRefusal(home, id string) {
	_ = os.Remove(refusalPath(home, id)) // none to forget is the usual case
}
