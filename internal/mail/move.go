package mail

import (
	"encoding/json"
	"fmt"
	"slices"
)

// MoveReports takes the unread reports in the admiral box from whose sender
// satisfies who, and files them in the admiral box to under fresh ids, so
// the receiver's read mark cannot hide them (give, and an
// admiral closing). who nil moves every unread report. It returns the
// copies as filed.
func (s *Store) MoveReports(from, to string, who func(sender string) bool) ([]Msg, error) {
	return s.MoveReportsTo(from, []string{to}, who)
}

// MoveReportsTo is MoveReports to several admiral boxes at once: each box
// gets its own copy of every report, and the reports leave from once, in
// one locked update, so two processes never hand them out twice (the
// main admiral's reports go to every live grid). Boxes repeated in to,
// or that are from itself, are skipped. It returns the copies, report by
// report and box by box.
func (s *Store) MoveReportsTo(from string, to []string, who func(sender string) bool) ([]Msg, error) {
	if !IsAdmiralBox(from) {
		return nil, fmt.Errorf("reports move between admirals only")
	}
	var boxes []string
	for _, b := range to {
		if !IsAdmiralBox(b) {
			return nil, fmt.Errorf("reports move between admirals only")
		}
		if s.agentDir(b) != s.agentDir(from) && !slices.ContainsFunc(boxes, func(x string) bool { return s.agentDir(x) == s.agentDir(b) }) {
			boxes = append(boxes, b)
		}
	}
	if len(boxes) == 0 {
		return nil, nil
	}
	var moved []Msg
	err := s.update(func(st *state) error {
		all := s.read(from)
		ms, v := s.readView(from, true)
		pick := map[string]bool{}
		for _, m := range v.unread(ms) {
			if who == nil || who(m.From) {
				pick[m.ID+"\x00"+m.From] = true
			}
		}
		if len(pick) == 0 {
			return nil
		}
		var keep []byte
		for _, m := range all {
			if pick[m.ID+"\x00"+m.From] && m.Kind == KindReport {
				for _, b := range boxes {
					id := st.nextID()
					if err := st.deliver(b, id, m.From, b, KindReport, m.Text); err != nil {
						return err
					}
					c := m
					c.ID, c.To = id, b
					moved = append(moved, c)
				}
				continue
			}
			b, _ := json.Marshal(m)
			keep = append(keep, append(b, '\n')...)
		}
		return writeAtomic(s.inboxPath(from), keep)
	})
	return moved, err
}

// CopyLatestReport files a fresh, unread copy of sender's newest report in
// the admiral box from into the admiral box to, read or not, and leaves the
// original (a handover whose reports the giver already read still
// tells the receiver where the agent is). ok is false when sender has no
// report in from.
func (s *Store) CopyLatestReport(from, to, sender string) (m Msg, ok bool, err error) {
	if !IsAdmiralBox(from) || !IsAdmiralBox(to) {
		return Msg{}, false, fmt.Errorf("reports move between admirals only")
	}
	err = s.update(func(st *state) error {
		all := s.read(from)
		for _, x := range slices.Backward(all) {
			if x.Kind != KindReport || x.From != sender {
				continue
			}
			m = x
			m.ID, m.To = st.nextID(), to
			ok = true
			return st.deliver(to, m.ID, m.From, to, KindReport, m.Text)
		}
		return nil
	})
	return m, ok, err
}
