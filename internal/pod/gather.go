package pod

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// GatherParallel is how many files gather reads at once. A cold read of a
// small file on the volume takes about 220 ms; 64 at a time brought 500
// files to 3.2 s (S4), so a synthesis over 10,000 units reads them in
// about a minute instead of 37.
const GatherParallel = 64

// GatherMax caps one file's bytes in the output.
const GatherMax = 64 << 10

// Gather prints every file matching pattern as "==> path <==" and its
// content (at most GatherMax bytes), in path order, reading parallel files
// at a time. It returns how many files it printed.
func Gather(pattern string, out io.Writer, parallel int) (int, error) {
	paths, err := expand(pattern)
	if err != nil {
		return 0, fmt.Errorf("gather: %w", err)
	}
	bodies := make([][]byte, len(paths))
	errs := make([]error, len(paths))
	var wg sync.WaitGroup
	sem := make(chan struct{}, max(parallel, 1))
	for i, p := range paths {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			f, err := os.Open(p)
			if err != nil {
				errs[i] = err
				return
			}
			defer f.Close()
			bodies[i], errs[i] = io.ReadAll(io.LimitReader(f, GatherMax))
		})
	}
	wg.Wait()
	w := bufio.NewWriter(out)
	n := 0
	for i, p := range paths {
		if errs[i] != nil {
			continue // a dir or a file gone since the glob: not output
		}
		fmt.Fprintf(w, "==> %s <==\n%s", p, bodies[i])
		if len(bodies[i]) > 0 && bodies[i][len(bodies[i])-1] != '\n' {
			_ = w.WriteByte('\n') // a write error surfaces at Flush
		}
		n++
	}
	if err := w.Flush(); err != nil {
		return n, fmt.Errorf("gather: %w", err)
	}
	return n, nil
}

// expand is filepath.Glob without a stat per match when the last element
// is a plain name: Glob checks every <dir>/out.txt with its own lstat,
// one at a time, which on a cold volume is the whole cost (S4: 10,000
// matches took over 10 min before a single read). Here the directories
// come from one listing, and a missing file is skipped when it is read.
func expand(pattern string) ([]string, error) {
	dir, file := filepath.Split(pattern)
	if file == "" || hasMeta(file) || !hasMeta(dir) {
		return filepath.Glob(pattern)
	}
	dirs, err := filepath.Glob(filepath.Clean(dir))
	if err != nil {
		return nil, err
	}
	out := make([]string, len(dirs))
	for i, d := range dirs {
		out[i] = filepath.Join(d, file)
	}
	return out, nil
}

func hasMeta(s string) bool { return strings.ContainsAny(s, `*?[\`) }
