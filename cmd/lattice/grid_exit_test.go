package main

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// A grid gets its way out: the quit menu and the detach on Alt-q and Alt-d (as
// Meta keys and as the characters macOS types), the status buttons, prefix
// d that keeps a grid, and the hooks that close it with its terminal.
func TestGridExitKeysAndHooks(t *testing.T) {
	c := gridServer(t)
	g := gridInst{"2"}
	if err := openGrid(c, g, "cat", "cat", t.TempDir(), gridOpen{}); err != nil {
		t.Fatal(err)
	}
	keys, _ := c.Run("list-keys", "-T", gridKeyTable)
	for _, k := range []string{"M-q", "œ", "M-d", "∂"} {
		line := keyLine(keys, k)
		want := "detach-client"
		if strings.HasSuffix(k, "q") || k == "œ" {
			want = "display-menu"
		}
		if !strings.Contains(line, want) {
			t.Errorf("%s: %q, want %s", k, line, want)
		}
	}
	if line := keyLine(keys, "MouseDown1Status"); !strings.Contains(line, "mouse_status_range") || !strings.Contains(line, "display-menu") {
		t.Errorf("status click: %q", line)
	}
	if line := keyLine(mustRun(t, c, "list-keys", "-T", "prefix"), "d"); !strings.Contains(line, "destroy-unattached off") || !strings.Contains(line, "detach-client") {
		t.Errorf("prefix d: %q", line)
	}
	if hooks := mustRun(t, c, "show-hooks", "-t", g.session()); !strings.Contains(hooks, "client-attached") || !strings.Contains(hooks, "destroy-unattached on") {
		t.Errorf("hooks:\n%s", hooks)
	}
	// Up and never attached (lattice grid --no-attach): the grid stays.
	if v, _ := c.Run("show-options", "-v", "-t", g.session(), "destroy-unattached"); v == "on" {
		t.Error("destroy-unattached is on before any client attached")
	}
	if v := mustRun(t, c, "show-options", "-v", "-t", g.session(), gridNameSessOpt); v != "2" {
		t.Errorf("grid name option %q", v)
	}
	if v := mustRun(t, c, "show-options", "-v", "-t", g.session(), "status-right"); !strings.Contains(v, "range=user|quit") {
		t.Errorf("status-right %q", v)
	}
}

// Leaving is written once: Alt-q, œ, the status line's quit and
// the dashboard's q all run gridQuitMenu, and Alt-d, ∂ and attaching to a
// local agent all keep the grid with gridKeepCmd.
func TestGridLeavingIsDefinedOnce(t *testing.T) {
	binds := map[string]string{}
	for _, b := range gridExitBinds {
		binds[b[0]] = b[1]
	}
	for key, want := range map[string]string{"M-q": gridQuitMenu, "œ": gridQuitMenu, "M-d": gridDetachCmd, "∂": gridDetachCmd} {
		if binds[key] != want {
			t.Errorf("%s runs %q, want %q", key, binds[key], want)
		}
	}
	if click := binds["MouseDown1Status"]; !strings.Contains(click, gridQuitMenu) || !strings.Contains(click, gridDetachCmd) {
		t.Errorf("status click %q lacks the menu or the detach", click)
	}
	if args := gridQuitArgs(); args[len(args)-1] != gridQuitMenu || !slices.Equal(args[:len(args)-1], []string{"if-shell", "-F", "1"}) {
		t.Errorf("the dashboard's q runs %q, want tmux to parse gridQuitMenu", args)
	}
	if !strings.HasPrefix(gridDetachCmd, gridKeepCmd+" ;") {
		t.Errorf("detach %q does not keep the grid first (%q)", gridDetachCmd, gridKeepCmd)
	}
	got := gridKeepThen("switch-client", "-t", "%1")
	want := append(strings.Fields(gridKeepCmd), ";", "switch-client", "-t", "%1")
	if !slices.Equal(got, want) {
		t.Errorf("attach runs %q, want %q", got, want)
	}
}

// The dashboard's pane starts the view again only when it fails, on all
// campaigns, and ends when it ends cleanly or the pane is closing.
func TestKeepViewRestartsOnlyAFailedView(t *testing.T) {
	fail := errors.New("view: program experienced a panic")
	for _, tc := range []struct {
		name    string
		results []error
		cancel  bool // the pane closes during the first run
		want    [][2]string
	}{
		{"ends cleanly", []error{nil}, false, [][2]string{{"campaign", "c1"}}},
		{"fails twice", []error{fail, fail, nil}, false, [][2]string{{"campaign", "c1"}, {gridFollow, "-"}, {gridFollow, "-"}}},
		{"pane closing", []error{fail, nil}, true, [][2]string{{"campaign", "c1"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var runs [][2]string
			err := keepView(ctx, 0, "campaign", "c1", func(kind, name string) error {
				runs = append(runs, [2]string{kind, name})
				if tc.cancel {
					cancel()
				}
				return tc.results[len(runs)-1]
			})
			if err != nil || !slices.Equal(runs, tc.want) {
				t.Errorf("keepView = %v after runs %v, want nil after %v", err, runs, tc.want)
			}
		})
	}
}

func keyLine(keys, key string) string {
	for line := range strings.SplitSeq(keys, "\n") {
		f := strings.Fields(line)
		if len(f) > 3 && f[3] == key {
			return line
		}
	}
	return ""
}

func mustRun(t *testing.T, c interface {
	Run(...string) (string, error)
}, args ...string) string {
	t.Helper()
	out, err := c.Run(args...)
	if err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	return out
}

// A drag copies in the dashboard though it asked for the mouse:
// the dashboard takes presses only, so a drag sent to it was lost. The
// console keeps its own drag while its program takes the mouse.
func TestGridDragCopiesInTheDashboard(t *testing.T) {
	c := gridServer(t)
	g := gridInst{"3"}
	withMouse := `sh -c 'printf "\033[?1002h"; exec cat'`
	if err := openGrid(c, g, withMouse, withMouse, t.TempDir(), gridOpen{}); err != nil {
		t.Fatal(err)
	}
	var cond string
	for _, b := range gridBinds {
		if b[0] == "MouseDrag1Pane" {
			cond = b[3]
		}
	}
	console, dash := gridPanes(c, g)
	for _, tc := range []struct {
		pane, name, want string
	}{
		{dash, "dashboard", "0"}, // 0: copy-mode takes the drag
		{console, "console", "1"},
	} {
		deadline := time.Now().Add(5 * time.Second)
		for mustRun(t, c, "display-message", "-p", "-t", tc.pane, "#{mouse_any_flag}") != "1" {
			if time.Now().After(deadline) {
				t.Fatalf("%s never asked for the mouse", tc.name)
			}
			runtime.Gosched()
		}
		if got := mustRun(t, c, "display-message", "-p", "-t", tc.pane, cond); got != tc.want {
			t.Errorf("%s: drag goes to the program = %q, want %q", tc.name, got, tc.want)
		}
	}
}
