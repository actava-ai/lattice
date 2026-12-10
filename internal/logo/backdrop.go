package logo

import (
	"image/color"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
)

// Blurred frosted-glass backdrop parameters shared by the overview and ACP
// panes.
const (
	GlassDim     = 0.22           // low opacity inside tiles, panels and ACP panes
	CrispCols    = 2 * FlowLevels // crisp colour slots (ink + accent)
	GlassSteps   = FlowLevels / 2 // 8 shades per role: soft blur + half the cell churn
	BackdropCols = CrispCols + 2*GlassSteps
)

// BackdropSpan is a half-open column range [C0, C1) on a row that shows the
// backdrop instead of foreground content, in blurred low-opacity glass or in
// crisp cells.
type BackdropSpan struct {
	C0, C1 int
	Glass  bool
}

// BackdropLine is one parsed screen row: verbatim foreground segments
// interleaved with backdrop spans (len(Segs) == len(Spans)+1 when Spans exist).
type BackdropLine struct {
	Raw   string
	Segs  []string
	Spans []BackdropSpan
}

// GlassCell maps a raw FlowCell to its blurred, low-opacity frosted-glass
// counterpart (soft stipple ░ / ·, quantized to 8 shades per role) for empty
// cells inside tiles, panels and ACP panes.
func GlassCell(c FlowCell) FlowCell {
	if c.Col < 0 {
		return c
	}
	role := c.Col / FlowLevels
	step := (c.Col % FlowLevels) / 2
	ch := '░'
	if c.R == ':' {
		ch = '·'
	}
	return FlowCell{R: ch, Col: CrispCols + role*GlassSteps + step}
}

// BackdropEscapes builds the combined colour escape table for the terminal's
// lipgloss colour profile: CrispCols open-area colours at dim followed by
// 2*GlassSteps blurred glass colours at GlassDim. Returns nil without colour.
func BackdropEscapes(dim float64) []string {
	crisp := FlowEscapes(dim)
	if crisp == nil {
		return nil
	}
	rawGlass := FlowEscapes(GlassDim)
	if rawGlass == nil {
		return nil
	}
	out := make([]string, 0, BackdropCols)
	out = append(out, crisp...)
	for role := range 2 {
		base := role * FlowLevels
		for step := range GlassSteps {
			out = append(out, rawGlass[base+step*2+1])
		}
	}
	return out
}

// GlassEscapesFor builds a BackdropCols escape table with blurred glass
// colours encoded for an explicit colorprofile.Profile (used by acphost).
// Returns nil when p has no colour.
func GlassEscapesFor(p colorprofile.Profile) []string {
	if p <= colorprofile.Ascii {
		return nil
	}
	rawGlass := FlowColours(GlassDim)
	out := make([]string, BackdropCols)
	for role := range 2 {
		base := role * FlowLevels
		for step := range GlassSteps {
			c, ok := parseHexColor(rawGlass[base+step*2+1])
			if !ok {
				return nil
			}
			var st ansi.Style
			st = st.ForegroundColor(p.Convert(c))
			out[CrispCols+role*GlassSteps+step] = st.String()
		}
	}
	return out
}

func parseHexColor(s string) (color.RGBA, bool) {
	s = strings.TrimPrefix(s, "#")
	if len(s) != 6 {
		return color.RGBA{}, false
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return color.RGBA{}, false
	}
	return color.RGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 0xff}, true
}

// WriteBackdropSpan writes one backdrop span (crisp or blurred glass), records
// the rendered cells into drawn when non-nil so BackdropPatcher diffs
// apples-to-apples, and resets the style after the span.
func WriteBackdropSpan(b *strings.Builder, cells, drawn []FlowCell, esc []string, glass bool) {
	b.WriteString("\x1b[0m")
	cur := int8(-1)
	for i, c := range cells {
		if glass {
			c = GlassCell(c)
		}
		if i < len(drawn) {
			drawn[i] = c
		}
		if c.Col >= 0 && c.Col != cur {
			b.WriteString(esc[c.Col])
			cur = c.Col
		}
		b.WriteRune(c.R)
	}
	b.WriteString("\x1b[0m")
}

type patchCell struct {
	r, c int16
	ch   rune
}

// BackdropPatcher emits colour-bucketed cell-delta ANSI sequences for changed
// backdrop cells, reusing its scratch buffers across frames with zero allocs.
type BackdropPatcher struct {
	buf     []byte
	buckets [BackdropCols + 1][]patchCell
}

