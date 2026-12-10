package campaign

import "testing"

// Why a campaign did not start is kept by id until the id is started
// again; an id never refused has none.
func TestRefusal(t *testing.T) {
	home := t.TempDir()
	if got := Refusal(home, "c1"); got != "" {
		t.Fatalf("before any refusal: %q", got)
	}
	why := "campaign c1 did not start: preflight failed\n✗ nvidia-smi works"
	if err := SetRefusal(home, "c1", why+"\n"); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"c1": why, "c2": ""} {
		if got := Refusal(home, id); got != want {
			t.Errorf("Refusal(%s) = %q, want %q", id, got, want)
		}
	}
	ClearRefusal(home, "c1")
	ClearRefusal(home, "c2") // none to forget
	if got := Refusal(home, "c1"); got != "" {
		t.Errorf("after it was started again: %q", got)
	}
}
