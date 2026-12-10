package gridview

// A group of the Failed list: one line for the units that
// failed for one cause. 1–6, ⏎ on it once a click selected it, or a second
// click shows its units through the filter, its own note saying
// the cause; the same again, or esc, shows all. A single unit's line opens
// the unit, as it always has.

import (
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// groupKey is the filter key of a group's line; "" for a single unit's.
func groupKey(it Item) string {
	if len(it.Units) < 2 {
		return ""
	}
	return causeKey(it)
}

// alertKey is the filter key of an alerts line: a group's, or a single
// unit's line while the map is filtered to its cause, which is a group that
// shrank to one unit: it is drawn selected and its number toggles the
// filter as a group's does. "" for a line that only opens its unit.
func (m *Model) alertKey(it Item) string {
	if key := groupKey(it); key != "" {
		return key
	}
	if key := causeKey(it); m.filterIDs != nil && key == m.filterKey {
		return key
	}
	return ""
}

// causeKey is a Failed line's cause, a group's or a unit's alone.
func causeKey(it Item) string {
	if it.Group != "" {
		return "group\x00" + it.Group
	}
	return "group\x00" + it.Text
}

// openAlert opens a line of the alerts list: a group filters the map to
// its units, a unit opens.
func (m *Model) openAlert(it Item) tea.Cmd {
	key := m.alertKey(it)
	if key == "" {
		return m.openItem(it.Unit)
	}
	m.picked, m.inList = "", false
	m.lo, m.hi, m.zoomFiltered = 0, 0, false // a group counts the whole campaign
	if key == m.filterKey {
		m.clearFilter()
		return nil
	}
	// Its units in whatever state they are in now.
	m.filter, m.filterKey, m.filterWord, m.filterMatch, m.filterIDs = slices.Clone(Order), key, it.Text, "", unitSet(it.Units)
	m.filterFirst = it.Unit
	m.cursor = 0
	m.clamp()
	return nil
}

func unitSet(units []string) map[string]bool {
	set := make(map[string]bool, len(units))
	for _, u := range units {
		set[u] = true
	}
	return set
}

// alertSelected is whether an alerts line is drawn selected: a click
// picked it, or it is the group the map is filtered to.
func (m *Model) alertSelected(it Item) bool {
	key := m.alertKey(it)
	return m.picked == pickID("n", it) || key != "" && m.filterKey == key
}

// pickedAlert is the alerts line a click selected, for ⏎.
func (m *Model) pickedAlert() (Item, bool) {
	if !strings.HasPrefix(m.picked, "n\x00") {
		return Item{}, false
	}
	for _, it := range m.snap.Alerts {
		if pickID("n", it) == m.picked {
			return it, true
		}
	}
	return Item{}, false
}

// keepGroup follows a group's filter across a refresh: units that failed
// for its cause since join it, and its note says the cause's words now. A
// cause no longer listed (a resume took units out of it) gives way to the
// line that holds the group's first unit; with none, the units stay.
func (m *Model) keepGroup() {
	if m.filterIDs == nil || m.bandFiltered() {
		return
	}
	i := slices.IndexFunc(m.snap.Alerts, func(it Item) bool { return causeKey(it) == m.filterKey })
	if i < 0 {
		i = slices.IndexFunc(m.snap.Alerts, func(it Item) bool { return it.Unit == m.filterFirst || slices.Contains(it.Units, m.filterFirst) })
	}
	if i < 0 {
		return
	}
	it := m.snap.Alerts[i]
	m.filterIDs, m.filterKey = unitSet(append([]string{it.Unit}, it.Units...)), causeKey(it)
	if len(it.Units) > 1 {
		m.filterWord = it.Text
	}
}

// alertUnits is how many units the alerts list stands for: its title
// counts units, not lines.
func (m *Model) alertUnits() int {
	n := 0
	for _, it := range m.snap.Alerts {
		n += max(1, len(it.Units))
	}
	return n
}