// Patch diffs cells against drawn across lines[rowStart:rowEnd], updates drawn
// in place, and returns the ANSI bytes (starting and ending with \x1b[0m) for
// only the changed cells, or nil when nothing changed. rowOffset is subtracted
// from each screen row index r to index into cells and drawn.
func (p *BackdropPatcher) Patch(lines []BackdropLine, rowStart, rowEnd, w, rowOffset int, cells, drawn []FlowCell, esc []string) []byte {
	for i := range p.buckets {
		p.buckets[i] = p.buckets[i][:0]
	}
	changed := false
	for r := rowStart; r < rowEnd; r++ {
		rowOff := (r - rowOffset) * w
		for _, sp := range lines[r].Spans {
			for c := sp.C0; c < sp.C1; c++ {
				idx := rowOff + c
				cell := cells[idx]
				if sp.Glass {
					cell = GlassCell(cell)
				}
				if cell == drawn[idx] {
					continue
				}
				drawn[idx] = cell
				b := int(cell.Col) + 1
				p.buckets[b] = append(p.buckets[b], patchCell{int16(r), int16(c), cell.R})
				changed = true
			}
		}
	}
	if !changed {
		return nil
	}
	buf := append(p.buf[:0], "\x1b[0m"...)
	curR, curC := -1, -1
	for b, list := range p.buckets {
		if len(list) == 0 {
			continue
		}
		if b > 0 {
			buf = append(buf, esc[b-1]...)
		}
		for _, cell := range list {
			r, c := int(cell.r), int(cell.c)
			if r != curR || c != curC {
				buf = appendCursorMove(buf, curR, curC, r, c)
			}
			buf = utf8.AppendRune(buf, cell.ch)
			curR, curC = r, c+1
		}
	}
	buf = append(buf, "\x1b[0m"...)
	p.buf = buf
	return buf
}

func appendCursorMove(buf []byte, curR, curC, r, c int) []byte {
	if r == curR && c > curC {
		d := c - curC
		buf = append(buf, "\x1b["...)
		if d > 1 {
			buf = strconv.AppendInt(buf, int64(d), 10)
		}
		return append(buf, 'C')
	}
	buf = append(buf, "\x1b["...)
	buf = strconv.AppendInt(buf, int64(r+1), 10)
	buf = append(buf, ';')
	buf = strconv.AppendInt(buf, int64(c+1), 10)
	return append(buf, 'H')
}

// ParseBackdropLine splits one styled terminal row into its foreground and
// the span the backdrop shows in. Only an empty row takes the
// backdrop, across its whole width: plain spaces with no background,
// reverse, underline or strikethrough SGR. A row holding any visible cell
// (text, a box, a hint line) keeps none, so the pattern never shows between
// words and every line of text reads on a clean row.
func ParseBackdropLine(line string, width int, glass bool) BackdropLine {
	out := BackdropLine{Raw: line}
	if width <= 0 {
		return out
	}
	var mask uint8
	first := len(line) // where the row's first space is: the escapes before it are kept
	for i := 0; i < len(line); {
		if line[i] == '\x1b' {
			end, isSGR, params := scanEscape(line, i)
			if isSGR {
				mask = applySGRMask(mask, params)
			}
			i = end
			continue
		}
		if line[i] != ' ' || mask != 0 {
			return out
		}
		first = min(first, i)
		i++
	}
	out.Segs = []string{line[:first], ""}
	out.Spans = []BackdropSpan{{C0: 0, C1: width, Glass: glass}}
	return out
}

func scanEscape(s string, i int) (end int, isSGR bool, params string) {
	if i+1 >= len(s) {
		return len(s), false, ""
	}
	switch s[i+1] {
	case '[':
		j := i + 2
		for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
			j++
		}
		if j < len(s) {
			if s[j] == 'm' {
				return j + 1, true, s[i+2 : j]
			}
			return j + 1, false, ""
		}
		return len(s), false, ""
	case ']':
		j := i + 2
		for j < len(s) {
			if s[j] == '\x07' {
				return j + 1, false, ""
			}
			if s[j] == '\x1b' && j+1 < len(s) && s[j+1] == '\\' {
				return j + 2, false, ""
			}
			j++
		}
		return len(s), false, ""
	default:
		return i + 2, false, ""
	}
}

const (
	maskBG uint8 = 1 << iota
	maskReverse
	maskUnderline
	maskStrike
)

func applySGRMask(mask uint8, params string) uint8 {
	if params == "" {
		return 0
	}
	for i := 0; i < len(params); {
		v, next := nextSGRInt(params, i)
		i = next
		switch {
		case v == 0:
			mask = 0
		case v == 4:
			mask |= maskUnderline
		case v == 7:
			mask |= maskReverse
		case v == 9:
			mask |= maskStrike
		case v == 24:
			mask &^= maskUnderline
		case v == 27:
			mask &^= maskReverse
		case v == 29:
			mask &^= maskStrike
		case (v >= 40 && v <= 47) || (v >= 100 && v <= 107):
			mask |= maskBG
		case v == 49:
			mask &^= maskBG
		case v == 48:
			mask |= maskBG
			i = skipExtColor(params, i)
		case v == 38 || v == 58:
			i = skipExtColor(params, i)
		}
	}
	return mask
}

func nextSGRInt(s string, i int) (int, int) {
	v := 0
	for i < len(s) && s[i] != ';' && s[i] != ':' {
		if s[i] >= '0' && s[i] <= '9' {
			v = v*10 + int(s[i]-'0')
		}
		i++
	}
	if i < len(s) {
		i++
	}
	return v, i
}

func skipExtColor(s string, i int) int {
	if i >= len(s) {
		return i
	}
	mode, next := nextSGRInt(s, i)
	switch mode {
	case 5:
		_, next = nextSGRInt(s, next)
	case 2:
		for range 3 {
			_, next = nextSGRInt(s, next)
		}
	}
	return next
}
