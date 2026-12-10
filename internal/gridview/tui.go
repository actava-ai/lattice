package gridview

import (
	"context"
	"fmt"
	"slices"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// Model is the view's Bubble Tea model.
type Model struct {
	src    Source
	ctx    context.Context
	snap   Snapshot
	err    error
	w, h   int
	cursor int
	lo, hi int // the zoom: cells lo..hi of the snapshot; hi 0 is all
	// The filter (filter.go): the states shown, empty for all, and the
	// card or legend item that asked for it, and its word.
	filter                []string
	filterKey, filterWord string
	filterMatch           string // a legend item's word, which a cell must show too
	zoomFiltered          bool   // the zoom was entered under the filter
	detail                *Detail
	detailFor             string
	note                  string
	loading               bool
	tails                 map[string]string // running agents' screens, for big tiles
	tailing               bool
	// A drilled view (Drill): the root it came from, its cell there, what
	// releases its source, and the last cell the root followed.
	parent   *Model
	cell     string
	done     func()
	followed string
	// The findings list (browse.go): inList when the keys move in it,
	// listSel its selected item, flagged and query its filters, typing
	// while / takes the query.
	inList, flagged, typing bool
	// dismissing while x asks for a reason (dismiss.go); restoring when it
	// is for putting a dismissed finding back.
	dismissing, restoring bool
	reason                string
	dismissID             string // the finding x was pressed on, whatever the list does meanwhile
	// askingRetry while t asks for a note for the next attempt of what it
	// runs again (retry.go); the note is typed into reason.
	askingRetry bool
	retry       retryPick
	listSel     int
	query       string
	// expanded is the unit whose findings ⏎ opened under its line
	// (perunit.go).
	expanded string
	// filterIDs, while a group of the Failed list filters the map, are its
	// units (groups.go).
	filterIDs   map[string]bool
	filterFirst string // the group's first unit, should its cause change
	// reader is the report open full screen (reader.go).
	reader *reader
	// acctOpen while the accounts page is open, from its line acctTop
	// (accounts_page.go); acctReading are the accounts r is reading the
	// quota of (accounts_read.go).
	acctOpen    bool
	acctTop     int
	acctReading map[string]bool
	// The unit view (unit.go): the first line on screen, and whether it
	// follows the end of a running agent's step log.
	unitTop    int
	unitFollow bool
	// The findings view (findings.go): the first line of the selected
	// finding's text, the finding it is for, and the evidence files read.
	findTop  int
	findFor  string
	evidence map[string]evidence
	// The mouse (mouse.go): where the last frame drew each thing, the list
	// item a click selected (a second click opens it), and the first
	// finding the list under the grid shows.
	zones   []zone
	picked  string
	listTop int
	// alertAt is the alerts the last frame drew, as indexes of the
	// snapshot's Alerts in the order drawn: the keys 1–6 follow it.
	alertAt []int
	// onQuit is Options.OnQuit, on the root view (quit reads it there).
	onQuit func(context.Context) error
	// now is the clock the view reads (clock): nil is the wall clock. A
	// frame of a snapshot just taken (Frame) and the tests pin it, so what
	// is drawn never depends on when or where it runs.
	now func() time.Time
	// moved says the cursor has moved or a unit was clicked: the focus
	// line shows from then on (legend.go).
	moved bool
	// keysOpen while the Keys page is open, from its line keysTop
	// (keys.go).
	keysOpen bool
	keysTop  int
	// flashed is the note a key that does nothing here put up, and flashAt
	// when: the tick takes it away (changes.go).
	flashed string
	flashAt time.Time
	// siteTyping while / on the home takes a search, siteQuery what it
	// narrows the map to (home_keys.go).
	siteTyping bool
	siteQuery  string
	// hopKey is the last of [ and ] pressed on a map of bands, hopList the
	// units it goes through and hopAt the one it went to (bands_keys.go).
	hopKey  string
	hopList []string
	hopAt   int
}

// clock is the time now, by the view's clock.
func (m *Model) clock() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

// Options are how Run shows the view.
type Options struct {
	// OnQuit, when set, is what q and ctrl+c do instead of ending the view:
	// the view is part of something bigger (a grid) that asks how
	// to leave. An error it returns is shown in the help line.
	OnQuit func(context.Context) error
}

// New is a view over src.
func New(ctx context.Context, src Source) *Model { return &Model{src: src, ctx: ctx} }

// Run shows the view in this terminal until the user quits.
func Run(ctx context.Context, src Source, opts Options) error {
	m := New(ctx, src)
	m.onQuit = opts.OnQuit
	final, err := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion(), tea.WithContext(ctx)).Run()
	Close(final)
	if err != nil {
		return fmt.Errorf("view: %w", err)
	}
	return nil
}

