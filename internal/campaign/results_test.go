package campaign

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/findings"
	"github.com/actava-ai/lattice/internal/pool"
)

// tgz is a gzipped tar of name → content; a name ending in "@" is a symlink.
func tgz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for name, body := range files {
		h := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}
		if link, ok := strings.CutSuffix(name, "@"); ok {
			h = &tar.Header{Name: link, Linkname: body, Typeflag: tar.TypeSymlink}
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestResultsComeHomeWithAReport(t *testing.T) {
	home := t.TempDir()
	dir := Dir(home, "c1")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := "[campaign]\npool = \"p\"\n\n[unit.pi]\ncount = \"2\"\ngoal = \"g {i}\"\n\n[unit.summary]\nneeds = [\"pi\"]\ngoal = \"sum\"\n"
	if err := os.WriteFile(filepath.Join(dir, "campaign.toml"), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	spec, _, err := Load(home, "c1")
	if err != nil {
		t.Fatal(err)
	}
	if got := spec.Finals(); len(got) != 1 || got[0] != "summary" {
		t.Fatalf("finals %v, want [summary]", got)
	}
	n, err := Unpack(tgz(t, map[string]string{
		"./pi-001/result.md":   "# Monte Carlo\n\nestimate 3.1416\n",
		"./pi-002/summary.md":  "| a | b |\n|---|---|\nLeibniz 3.14159\n",
		"./summary/summary.md": "short: Chudnovsky wins\n",
		"./summary/REPORT.md":  "## Ranking\n1. Chudnovsky\n",
		"../escape.md":         "never written",
		"./pi-001/link@":       "/etc/passwd",
	}), ResultsDir(home, "c1"))
	if err != nil || n != 4 {
		t.Fatalf("Unpack: %d files, %v; want 4", n, err)
	}
	if _, err := os.Stat(filepath.Join(Dir(home, "c1"), "escape.md")); err == nil {
		t.Error("a path out of the results directory was written")
	}
	if err := WriteReport(spec, ResultsDir(home, "c1")); err != nil {
		t.Fatal(err)
	}
	all, err := ResultsText(home, "c1")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Ranking", "short: Chudnovsky wins", "pi-001", "estimate 3.1416", "Leibniz 3.14159"} {
		if !strings.Contains(all, want) {
			t.Errorf("results text lacks %q:\n%s", want, all)
		}
	}
	one, err := ResultsText(home, "c1", "pi-001")
	if err != nil || !strings.Contains(one, "estimate 3.1416") {
		t.Errorf("unit text %q, %v", one, err)
	}
	for _, bad := range []string{"../c1", "pi-009"} {
		if _, err := ResultsText(home, "c1", bad); err == nil {
			t.Errorf("unit %q: want an error", bad)
		}
	}
	if _, err := ResultsText(home, "nope"); err == nil {
		t.Error("unknown campaign: want an error")
	}
}

func TestResultHeadlinesKeepMinusSigns(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"-0.42 (95% CI)", "-0.42 (95% CI)"},
		{"- -0.42", "-0.42"},
		{"# -0.42", "-0.42"},
		{"> -\t-1.2e-3", "-1.2e-3"},
		{"---\n- ordinary item", "ordinary item"},
	} {
		dir := t.TempDir()
		for _, name := range []string{"summary.md", ReportFile} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(tc.text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if got := Headline(dir); got != tc.want {
			t.Errorf("Headline for %q = %q, want %q", tc.text, got, tc.want)
		}
		if got := ReportTitle(dir); got != tc.want {
			t.Errorf("ReportTitle for %q = %q, want %q", tc.text, got, tc.want)
		}
	}
}

func TestAppendWithdrawn(t *testing.T) {
	at := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	fs := []findings.Finding{
		{Discovery: pool.Discovery{ID: "f1", Unit: "a", Headline: "pi is 3"}, Short: "a/1", Status: findings.Open},
		{Discovery: pool.Discovery{ID: "f2", Unit: "a", Headline: "pi is 3.2", At: at}, Short: "a/2", Status: findings.Retracted, Why: "bad seed"},
		{Discovery: pool.Discovery{ID: "f3", Unit: "b", Headline: "e is 2.7"}, Short: "b/1", Status: findings.Superseded, Why: "superseded by attempt 2"},
	}
	dir := t.TempDir()
	if err := AppendWithdrawn(dir, fs); err != nil { // no REPORT.md: nothing written
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ReportFile)); err == nil {
		t.Fatal("AppendWithdrawn created a REPORT.md")
	}
	if err := os.WriteFile(filepath.Join(dir, ReportFile), []byte("# unit s\n\nshort\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := AppendWithdrawn(dir, fs[:1]); err != nil { // nothing withdrawn: untouched
		t.Fatal(err)
	}
	if err := AppendWithdrawn(dir, fs); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, ReportFile))
	want := "# unit s\n\nshort\n\n\n# Findings withdrawn\n\n" +
		"- a a/2: pi is 3.2 — retracted: bad seed\n" +
		"- b b/1: e is 2.7 — superseded: superseded by attempt 2\n"
	if string(b) != want {
		t.Errorf("REPORT.md:\n%q\nwant\n%q", b, want)
	}
}
