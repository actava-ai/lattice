package setup

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

// promptRunner is a runner over scripted keys (then the end of input).
func promptRunner(t *testing.T, keys []rune, live bool) (*runner, *bytes.Buffer) {
	t.Helper()
	var out bytes.Buffer
	env := Env{Out: &out, Style: NewStyle(&out, true), Live: live, Width: func() int { return 40 }}
	env.Key = func(context.Context) (rune, error) {
		if len(keys) == 0 {
			return 0, ErrStop
		}
		k := keys[0]
		keys = keys[1:]
		return k, nil
	}
	held := 0
	env.Hold = func() func() { held++; return func() { held-- } }
	t.Cleanup(func() {
		if held != 0 {
			t.Errorf("terminal still held %d times", held)
		}
	})
	return &runner{env: env, st: env.Style}, &out
}

var threeOpts = []option{
	{value: "a", label: "Alpha", hint: "first"},
	{value: "b", label: "Beta", rec: true},
	{value: "c", label: "Gamma"},
}

func TestSelect(t *testing.T) {
	for _, tc := range []struct {
		name string
		keys []rune
		live bool
		def  string
		want string
		err  error
	}{
		{"Enter takes the recommended row", []rune{Enter}, true, "", "b", nil},
		{"the default beats the recommendation", []rune{Enter}, true, "c", "c", nil},
		{"down then Enter", []rune{KeyDown, Enter}, true, "", "c", nil},
		{"up wraps", []rune{KeyUp, KeyUp, Enter}, true, "", "c", nil},
		{"j and k move", []rune{'j', 'k', 'k', Enter}, true, "", "a", nil},
		{"q is no stop", []rune{'q', Enter}, true, "", "b", nil},
		{"a digit picks without a live terminal", []rune{'3'}, false, "", "c", nil},
		{"a digit is nothing when live", []rune{'3', Enter}, true, "", "b", nil},
		{"Esc goes back", []rune{KeyDown, Esc}, true, "", "", errBack},
		{"Ctrl-C stops", nil, true, "", "", ErrStop},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, out := promptRunner(t, tc.keys, tc.live)
			got, err := r.choose(t.Context(), "Pick one", threeOpts, tc.def, frame{back: true})
			if got != tc.want || !errors.Is(err, tc.err) {
				t.Fatalf("got %q, %v; want %q, %v\n%s", got, err, tc.want, tc.err, out)
			}
			if tc.err == nil && !strings.Contains(out.String(), "o  Pick one") {
				t.Errorf("no collapsed line:\n%s", out)
			}
		})
	}
}

func TestSelectFrame(t *testing.T) {
	r, out := promptRunner(t, []rune{Enter}, false)
	if _, err := r.choose(t.Context(), "Pick one", threeOpts, "", frame{notes: []string{"a note"}}); err != nil {
		t.Fatal(err)
	}
	want := "*  Pick one\n" +
		"|  1 Alpha               first\n" +
		"|  2 Beta   recommended  Enter\n" +
		"|  3 Gamma\n" +
		"|  a note\n" +
		"|  1-3 or Enter\n" +
		"o  Pick one\n|  Beta\n"
	if out.String() != want {
		t.Errorf("got\n%s\nwant\n%s", out, want)
	}
	r, out = promptRunner(t, []rune{KeyDown, Enter}, true)
	if _, err := r.choose(t.Context(), "Pick one", threeOpts, "", frame{back: true}); err != nil {
		t.Fatal(err)
	}
	// The hint wraps on the rail at 40 cells, and the frame counts it.
	for _, w := range []string{"(*) Beta   recommended", "( ) Alpha\r", "(*) Gamma", "up/down move | Enter choose | Esc\r\n|  back", "\x1b[7A\r\x1b[J", "o  Pick one\r\n|  Gamma"} {
		if !strings.Contains(out.String(), w) {
			t.Errorf("live output lacks %q:\n%q", w, out)
		}
	}
}

// A live frame line never runs past the terminal's width, so the count
// of lines to go back up holds.
func TestLiveFrameFitsWidth(t *testing.T) {
	r, out := promptRunner(t, []rune{Enter}, true)
	long := []option{{value: "x", label: strings.Repeat("long ", 20)}}
	if _, err := r.choose(t.Context(), "Q", long, "", frame{}); err != nil {
		t.Fatal(err)
	}
	for l := range strings.SplitSeq(out.String(), "\r\n") {
		if i := strings.LastIndex(l, "\x1b[J"); i >= 0 {
			l = l[i+3:]
		}
		if len(l) > 39 {
			t.Errorf("line of %d cells on a 40-cell terminal: %q", len(l), l)
		}
	}
}

func TestMulti(t *testing.T) {
	for _, tc := range []struct {
		name string
		keys []rune
		live bool
		on   []bool
		want string
	}{
		{"Enter keeps the ticks", []rune{Enter}, true, []bool{true, false, true}, "a,c"},
		{"space ticks the cursor row", []rune{KeyDown, Space, Enter}, true, []bool{true, false, false}, "a,b"},
		{"a ticks all", []rune{'a', Enter}, true, []bool{true, false, false}, "a,b,c"},
		{"a again unticks all", []rune{'a', 'a', Enter}, true, nil, ""},
		{"digits tick without a live terminal", []rune{'2', '1', Enter}, false, []bool{true, false, false}, "b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, out := promptRunner(t, tc.keys, tc.live)
			got, err := r.pick(t.Context(), "Which?", threeOpts, tc.on, frame{})
			if err != nil || strings.Join(got, ",") != tc.want {
				t.Fatalf("got %v, %v; want %q\n%s", got, err, tc.want, out)
			}
		})
	}
}

