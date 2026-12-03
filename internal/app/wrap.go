package app

import (
	"fmt"
	"log"
	"strings"
	"time"

	"awesome-reminder/internal/core"
	"awesome-reminder/internal/myday"
)

// wrapCard fills the end-of-day wrap card: what the wrap says (the leftover
// tasks and who is waiting on a reply) and the line about the next working
// day. The card is stale, and not shown, when the wrap has nothing to say.
// Meeting subjects and task text are never logged.
func (s *Service) wrapCard(c AlertCard) (AlertCard, bool) {
	if s.d.Core == nil {
		return c, false
	}
	now := s.d.Core.Now().In(s.d.Core.Loc())
	w, err := s.d.Core.WrapUp(now)
	if err != nil {
		log.Printf("alert %s: wrap: %v", c.Key, err)
		// Still tell who is waiting, as the sweep always did.
		c.Wrap = &core.Wrap{Left: []core.WrapLine{}, People: c.People}
		return c, len(c.People) == 0
	}
	if len(w.Left) == 0 && len(w.People) == 0 {
		return c, true
	}
	var cal myday.Calendar
	if !w.NextDay.IsZero() {
		cal = s.meetings(w.NextDay, w.NextDay.AddDate(0, 0, 1))
	}
	w.Tomorrow = wrapTomorrow(w, now, cal)
	if w.People == nil {
		w.People = []string{}
	}
	c.Wrap = &w
	return c, false
}

// wrapTomorrow is the wrap's line about the next working day: when its first
// timed meeting starts, else how many tasks are due, else "". The day is
// "Tomorrow", or its weekday when it is further off (Monday after a Friday).
// With no calendar (off or unreadable) only the count shows.
func wrapTomorrow(w core.Wrap, now time.Time, cal myday.Calendar) string {
	if w.NextDay.IsZero() {
		return ""
	}
	loc := now.Location()
	day := w.NextDay.In(loc)
	label := day.Weekday().String()
	n := now.In(loc)
	if t := time.Date(n.Year(), n.Month(), n.Day()+1, 0, 0, 0, 0, loc); day.Year() == t.Year() && day.Month() == t.Month() && day.Day() == t.Day() {
		label = "Tomorrow"
	}
	var first *myday.Meeting
	for i, m := range cal.Meetings {
		if m.AllDay {
			continue
		}
		if first == nil || m.Start.Before(first.Start) {
			first = &cal.Meetings[i]
		}
	}
	if first != nil {
		line := fmt.Sprintf("%s starts %s", label, first.Start.In(loc).Format("15:04"))
		if subj := strings.TrimSpace(first.Subject); subj != "" {
			line += " with " + subj
		}
		return line
	}
	switch {
	case w.NextDue == 1:
		return label + ": 1 task due"
	case w.NextDue > 1:
		return fmt.Sprintf("%s: %d tasks due", label, w.NextDue)
	}
	return ""
}
