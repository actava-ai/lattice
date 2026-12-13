package campaign

// Results: when a campaign ends its units' files come home to
// <campaign dir>/results/<unit>/, and REPORT.md holds what its final units
// (the ones that combine the others) wrote, so the admiral and the user
// read them without a pod.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/actava-ai/lattice/internal/findings"
)

// ReportFile is the campaign's report in its results directory.
const ReportFile = "REPORT.md"

// unpackMax caps what Unpack writes, so a runaway campaign cannot fill the
// laptop's disk.
const unpackMax = 256 << 20

// ResultsDir is where campaign id's unit files come home.
func ResultsDir(home, id string) string { return filepath.Join(Dir(home, id), "results") }

// Unpack writes the gzipped tar from poolctl's Collect into dir: regular
// files only, each kept inside dir. It returns how many files it wrote.
func Unpack(tgz []byte, dir string) (int, error) {
	zr, err := gzip.NewReader(bytes.NewReader(tgz))
	if err != nil {
		return 0, fmt.Errorf("results: %w", err)
	}
	tr := tar.NewReader(zr)
	n, total := 0, int64(0)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return n, nil
		}
		if err != nil {
			return n, fmt.Errorf("results: %w", err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		rel := filepath.Clean(filepath.FromSlash(h.Name))
		if !filepath.IsLocal(rel) {
			continue // a path out of dir: never written
		}
		if total += h.Size; total > unpackMax {
			return n, fmt.Errorf("results: over %d MiB; the rest stays on the volume", unpackMax>>20)
		}
		if err := writeFrom(filepath.Join(dir, rel), tr); err != nil {
			return n, err
		}
		n++
	}
}

func writeFrom(p string, r io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return fmt.Errorf("results: %w", err)
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("results: %w", err)
	}
	_, err = io.Copy(f, r) //nolint:gosec // the size is checked against unpackMax before the copy
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("results: %w", err)
	}
	return nil
}

// Finals are the units that combine others and that no unit builds on:
// what they write is the campaign's answer.
func (s Spec) Finals() []string {
	needed := map[string]bool{}
	for _, u := range s.Units {
		for _, n := range u.Needs {
			needed[n] = true
		}
	}
	var out []string
	for _, u := range s.Units {
		if len(u.Needs) > 0 && !needed[u.ID] {
			out = append(out, u.ID)
		}
	}
	return out
}

// HasAnswer says a unit left an answer in unitDir: a Markdown file of
// its own at the top, the steer file not counted.
func HasAnswer(unitDir string) bool { return len(unitMDs(unitDir)) > 0 }

// unitMDs are the Markdown files a unit wrote, in reading order:
// summary.md (the short summary every unit is asked for), result.md, then
// the rest by name.
func unitMDs(unitDir string) []string {
	mds, _ := filepath.Glob(filepath.Join(unitDir, "*.md"))
	rank := func(p string) int {
		switch filepath.Base(p) {
		case "summary.md":
			return 0
		case "result.md":
			return 1
		}
		return 2
	}
	slices.SortStableFunc(mds, func(a, b string) int {
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	var out []string
	for _, m := range mds {
		if filepath.Base(m) == SteerFile {
			continue // the user's notes to the unit, not its answer
		}
		if fi, err := os.Stat(m); err == nil && fi.Mode().IsRegular() {
			out = append(out, m)
		}
	}
	return out
}

// UnitText is everything a unit wrote in Markdown, each file under its
// name, cut at limit runes; "" when it wrote none.
func UnitText(unitDir string, limit int) string {
	var b strings.Builder
	for _, m := range unitMDs(unitDir) {
		text, err := os.ReadFile(m)
		if err != nil {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "=== %s ===\n%s", filepath.Base(m), strings.TrimSpace(string(text)))
	}
	out := b.String()
	if r := []rune(out); len(r) > limit {
		out = string(r[:limit]) + "\n… (cut; the files are in " + unitDir + ")"
	}
	return out
}

// reportMax caps REPORT.md, in runes.
const reportMax = 64 << 10

// WriteReport writes REPORT.md from what the final units wrote. It writes
// nothing when the campaign has no final unit or they wrote nothing.
func WriteReport(spec Spec, dir string) error {
	var b strings.Builder
	for _, u := range spec.Finals() {
		text := UnitText(filepath.Join(dir, u), reportMax)
		if text == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "# unit %s\n\n%s", u, text)
	}
	if b.Len() == 0 {
		return nil
	}
	if err := os.WriteFile(filepath.Join(dir, ReportFile), []byte(b.String()+"\n"), 0o600); err != nil {
		return fmt.Errorf("results: %w", err)
	}
	return nil
}

// AppendWithdrawn lists in dir's REPORT.md the findings that no longer
// stand: the report's own text may still quote them. It does
// nothing when none was withdrawn or the campaign wrote no REPORT.md.
func AppendWithdrawn(dir string, fs []findings.Finding) error {
	var b strings.Builder
	for _, f := range fs {
		if f.Status == findings.Open {
			continue
		}
		fmt.Fprintf(&b, "- %s %s: %s — %s", f.Unit, f.Short, f.Headline, f.Status)
		if f.Why != "" {
			b.WriteString(": " + f.Why)
		}
		b.WriteString("\n")
	}
	if b.Len() == 0 {
		return nil
	}
	file, err := os.OpenFile(filepath.Join(dir, ReportFile), os.O_APPEND|os.O_WRONLY, 0o600)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("results: %w", err)
	}
	_, werr := file.WriteString("\n\n# " + WithdrawnHeading + "\n\n" + b.String())
	if err := errors.Join(werr, file.Close()); err != nil {
		return fmt.Errorf("results: %w", err)
	}
	return nil
}