func TestText(t *testing.T) {
	valid := func(s string) string {
		if strings.Contains(s, " ") {
			return "no spaces"
		}
		return ""
	}
	for _, tc := range []struct {
		name string
		keys []rune
		want string
		err  error
		show string
	}{
		{"Enter keeps the default", []rune{Enter}, "main", nil, "_main"},
		{"typing replaces it", []rune{'s', 'c', 'i', Enter}, "sci", nil, "sci_"},
		{"q and j are text", []rune{'q', 'j', Enter}, "qj", nil, "Enter done"},
		{"backspace", []rune{'a', 'b', Backspace, Enter}, "a", nil, "Enter keeps main"},
		{"all erased keeps the default", []rune{'a', Backspace, Enter}, "main", nil, ""},
		{"an invalid answer is refused", []rune{'a', Space, 'b', Enter, Backspace, Backspace, Enter}, "a", nil, "no spaces"},
		{"arrows are not text", []rune{KeyLeft, 'x', Enter}, "x", nil, ""},
		{"Esc goes back", []rune{'x', Esc}, "", errBack, ""},
		{"Ctrl-C stops", []rune{'x'}, "", ErrStop, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, out := promptRunner(t, tc.keys, true)
			got, err := r.typed(t.Context(), "Pool name", "main", valid, frame{back: true})
			if got != tc.want || !errors.Is(err, tc.err) {
				t.Fatalf("got %q, %v; want %q, %v\n%s", got, err, tc.want, tc.err, out)
			}
			if !strings.Contains(out.String(), tc.show) {
				t.Errorf("output lacks %q:\n%q", tc.show, out)
			}
		})
	}
}

func TestConfirm(t *testing.T) {
	for _, tc := range []struct {
		name string
		keys []rune
		def  bool
		want bool
		err  error
	}{
		{"Enter keeps No", []rune{Enter}, false, false, nil},
		{"y answers at once", []rune{'y'}, false, true, nil},
		{"N answers at once", []rune{'N'}, true, false, nil},
		{"arrows move", []rune{KeyRight, Enter}, false, true, nil},
		{"Esc goes back", []rune{Esc}, false, false, errBack},
		{"Ctrl-C stops", nil, false, false, ErrStop},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, out := promptRunner(t, tc.keys, true)
			got, err := r.confirm(t.Context(), "Sure?", tc.def, frame{back: true})
			if got != tc.want || !errors.Is(err, tc.err) {
				t.Fatalf("got %v, %v; want %v, %v\n%s", got, err, tc.want, tc.err, out)
			}
		})
	}
}

// Esc where nothing comes before is ignored, and the hint does not offer it.
func TestEscWithNowhereToGo(t *testing.T) {
	r, out := promptRunner(t, []rune{Esc, Enter}, false)
	got, err := r.choose(t.Context(), "Pick one", threeOpts, "", frame{})
	if err != nil || got != "b" || strings.Contains(out.String(), "Esc back") {
		t.Fatalf("got %q, %v\n%s", got, err, out)
	}
}

// A secret shows one mark per character while typed and, once answered,
// eight marks and its last four: never the key, never its length.
func TestSecret(t *testing.T) {
	key := "dtn_0123456789abcdefWXYZ"
	for _, tc := range []struct {
		name  string
		keys  []rune
		want  string
		shown []string
		err   error
	}{
		{"masked as typed, the last four once answered", append([]rune(key), Enter), key,
			[]string{"|  " + strings.Repeat("*", len(key)) + "_", "o  Daytona API key\r\n|  ********WXYZ\r\n"}, nil},
		{"a short key shows none of it", []rune("abc\r"), "abc", []string{"o  Daytona API key\r\n|  ********\r\n"}, nil},
		{"Backspace takes a character back", []rune{'a', 'b', Backspace, Enter}, "a", []string{"|  **_", "|  *_"}, nil},
		{"Enter on nothing skips", []rune{Enter}, "", []string{"Enter skips", "|  skipped"}, nil},
		{"Ctrl-C collapses it, masked", []rune(key[:20]), "", []string{"x  Daytona API key\r\n|  ********cdef\r\n"}, ErrStop},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, out := promptRunner(t, tc.keys, true)
			got, err := r.secret(t.Context(), "Daytona API key")
			if got != tc.want || !errors.Is(err, tc.err) {
				t.Fatalf("got %q, %v; want %q, %v", got, err, tc.want, tc.err)
			}
			for _, w := range tc.shown {
				if !strings.Contains(out.String(), w) {
					t.Errorf("output lacks %q:\n%q", w, out)
				}
			}
			if strings.Contains(out.String(), key[:8]) {
				t.Errorf("the key is on screen:\n%q", out)
			}
		})
	}
}

// A secret read without a live terminal still holds the terminal raw for
// the whole read, so no key of it echoes.
func TestSecretHeldWithoutLive(t *testing.T) {
	r, _ := promptRunner(t, []rune("abc\r"), false)
	hold := r.env.Hold
	held, during := 0, true
	r.env.Hold = func() func() {
		held++
		release := hold()
		return func() { held--; release() }
	}
	key := r.env.Key
	r.env.Key = func(ctx context.Context) (rune, error) {
		during = during && held == 1
		return key(ctx)
	}
	got, err := r.secret(t.Context(), "Daytona API key")
	if got != "abc" || err != nil || !during || held != 0 {
		t.Errorf("got %q, %v; held through every key %v, still held %d", got, err, during, held)
	}
}
