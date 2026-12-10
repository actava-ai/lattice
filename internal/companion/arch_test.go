package companion

import (
	"bufio"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestNoDirectExternalTools: outside the core allowlist, lattice runs an
// external binary only through a companion Spec.
func TestNoDirectExternalTools(t *testing.T) {
	// The system shells, git and tmux are lattice's own requirements, not companions.
	core := map[string]bool{"git": true, "tmux": true, "sh": true, "/bin/sh": true, "bash": true, "nice": true, "ionice": true, "taskkill": true}
	re := regexp.MustCompile(`exec\.(?:LookPath|Command)\("([^"]+)"|exec\.CommandContext\([^,()]+,\s*"([^"]+)"`)
	for _, root := range []string{"../../cmd", "../../internal"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			defer f.Close()
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 1<<20), 1<<20)
			for n := 1; sc.Scan(); n++ {
				for _, m := range re.FindAllStringSubmatch(sc.Text(), -1) {
					bin := m[1] + m[2]
					if !core[bin] {
						t.Errorf("%s:%d runs %q directly: an external tool is a companion (declare a companion.Spec and call companion.Find)", path, n, bin)
					}
				}
			}
			return sc.Err()
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

var sdkImport = regexp.MustCompile(`(?m)^\s*(?:[\w.]+\s+)?"github\.com/modal-labs/`)

// TestModalSDKStaysInModalx: the Modal Go SDK is lattice's one dependency
// outside stdlib and Charm; only internal/modalx imports it.
func TestModalSDKStaysInModalx(t *testing.T) {
	for _, root := range []string{"../../cmd", "../../internal"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}
			if strings.Contains(filepath.ToSlash(path), "internal/modalx/") {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if sdkImport.Match(b) {
				t.Errorf("%s imports the Modal SDK: only internal/modalx may", path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// providerImport is an import of a sandbox provider's package.
var providerImport = regexp.MustCompile(`"github\.com/actava-ai/lattice/internal/(?:modalx|daytonax|e2bx)"`)

// TestPodAndPoolImportNoProvider: what runs in a sandbox (internal/pod,
// `lattice pod`) and the records both sides share (internal/pool) know no
// provider: a provider is poolctl's choice, behind pool.Backend.
func TestPodAndPoolImportNoProvider(t *testing.T) {
	files, _ := filepath.Glob("../../cmd/lattice/pod*.go")
	for _, dir := range []string{"../../internal/pod", "../../internal/pool"} {
		more, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		files = append(files, more...)
	}
	if len(files) == 0 {
		t.Fatal("no files to check")
	}
	for _, path := range files {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if providerImport.Match(b) {
			t.Errorf("%s imports a provider package: the pod and pool records stay provider-neutral", path)
		}
	}
}

var daytonaxImport = regexp.MustCompile(`"github\.com/actava-ai/lattice/internal/daytonax"`)

// TestDaytonaStaysInDaytonax: internal/daytonax is lattice's one door to
// Daytona: no other package names its API's host, and only the
// provider table, setup and doctor import it.
func TestDaytonaStaysInDaytonax(t *testing.T) {
	importers := []string{"internal/poolctl/", "internal/setup/", "cmd/lattice/"}
	for _, root := range []string{"../../cmd", "../../internal"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}
			slash := filepath.ToSlash(path)
			if strings.Contains(slash, "internal/daytonax/") {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if !strings.HasSuffix(path, "_test.go") && strings.Contains(string(b), "api.daytona.com") {
				t.Errorf("%s names Daytona's API: only internal/daytonax talks to it", path)
			}
			if daytonaxImport.Match(b) && !slices.ContainsFunc(importers, func(p string) bool { return strings.Contains(slash, p) }) {
				t.Errorf("%s imports internal/daytonax: only poolctl's provider table, setup and doctor may", path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

var e2bxImport = regexp.MustCompile(`"github\.com/actava-ai/lattice/internal/e2bx"`)

// TestE2BStaysInE2bx: internal/e2bx is lattice's one door to E2B:
// no other package names its API's host, and only the provider table,
// setup and doctor import it.
func TestE2BStaysInE2bx(t *testing.T) {
	importers := []string{"internal/poolctl/", "internal/setup/", "cmd/lattice/"}
	for _, root := range []string{"../../cmd", "../../internal"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}
			slash := filepath.ToSlash(path)
			if strings.Contains(slash, "internal/e2bx/") {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if !strings.HasSuffix(path, "_test.go") && strings.Contains(string(b), "api.e2b.app") {
				t.Errorf("%s names E2B's API: only internal/e2bx talks to it", path)
			}
			if e2bxImport.Match(b) && !slices.ContainsFunc(importers, func(p string) bool { return strings.Contains(slash, p) }) {
				t.Errorf("%s imports internal/e2bx: only poolctl's provider table, setup and doctor may", path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