// snapMsg and tickMsg name the view that asked: after esc or a follow
// another view is on screen, and one in flight for the old view is dropped.
type snapMsg struct {
	s    Snapshot
	err  error
	from *Model
}
type detailMsg struct {
	cell string
	d    Detail
	err  error
}
type peekMsg struct {
	screen string
	err    error
}
type tickMsg struct{ from *Model }

func (m *Model) fetch() tea.Cmd {
	m.loading = true
	return func() tea.Msg {
		s, err := m.src.Snapshot(m.ctx)
		return snapMsg{s, err, m}
	}
}

func (m *Model) tick() tea.Cmd {
	return tea.Tick(m.src.Every(), func(time.Time) tea.Msg { return tickMsg{m} })
}

// Init loads the first snapshot.
func (m *Model) Init() tea.Cmd { return tea.Batch(m.fetch(), m.tick()) }

// Update handles one message.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	if next != tea.Model(m) {
		return next, cmd
	}
	if ev := m.loadEvidence(); ev != nil {
		return m, tea.Batch(cmd, ev)
	}
	return m, cmd
}

func (m *Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case snapMsg:
		if msg.from != nil && msg.from != m {
			return m, nil
		}
		m.loading = false
		m.err = msg.err
		if msg.err == nil {
			anchor := m.listAnchor()
			m.snap, m.alertAt = msg.s, nil
			m.keepExpanded()
			m.keepList(anchor)
			m.keepGroup()
			m.forgetRemoteEvidence()
			m.clamp()
			return m, tea.Batch(m.fetchTails(), m.refreshDetail(), m.follow())
		}
	case drillMsg:
		return m.opened(msg)
	case tailsMsg:
		m.tails, m.tailing = msg, false
	case tickMsg:
		if msg.from != nil && msg.from != m {
			return m, nil // the old view's clock: this view runs its own
		}
		m.unflash()
		if m.loading {
			return m, m.tick()
		}
		return m, tea.Batch(m.fetch(), m.tick())
	case detailMsg:
		if msg.cell == m.detailFor && m.detail != nil {
			d := msg.d
			if msg.err != nil {
				d.Lines = append(d.Lines, "could not load: "+msg.err.Error())
			}
			if d.Screen == "" {
				d.Screen, d.PeekAt = m.detail.Screen, m.detail.PeekAt // a refresh keeps a peek
			}
			m.detail = &d
		}
	case peekMsg:
		if m.detail != nil {
			m.unitFollow = true // the screen is at the end
			m.detail.Screen, m.detail.PeekAt = msg.screen, m.clock()
			if msg.err != nil {
				m.detail.Screen = "peek failed: " + msg.err.Error()
			}
		}
	case readerMsg:
		m.readerOpened(msg)
	case changesMsg:
		m.changesOpened(msg)
	case dismissedMsg:
		m.dismissed(msg)
	case retriedMsg:
		return m, m.retried(msg)
	case quotaReadMsg:
		return m, m.quotaRead(msg)
	case historyMsg:
		m.historyOpened(msg)
	case evidenceMsg:
		m.evidenceDone(msg)
	case tea.MouseMsg:
		return m.mouse(msg)
	case attachDone:
		m.note = ""
		if msg.err != nil {
			m.note = "attach: " + msg.err.Error()
		}
		return m, m.fetch()
	case quitDone:
		if msg.err != nil {
			m.note = "leave: " + msg.err.Error()
		}
	case tea.KeyMsg:
		return m.key(msg.String())
	}
	return m, nil
}

type attachDone struct{ err error }

// quitDone is what OnQuit returned.
type quitDone struct{ err error }

// quit is what q and ctrl+c do, decided here only: ask OnQuit when the
// view has one, else end the view.
func (m *Model) quit() tea.Cmd {
	on, ctx := m.root().onQuit, m.ctx
	if on == nil {
		return tea.Quit
	}
	return func() tea.Msg { return quitDone{on(ctx)} }
}

// quitHelp is the help bar's q: in something bigger it leaves that (a
// click on it asks, as q does); on its own it quits.
func (m *Model) quitHelp() hk {
	if m.root().onQuit != nil {
		return hk{key: "q", text: "q leave grid", keep: true}
	}
	return hk{text: "q quit", keep: true}
}

func (m *Model) back() {
	switch {
	case m.detail != nil:
		m.detail, m.detailFor = nil, ""
	case m.hi > m.lo:
		lo := m.lo
		m.lo, m.hi, m.zoomFiltered = 0, 0, false
		m.cursor = m.bucketOf(lo)
		m.clamp()
	}
}

// bucketOf is the cell of the whole grid (shown units only) that the
// snapshot's cell lo is in, as the zoomed-out grid lays it out.
func (m *Model) bucketOf(lo int) int {
	before := 0
	for _, c := range m.snap.Cells[:min(lo, len(m.snap.Cells))] {
		if m.shown(c) {
			before++
		}
	}
	return m.slotOf(before)
}

