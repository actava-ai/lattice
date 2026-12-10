package gridview

import (
	"strings"
	"testing"
)

// wrapText drops control characters, so the reader never rings the bell or
// moves the cursor with a report's text.
func TestWrapTextDropsControlCharacters(t *testing.T) {
	got := strings.Join(wrapText("bell\x07 back\x08space over\rwritten\x7f\ttab", 80), "|")
	if got != "bell backspace overwritten    tab" {
		t.Errorf("wrapText = %q", got)
	}
}
