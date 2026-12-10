package gridview

// Wrapping that never cuts: a line too long for the pane is set
// over more lines at the places a reader would break it, the widest
// first: between its groups, then at the commas inside a group, then at
// its spaces. A name or an id with a hyphen stays whole, and a number
// stays with the word it counts ("1 failed").

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// flow sets parts over lines of room columns, sep between those that
// share a line and each part whole; a part wider than a line is set by
// wrap on lines of its own, and the part after it starts a new line.
// Nothing is cut.
func flow(parts []string, sep string, room int, wrap func(string, int) []string) []string {
	var lines []string
	open := false // the last line holds whole parts only, and may take another
	for _, part := range parts {
		if n := len(lines); open && lipgloss.Width(lines[n-1]+sep+part) <= room {
			lines[n-1] += sep + part
			continue
		}
		set := wrap(part, room)
		lines, open = append(lines, set...), len(set) == 1
	}
	return lines
}

// wrapWords is text wrapped to w columns at its spaces only, where
// wrapText also breaks after a hyphen: "u-001/1" stays whole. A word that
// ends in a digit keeps the word after it on its line, so a count is
// never parted from what it counts. A word wider than a line is the one
// thing it cuts.
func wrapWords(text string, w int) []string {
	var tokens []string
	glue := false
	for word := range strings.FieldsSeq(text) {
		if glue {
			tokens[len(tokens)-1] += " " + word
		} else {
			tokens = append(tokens, word)
		}
		glue = word[len(word)-1] >= '0' && word[len(word)-1] <= '9'
	}
	var lines []string
	for _, tok := range tokens {
		if n := len(lines); n > 0 && lipgloss.Width(lines[n-1]+" "+tok) <= w {
			lines[n-1] += " " + tok
			continue
		}
		if lipgloss.Width(tok) > w { // wider than a line: cut, there is no other way
			lines = append(lines, wrapText(tok, w)...)
			continue
		}
		lines = append(lines, tok)
	}
	if len(lines) == 0 {
		return []string{""}
	}
	return lines
}

// wrapCommas is a group wider than a line set at its commas, each comma
// kept at the end of its line; with a clause wider than a line, the group
// wraps at its words instead.
func wrapCommas(text string, w int) []string {
	clauses := strings.Split(text, ", ")
	for i := range clauses {
		if i < len(clauses)-1 {
			clauses[i] += ","
		}
		if lipgloss.Width(clauses[i]) > w {
			return wrapWords(text, w)
		}
	}
	return flow(clauses, " ", w, wrapWords)
}

// summaryGroups are an ended campaign's summary in its groups, which " · "
// parts: the count of flagged findings ("2 ★") belongs to the findings
// before it, though a dot parts them too.
func summaryGroups(summary string) []string {
	var groups []string
	for part := range strings.SplitSeq(summary, segSep) {
		if n := len(groups); n > 0 && strings.HasSuffix(part, " "+looks[Found].Glyph) {
			groups[n-1] += segSep + part
			continue
		}
		groups = append(groups, part)
	}
	return groups
}