// resultLineText strips Markdown prefixes but keeps a leading minus sign.
// A dash starts a list item only when followed by a space or tab.
func resultLineText(line string) string {
	if strings.TrimLeft(line, "#>*- \t") == "" {
		return "" // a divider such as ---
	}
	for {
		line = strings.TrimLeft(line, "#>* \t")
		if !strings.HasPrefix(line, "- ") && !strings.HasPrefix(line, "-\t") {
			return strings.TrimSpace(line)
		}
		line = line[1:]
	}
}

// Headline is the first line of a unit's first Markdown file that says
// something: not blank, a table row or, when a later line has text, a
// heading (a title such as "method-001 summary" says less than the line
// under it); "" when there is none.
func Headline(unitDir string) string {
	mds := unitMDs(unitDir)
	if len(mds) == 0 {
		return ""
	}
	b, err := os.ReadFile(mds[0])
	if err != nil {
		return ""
	}
	heading := ""
	for line := range strings.SplitSeq(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "|") || strings.HasPrefix(line, "===") {
			continue // a table row, or a file divider of REPORT.md
		}
		text := resultLineText(line)
		if text == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			if heading == "" {
				heading = text
			}
			continue
		}
		return text
	}
	return heading
}

// unitShowMax caps one unit's text in ResultsText, in runes.
const unitShowMax = 40 << 10

// ResultsText is what `lattice campaign results` and lattice_pool results
// show: with no unit, REPORT.md and one line per unit; with a unit, its
// answer in full and its other files.
func ResultsText(home, id string, unit ...string) (string, error) {
	spec, _, err := Load(home, id)
	if err != nil {
		return "", err
	}
	dir := ResultsDir(home, id)
	if _, err := os.Stat(dir); err != nil {
		return "", fmt.Errorf("campaign %s: no results here yet (lattice campaign results %s --fetch)", id, id)
	}
	var b strings.Builder
	if len(unit) > 0 {
		ud := filepath.Join(dir, unit[0])
		if !filepath.IsLocal(unit[0]) {
			return "", fmt.Errorf("unit %q: not a unit name", unit[0])
		}
		text := UnitText(ud, unitShowMax)
		if text == "" {
			return "", fmt.Errorf("unit %s of %s: no answer came home (ls %s)", unit[0], id, ud)
		}
		fmt.Fprintf(&b, "%s\n\n%s\n", ud, text)
		var other []string
		files, _ := filepath.Glob(filepath.Join(ud, "*"))
		for _, x := range files {
			if filepath.Ext(x) != ".md" {
				other = append(other, x)
			}
		}
		if len(other) > 0 {
			b.WriteString("\nits other files:\n")
			for _, x := range other {
				fmt.Fprintf(&b, "  %s\n", x)
			}
		}
		return b.String(), nil
	}
	if rep, err := os.ReadFile(filepath.Join(dir, ReportFile)); err == nil {
		fmt.Fprintf(&b, "%s\n\n%s\n\n", filepath.Join(dir, ReportFile), strings.TrimSpace(string(rep)))
	}
	fmt.Fprintf(&b, "units (%s/<unit>):\n", dir)
	for _, u := range spec.Units {
		h := Headline(filepath.Join(dir, u.ID))
		if h == "" {
			h = "(no answer)"
		}
		if r := []rune(h); len(r) > 140 {
			h = string(r[:139]) + "…"
		}
		fmt.Fprintf(&b, "  %-20s %s\n", u.ID, h)
	}
	return b.String(), nil
}

// WithdrawnHeading heads the findings withdrawn that AppendWithdrawn adds
// at the end of REPORT.md: not a title, and nothing under it is one.
const WithdrawnHeading = "Findings withdrawn"

// ReportTitle is the title of the report in a campaign's results dir: its
// REPORT.md's first heading that a unit wrote (not the "# unit <id>" that
// WriteReport puts over each unit's text), else its first line that says
// something, never from the withdrawn findings at its end; "" when there
// is no report.
func ReportTitle(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, ReportFile))
	if err != nil {
		return ""
	}
	text, _, _ := strings.Cut(string(b), "# "+WithdrawnHeading) // only what comes before it
	first := ""
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		said := resultLineText(line)
		switch {
		case said == "" || strings.HasPrefix(line, "|") || strings.HasPrefix(line, "===") || strings.HasPrefix(line, "# unit "):
		case strings.HasPrefix(line, "#"):
			return said
		case first == "":
			first = said
		}
	}
	return first
}
