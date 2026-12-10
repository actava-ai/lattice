package trust

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// markCodex sets trust_level = "trusted" in the [projects."<dir>"] table of
// Codex's config.toml, which is what Codex's own trust dialog writes.
// A table that is there gets its trust_level set, a missing
// one is appended; every other line of the file is kept as it was.
func markCodex(home string, env Env, dir string) (Result, error) {
	path := filepath.Join(codexHome(home, env), "config.toml")
	r := Result{Tool: "codex", File: path}
	changed, err := edit(path, func(old []byte) ([]byte, bool, error) {
		text, changed, err := trustCodexProject(string(old), dir)
		if err != nil {
			return nil, false, errParse(path, err)
		}
		return []byte(text), changed, nil
	})
	r.Changed = changed
	return r, err
}

// codexHome is $CODEX_HOME or ~/.codex.
func codexHome(home string, env Env) string {
	if v := strings.TrimSpace(env("CODEX_HOME")); v != "" {
		return absDir(home, v)
	}
	return filepath.Join(home, ".codex")
}

var (
	// codexProjectRe is a [projects."<dir>"] (or '<dir>') table header.
	codexProjectRe = regexp.MustCompile(`^[ \t]*\[[ \t]*projects[ \t]*\.[ \t]*("(?:[^"\\]|\\.)*"|'[^']*')[ \t]*\][ \t]*(?:#.*)?$`)
	tableRe        = regexp.MustCompile(`^[ \t]*\[`)
	trustLevelRe   = regexp.MustCompile(`^([ \t]*)trust_level[ \t]*=[ \t]*(.*?)[ \t]*(#.*)?$`)
)

// trustedLine is the trust_level assignment lattice writes.
const trustedLine = `trust_level = "trusted"`

// trustCodexProject returns text with dir's project table trusted, and
// whether anything changed. Lines it adds end the way the file's do.
func trustCodexProject(text, dir string) (string, bool, error) {
	eol := "\n"
	if strings.Contains(text, "\r\n") {
		eol = "\r\n"
	}
	lines := strings.SplitAfter(text, "\n")
	start := codexProjectLine(lines, dir)
	if start < 0 {
		// The dir under [projects] in some other shape (an inline table, a
		// dotted key): a second definition would make Codex refuse the
		// whole file.
		if codexOtherDef(dir).MatchString(text) {
			return "", false, fmt.Errorf("project %s is not a [projects.\"…\"] table", dir)
		}
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += eol
		}
		if text != "" {
			text += eol
		}
		return text + "[projects." + codexQuote(dir) + "]" + eol + trustedLine + eol, true, nil
	}
	for i := start + 1; i < len(lines) && !tableRe.MatchString(lines[i]); i++ {
		body, end := cutEOL(lines[i])
		m := trustLevelRe.FindStringSubmatch(body)
		if m == nil {
			continue
		}
		if tomlKey(m[2]) == "trusted" {
			return text, false, nil
		}
		line := m[1] + trustedLine
		if m[3] != "" {
			line += " " + m[3]
		}
		lines[i] = line + end
		return strings.Join(lines, ""), true, nil
	}
	head, end := cutEOL(lines[start])
	if end == "" {
		end = eol
	}
	lines[start] = head + end + trustedLine + end
	return strings.Join(lines, ""), true, nil
}

// codexProjectLine is the index of dir's [projects."<dir>"] header, -1
// when there is none.
func codexProjectLine(lines []string, dir string) int {
	for i, l := range lines {
		body, _ := cutEOL(l)
		if m := codexProjectRe.FindStringSubmatch(body); m != nil && tomlKey(m[1]) == dir {
			return i
		}
	}
	return -1
}

// codexOtherDef matches dir used as a key in a form other than the table
// header: "<dir>" or '<dir>' followed by = or a dot.
func codexOtherDef(dir string) *regexp.Regexp {
	keys := regexp.QuoteMeta(codexQuote(dir))
	if !strings.ContainsAny(dir, "'\n") {
		keys += "|" + regexp.QuoteMeta("'"+dir+"'")
	}
	return regexp.MustCompile(`(?:` + keys + `)[ \t]*[=.]`)
}

// cutEOL splits a line from its line ending ("\r\n", "\n" or none).
func cutEOL(l string) (body, eol string) {
	if b, ok := strings.CutSuffix(l, "\r\n"); ok {
		return b, "\r\n"
	}
	if b, ok := strings.CutSuffix(l, "\n"); ok {
		return b, "\n"
	}
	return l, ""
}

// codexQuote writes dir as a TOML basic string.
func codexQuote(dir string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(dir) + `"`
}

// tomlKey reads a quoted TOML key or string: a 'literal' as it is, a
// "basic" one with its escapes resolved. Anything else comes back as given.
func tomlKey(s string) string {
	switch {
	case len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'':
		return s[1 : len(s)-1]
	case len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"':
		if v, err := strconv.Unquote(s); err == nil {
			return v
		}
	}
	return s
}
