package gridview

// Tiles and chips: the grid when units are few enough to name. A tile is
// a unit's box as the wall shows an agent: its name and state on top, its
// latest lines below (the live screen of a running agent when tiles are
// tall enough, else its last line or its answer's headline).

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/actava-ai/lattice/internal/theme"
)

// Live screens: tiles with at least tailRows rows inside show running
// agents' screens, read for at most maxTails agents a refresh.
const (
	tailRows  = 3
	maxTails  = 16
	tailWait  = 10 * time.Second
	tailLimit = 4 // reads at once
)

type tailsMsg map[string]string

// wantTails is the running agents whose screens the strip's tiles and the
// visible tiles show, the strip's first.
func (m *Model) wantTails() []string {
	if m.detail != nil || m.inList {
		return nil
	}
	var out []string
	add := func(cells []Cell) {
		for _, c := range cells {
			if c.Live && c.Agent != "" && len(out) < maxTails && !slices.Contains(out, c.Agent) {
				out = append(out, c.Agent)
			}
		}
	}
	if m.stripRows() > 0 {
		add(m.nowCells())
	}
	if lay := m.layout(); lay.Mode == ModeTile && lay.TileH-3 >= tailRows {
		add(m.visible())
	}
	return out
}

// fetchTails reads the screens of the running agents the tiles show.
func (m *Model) fetchTails() tea.Cmd {
	agents := m.wantTails()
	if len(agents) == 0 || m.tailing {
		return nil
	}
	m.tailing = true
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, tailWait)
		defer cancel()
		out := tailsMsg{}
		var mu sync.Mutex
		var wg sync.WaitGroup
		sem := make(chan struct{}, tailLimit)
		for _, a := range agents {
			wg.Go(func() {
				sem <- struct{}{}
				defer func() { <-sem }()
				if s, err := m.src.Peek(ctx, a); err == nil {
					mu.Lock()
					out[a] = s
					mu.Unlock()
				}
			})
		}
		wg.Wait()
		return out
	}
}

func (m *Model) tileGrid(lay Layout, cells []Cell) string {
	var b strings.Builder
	for r := range lay.Rows {
		var row []string
		for c := range lay.Cols {
			i := r*lay.Cols + c
			if i >= len(cells) {
				break
			}
			row = append(row, m.tile(cells[i], lay, i == m.cursor))
		}
		b.WriteString(m.tileRow(row))
	}
	return b.String()
}

// tileRow is tiles side by side, a line each of their rows.
func (m *Model) tileRow(tiles []string) string {
	var b strings.Builder
	for l := range strings.SplitSeq(lipgloss.JoinHorizontal(lipgloss.Top, tiles...), "\n") {
		b.WriteString(" " + ansi.Truncate(l, m.w-2, "") + "\n")
	}
	return b.String()
}

// liveBorders are the states whose tile's border takes their colour: a
// live agent's, or one that calls for a look.
var liveBorders = []string{Working, Background, Waiting, Stalled, Failed, Found}

// tile is one unit's box, lay.CellW wide (a column of it is the gap to
// the next) and lay.TileH high; a short tile has no border.
func (m *Model) tile(c Cell, lay Layout, cursor bool) string {
	lk := lookOf(c.State)
	boxed := lay.TileH >= boxTileH
	inW, inH := lay.CellW-1, lay.TileH
	if boxed {
		inW, inH = lay.CellW-3, lay.TileH-2
	} else if inH >= 3 {
		inH-- // the last row parts it from the tile below
	}
	nameSt := fg(c.nameColor(theme.Text)).Bold(true)
	if cursor && !boxed {
		nameSt = nameSt.Underline(true).Background(lipgloss.Color(theme.Surface1))
	}
	where := ""
	if c.Local {
		where = fg(theme.Text).Render(LocalMark) + " "
	}
	// The glyph already says the state: a narrow tile drops the time's
	// limit, the word and then the time before it cuts the name.
	room := inW - 2 - lipgloss.Width(where)
	right := headRight(c, room-lipgloss.Width(c.ID)-1)
	rw := lipgloss.Width(right)
	name := nameSt.Render(clip(c.ID, max(4, room-rw-min(1, rw))))
	head := fg(lk.Color()).Render(lk.Glyph) + " " + where + name
	head += strings.Repeat(" ", max(1, inW-lipgloss.Width(head)-rw)) + right
	lines := []string{head}
	for _, l := range m.tileBody(c, inW, inH-1) {
		lines = append(lines, fg(theme.Subtext0).Render(l))
	}
	if !boxed {
		return lipgloss.NewStyle().Width(lay.CellW).Height(lay.TileH).MaxHeight(lay.TileH).Render(strings.Join(lines, "\n"))
	}
	border := lipgloss.NormalBorder() // square, as every box; the cursor's is heavier
	bc := theme.Surface2
	if slices.Contains(liveBorders, c.State) {
		bc = lk.Color()
	}
	if cursor {
		border, bc = lipgloss.ThickBorder(), theme.Select
	}
	box := lipgloss.NewStyle().Border(border).BorderForeground(lipgloss.Color(bc)).
		Width(inW).Height(inH).MaxHeight(lay.TileH)
	out := box.Render(strings.Join(lines, "\n"))
	// What runs under its agent, in the bottom border. A unit between
	// turns says it in its line already: its border says it only when
	// the tile shows its screen in place of that line.
	if _, screen := m.screenOf(c); c.State != Background || screen {
		if use := useBorder(c, border, bc, inW); use != "" {
			out = out[:strings.LastIndexByte(out, '\n')+1] + use
		}
	}
	return out + " "
}

