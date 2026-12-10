package pool

import (
	"fmt"
	"path"
	"regexp"
)

// Preflight is what a campaign's units need of a pool's image beyond what
// every pod needs: Python modules that must import, paths
// that must exist, and directories the units' user must be able to write
// in. `lattice pool check` looks for them in a worker sandbox before a
// campaign fans out.
type Preflight struct {
	Imports, Paths, Writes []string
}

// moduleRE is a dotted Python module name; a check runs it in a shell, so
// nothing else gets through.
var moduleRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*$`)

// dirRE is an absolute path of plain name characters: the write check
// puts it in a shell line run as the units' user, so nothing else gets
// through.
var dirRE = regexp.MustCompile(`^(/[A-Za-z0-9._-]+)+$`)

// Validate says what is wrong with p: a module that is not a module name,
// a path that is not absolute, or a directory to write in that is not an
// absolute path of plain names.
func (p Preflight) Validate() error {
	for _, m := range p.Imports {
		if !moduleRE.MatchString(m) {
			return fmt.Errorf("preflight import %q: want a Python module name such as numpy or pkg.sub", m)
		}
	}
	for _, q := range p.Paths {
		if !path.IsAbs(q) {
			return fmt.Errorf("preflight path %q: want an absolute path in the sandbox", q)
		}
	}
	for _, d := range p.Writes {
		if !dirRE.MatchString(d) {
			return fmt.Errorf("preflight write %q: want an absolute directory in the sandbox, of letters, digits, '.', '_', '-' and '/'", d)
		}
	}
	return nil
}