// open zooms into a bucket, or opens a single unit.
func (m *Model) open() tea.Cmd {
	if m.detail != nil {
		return nil
	}
	cells := m.visible()
	if m.layout().Per > 1 {
		at := m.visibleAt() // the bucket's first and last unit shown
		first, to, ok := m.slotSpan(m.cursor)
		if !ok {
			return nil
		}
		if to-first > 1 {
			m.lo, m.hi, m.cursor, m.zoomFiltered = at[first], at[to-1]+1, 0, len(m.filter) > 0
			return nil
		}
		return m.openUnit(cells[first].ID)
	}
	if m.snap.Home != nil { // its sections count the cursor their own way
		if c, _, ok := m.homeCellAt(m.homePlan(), m.cursor); ok {
			return m.drill(c.ID)
		}
		return nil
	}
	if m.cursor < len(cells) {
		return m.openUnit(cells[m.cursor].ID)
	}
	return nil
}

// openUnit opens a unit of the map: its view, or a home's campaign.
func (m *Model) openUnit(id string) tea.Cmd {
	if _, ok := m.src.(Drill); ok {
		return m.drill(id)
	}
	return m.openCell(id)
}

func (m *Model) openCell(id string) tea.Cmd {
	m.detailFor, m.picked = id, ""
	m.detail = &Detail{Lines: []string{"loading…"}}
	m.unitTop, m.unitFollow = 0, true
	return func() tea.Msg {
		d, err := m.src.Detail(m.ctx, id)
		return detailMsg{id, d, err}
	}
}

// refreshDetail reloads the open unit, so its state follows the grid's.
func (m *Model) refreshDetail() tea.Cmd {
	if m.detail == nil || m.detailFor == "" {
		return nil
	}
	id := m.detailFor
	return func() tea.Msg {
		d, err := m.src.Detail(m.ctx, id)
		return detailMsg{id, d, err}
	}
}

func (m *Model) peek() tea.Cmd {
	if m.detail == nil || !m.detail.Live {
		return nil
	}
	agent := m.detail.Agent
	return func() tea.Msg {
		s, err := m.src.Peek(m.ctx, agent)
		return peekMsg{s, err}
	}
}

func (m *Model) attach() tea.Cmd {
	if m.detail == nil || !m.detail.Live {
		return nil
	}
	m.note = "attached to " + m.detail.Agent
	return tea.ExecProcess(m.src.Attach(m.detail.Agent), func(err error) tea.Msg { return attachDone{err} })
}

// nextAlert moves the cursor to the next failed (✖), flagged (★),
// waiting (●) or stalled (⧗) cell after it, wrapping round.
func (m *Model) nextAlert() {
	if m.snap.Home != nil {
		m.homeNext()
		return
	}
	cells := m.slotCells() // laid out once: a slot each is the layout a slot at 5000 units
	n := len(cells)
	for step := 1; step <= n; step++ {
		i := (m.cursor + step) % n
		if cells[i].urgent() {
			m.cursor = i
			return
		}
	}
}

func (m *Model) clamp() {
	if m.hi > len(m.snap.Cells) {
		m.lo, m.hi = 0, 0
	}
	m.cursor = max(0, min(m.cursor, m.layout().Cells-1))
}

// Frame renders one snapshot of src at w×h, for a terminal that cannot
// run the interactive view, a test, or an admiral; with open, that cell's
// detail is open in it.
func Frame(ctx context.Context, src Source, w, h int, open string) (string, error) {
	s, err := src.Snapshot(ctx)
	if err != nil {
		return "", err
	}
	m := New(ctx, src)
	m.w, m.h, m.snap = w, h, s
	if !s.Taken.IsZero() { // the snapshot is as fresh as a frame of it gets: it says no age
		m.now = func() time.Time { return s.Taken }
	}
	m.clamp()
	if open != "" {
		d, err := src.Detail(ctx, open)
		if err != nil {
			return "", err
		}
		m.detail, m.detailFor, m.unitFollow = &d, open, true
	}
	return m.View(), nil
}

// anyUrgent says a ✖, ★, ● or ⧗ cell is on the map, so n has somewhere to go.
func (m *Model) anyUrgent() bool {
	return slices.ContainsFunc(m.visible(), Cell.urgent)
}

// nextHelp is n's help item: the glyphs it stops at, ⧗ only while a
// stalled unit is on the map, since few campaigns have one.
func (m *Model) nextHelp() string {
	if slices.ContainsFunc(m.visible(), func(c Cell) bool { return c.State == Stalled }) {
		return "n next ✖ ★ ● ⧗"
	}
	return "n next ✖ ★ ●"
}