// screenOf is the agent's screen that c's tile shows in place of its
// line, when one was read.
func (m *Model) screenOf(c Cell) (string, bool) {
	s, ok := m.tails[c.Agent]
	return s, ok && c.Live && s != ""
}

// tileBody is what a tile shows under its head, n rows of w: the agent's
// screen when one was read, else its latest line wrapped.
func (m *Model) tileBody(c Cell, w, n int) []string {
	if n <= 0 {
		return nil
	}
	if c.Bar != nil { // a campaign of the home view: its bar, then its figures
		brief := c.Brief
		if brief == "" {
			brief = c.Line
		}
		out := []string{progressBar(c.Bar, w)}
		if lipgloss.Width(brief) > w && c.BriefShort != "" {
			brief = c.BriefShort
		}
		if n > 1 {
			out = append(out, clip(brief, w))
		}
		return out
	}
	if s, ok := m.screenOf(c); ok {
		var out []string
		for _, l := range tail(s, n*2) {
			if strings.TrimSpace(l) != "" {
				out = append(out, ansi.Truncate(strings.TrimRight(l, " "), w, "…"))
			}
		}
		return out[max(0, len(out)-n):]
	}
	text := strings.Join(strings.Fields(c.Line), " ")
	if text == "" {
		return nil
	}
	var out []string
	for l := range strings.SplitSeq(ansi.Wrap(text, w, " "), "\n") {
		if len(out) == n {
			out[n-1] = clip(out[n-1]+" …", w)
			break
		}
		out = append(out, l)
	}
	return out
}

// chipGrid is one row per unit group: each unit its glyph and short name.
func (m *Model) chipGrid(lay Layout, cells []Cell) string {
	var b strings.Builder
	for r := range lay.Rows {
		b.WriteString(" ")
		for c := range lay.Cols {
			i := r*lay.Cols + c
			if i >= len(cells) {
				break
			}
			lk := lookOf(cells[i].State)
			st := fg(lk.Color())
			label := fg(cells[i].nameColor(theme.Subtext0))
			if i == m.cursor {
				st = st.Bold(true).Background(lipgloss.Color(theme.Surface1))
				label = label.Bold(true).Underline(true).Background(lipgloss.Color(theme.Surface1)).Foreground(lipgloss.Color(theme.Text))
			}
			gap := " "
			if cells[i].Local {
				gap = LocalMark // no room for a column: the mark takes the gap
			}
			room := ChipW - 3
			if cells[i].Alert { // the mark takes a column of the name: a blank always parts two chips
				room--
			}
			short := ShortID(cells[i].ID, room)
			if cells[i].Site != nil && cells[i].Site.Name != "" { // a name says more from its start
				short = string([]rune(cells[i].Site.Name)[:min(len([]rune(cells[i].Site.Name)), room)])
			}
			chip := st.Render(lk.Glyph) + label.Render(gap+short)
			if cells[i].Alert {
				chip += fg(looks[Failed].Color()).Render(looks[Failed].Glyph)
			}
			b.WriteString(chip + strings.Repeat(" ", max(1, ChipW-lipgloss.Width(chip))))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// ShortID is a unit's name in n columns: its number when it ends in one
// (method-042 → 042), else its start.
func ShortID(id string, n int) string {
	if i := strings.LastIndexAny(id, "-_."); i >= 0 && i < len(id)-1 && strings.Trim(id[i+1:], "0123456789") == "" {
		id = id[i+1:]
	}
	if r := []rune(id); len(r) > n {
		return string(r[:n])
	}
	return id
}
