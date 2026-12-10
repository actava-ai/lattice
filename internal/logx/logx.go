// Package logx sets up slog to ~/.lattice/logs/lattice.log and gives per-component loggers.
package logx

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
)

var (
	once sync.Once
	base atomic.Pointer[slog.Logger]
)

func init() { base.Store(slog.New(slog.NewTextHandler(io.Discard, nil))) }

// Home returns the lattice state dir (~/.lattice or $LATTICE_HOME).
func Home() string {
	if h := os.Getenv("LATTICE_HOME"); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".lattice")
}

// Init makes the lattice home private, opens the log file and makes it slog's
// default, so a bare slog call never writes to the terminal a TUI draws on.
// Safe to call more than once.
func Init() {
	once.Do(func() {
		defer func() { slog.SetDefault(base.Load()) }()
		privateHome(Home())
		dir := filepath.Join(Home(), "logs")
		_ = os.MkdirAll(dir, 0o755)
		f, err := openRotator(filepath.Join(dir, "lattice.log"))
		if err != nil {
			return
		}
		base.Store(slog.New(slog.NewTextHandler(f, &slog.HandlerOptions{Level: slog.LevelDebug})).With("pid", os.Getpid()))
	})
}

// For returns a logger tagged with the component name.
func For(component string) *slog.Logger { return base.Load().With("component", component) }

// Capture sends every line logged through For from now on to w, debug and
// up, until restore runs. Tests read what was logged with it; w must be
// safe for concurrent writes if the code under test logs from goroutines.
func Capture(w io.Writer) (restore func()) {
	old := base.Swap(slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug})))
	return func() { base.Store(old) }
}

// privateHome creates home as 0700, or drops group and other access from an
// existing one, so mail, notes and pane captures under it stay with the
// user. A home the user doesn't own is left as it is.
func privateHome(home string) {
	_ = os.MkdirAll(home, 0o700)
	if fi, err := os.Stat(home); err == nil && fi.IsDir() && fi.Mode().Perm()&0o077 != 0 {
		_ = os.Chmod(home, fi.Mode().Perm()&^0o077)
	}
}
