package suggest

import "testing"

func TestClosest(t *testing.T) {
	cmds := []string{"run", "resume", "status", "view", "stop", "send", "ls", "results"}
	tests := []struct {
		word, want string
	}{
		{"statsu", "status"},  // transposed letters
		{"stat", "status"},    // a prefix
		{"result", "results"}, // a prefix the other way
		{"sned", "send"},      // a short typo
		{"list", ""},          // nothing near enough
		{"", ""},
		{"STATUS", "status"},
	}
	for _, tt := range tests {
		if got := Closest(tt.word, cmds); got != tt.want {
			t.Errorf("Closest(%q) = %q, want %q", tt.word, got, tt.want)
		}
	}
}

func TestHint(t *testing.T) {
	if got := Hint("jsn", []string{"json", "all"}); got != "; did you mean json?" {
		t.Errorf("Hint = %q", got)
	}
	if got := Hint("zzz", []string{"json", "all"}); got != "" {
		t.Errorf("Hint with no near option = %q, want empty", got)
	}
}
