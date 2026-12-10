// Package suggest finds the valid name a mistyped or guessed one most
// likely meant, for "did you mean" hints in usage errors.
package suggest

import (
	"slices"
	"strings"
)

// Closest is the option nearest to word: one that starts with it or it
// starts with (three letters at least), else the one within a typo's edit
// distance. It is "" when no option is near enough to be a likely mistake.
func Closest(word string, options []string) string {
	w := strings.ToLower(word)
	if w == "" {
		return ""
	}
	best, bestD := "", maxDistance(w)+1
	for _, o := range slices.Sorted(slices.Values(options)) {
		lo := strings.ToLower(o)
		if lo == w {
			return o
		}
		short := min(len(lo), len(w))
		if short >= 3 && (strings.HasPrefix(lo, w) || strings.HasPrefix(w, lo)) {
			return o
		}
		if d := distance(w, lo); d < bestD {
			best, bestD = o, d
		}
	}
	return best
}

// Hint is "; did you mean X?" for the closest option, or "".
func Hint(word string, options []string) string {
	if c := Closest(word, options); c != "" {
		return "; did you mean " + c + "?"
	}
	return ""
}

// maxDistance is how many edits still read as a typo of a word that long.
func maxDistance(w string) int {
	if len(w) < 5 {
		return 1
	}
	return 2
}

// distance is the edit distance between a and b, by bytes, with a swap
// of two neighbours as one edit (optimal string alignment): the commonest
// typo.
func distance(a, b string) int {
	d := make([][]int, len(a)+1)
	for i := range d {
		d[i] = make([]int, len(b)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(a)][len(b)]
}
