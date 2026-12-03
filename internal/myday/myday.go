// Package myday builds the My day view: today's due and overdue work, the
// replies owed, today's meetings with the free gaps between them, and the
// counts for the header line and the morning brief. It is pure: the app
// passes in the open items, the meetings and the clock.
package myday

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"awesome-reminder/internal/core"
	"awesome-reminder/internal/model"
	"awesome-reminder/internal/settings"
)

// minGap is the shortest free stretch worth showing.
const minGap = 30 * time.Minute

// Gap is a free stretch of the working day between meetings.
type Gap struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// Counts are the header line's numbers.
type Counts struct {
	Meetings int `json:"meetings"` // timed meetings today (all-day ones are not counted)
	Due      int `json:"due"`      // tasks due today or overdue
	Waiting  int `json:"waiting"`  // replies owed without a due time today
	Promises int `json:"promises"` // replies with a due time by tonight
	Awaiting int `json:"awaiting"` // replies awaited with a chase time by tonight
}

// Day is the My day view. Slices are never nil.
type Day struct {
	Date    string `json:"date"`    // "2026-11-29", local
	WorkDay bool   `json:"workDay"` // today is a working day
	// Due holds open tasks and replies whose effective time is before the
	// end of today (overdue first), in time order.
	Due []model.Item `json:"due"`
	// Waiting holds the open replies not in Due, by person like the list.
	Waiting []core.PersonGroup `json:"waiting"`
	// Awaiting holds the open replies awaited from clients, by person like
	// the list's Waiting on them; never in Due or Waiting.
	Awaiting []core.PersonGroup `json:"awaiting"`
	Meetings []Meeting          `json:"meetings"` // today's, by start
	Calendar CalendarState      `json:"calendar"`
	// Gaps are free stretches of at least 30 minutes in the working day
	// (default time to end of day); none without meetings.
	Gaps   []Gap  `json:"gaps"`
	Counts Counts `json:"counts"`
	// DayStart and DayEnd bound the timeline: whole hours covering the
	// working day and from an hour before the first timed meeting to an hour
	// after the last, within today; 09:00 to 18:00 without meetings.
	DayStart time.Time `json:"dayStart"`
	DayEnd   time.Time `json:"dayEnd"`
}

// Input is what Build needs.
type Input struct {
	Open     []model.Item // the open items
	Calendar Calendar
	Settings settings.Settings
	Now      time.Time
	Loc      *time.Location // nil = time.Local
}

// Build computes the day.
func Build(in Input) Day {
	loc := in.Loc
	if loc == nil {
		loc = time.Local
	}
	now := in.Now.In(loc)
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	tomorrow := midnight.AddDate(0, 0, 1)

	d := Day{
		Date:     midnight.Format(time.DateOnly),
		WorkDay:  in.Settings.IsWorkDay(now.Weekday()),
		Due:      []model.Item{},
		Waiting:  []core.PersonGroup{},
		Awaiting: []core.PersonGroup{},
		Meetings: []Meeting{},
		Calendar: in.Calendar.State,
		Gaps:     []Gap{},
	}
	if d.Calendar == "" {
		d.Calendar = CalendarNotConnected
	}

	var replies, awaiting []model.Item
	for _, it := range in.Open {
		if it.Status != model.StatusOpen {
			continue
		}
		if it.MailKind == model.MailKindAwaiting {
			if it.ReplyOutcome == "" {
				awaiting = append(awaiting, it)
				if it.DueAt != nil && core.EffectiveTime(it, in.Now).Before(tomorrow) {
					d.Counts.Awaiting++
				}
			}
			continue
		}
		owed := it.Reply && it.ReplyOutcome == ""
		if it.Reply && !owed {
			continue
		}
		if it.DueAt != nil && core.EffectiveTime(it, in.Now).Before(tomorrow) {
			d.Due = append(d.Due, it)
			if owed {
				d.Counts.Promises++
			} else {
				d.Counts.Due++
			}
			continue
		}
		if owed {
			replies = append(replies, it)
		}
	}
	sort.SliceStable(d.Due, func(i, j int) bool {
		return core.EffectiveTime(d.Due[i], in.Now).Before(core.EffectiveTime(d.Due[j], in.Now))
	})
	d.Waiting = core.GroupReplies(replies)
	d.Counts.Waiting = len(replies)
	d.Awaiting = core.GroupAwaiting(awaiting)

	var timed []Meeting
	for _, m := range in.Calendar.Meetings {
		if !m.End.After(midnight) || !m.Start.Before(tomorrow) {
			continue // not today
		}
		d.Meetings = append(d.Meetings, m)
		if !m.AllDay {
			timed = append(timed, m)
		}
	}
	sort.SliceStable(d.Meetings, func(i, j int) bool { return d.Meetings[i].Start.Before(d.Meetings[j].Start) })
	sort.SliceStable(timed, func(i, j int) bool { return timed[i].Start.Before(timed[j].Start) })
	d.Counts.Meetings = len(timed)

	workStart := clockOn(midnight, in.Settings.DefaultTime, 9, 0)
	workEnd := clockOn(midnight, in.Settings.EndOfDay, 17, 30)
	d.DayStart, d.DayEnd = bounds(timed, workStart, workEnd, midnight, tomorrow)
	if len(timed) > 0 {
		d.Gaps = gaps(timed, workStart, workEnd)
	}
	return d
}

// bounds is the timeline's span (see Day.DayStart). timed is sorted by start.
func bounds(timed []Meeting, workStart, workEnd, midnight, tomorrow time.Time) (time.Time, time.Time) {
	if len(timed) == 0 {
		return clockOn(midnight, "", 9, 0), clockOn(midnight, "", 18, 0)
	}
	// Rounded in the user's zone, whatever zone the source's times carry
	// (a half-hour offset would otherwise put the hours at :30).
	loc := midnight.Location()
	first := timed[0].Start.In(loc).Add(-time.Hour)
	if workStart.Before(first) {
		first = workStart
	}
	last := workEnd
	for _, m := range timed {
		if e := m.End.In(loc).Add(time.Hour); e.After(last) {
			last = e
		}
	}
	start := floorHour(first)
	end := ceilHour(last)
	if start.Before(midnight) {
		start = midnight
	}
	if end.After(tomorrow) {
		end = tomorrow
	}
	return start, end
}

// floorHour and ceilHour round to whole hours of t's own zone.
func floorHour(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, t.Location())
}

func ceilHour(t time.Time) time.Time {
	f := floorHour(t)
	if f.Equal(t) {
		return t
	}
	return f.Add(time.Hour)
}

// gaps lists the free stretches of at least minGap in [start, end) that no
// meeting covers. timed is sorted by start.
func gaps(timed []Meeting, start, end time.Time) []Gap {
	out := []Gap{}
	if !end.After(start) {
		return out
	}
	cursor := start
	add := func(to time.Time) {
		if to.After(end) {
			to = end
		}
		if to.Sub(cursor) >= minGap {
			out = append(out, Gap{Start: cursor, End: to})
		}
	}
	for _, m := range timed {
		if !m.Start.Before(end) {
			break
		}
		if m.Start.After(cursor) {
			add(m.Start)
		}
		if m.End.After(cursor) {
			cursor = m.End
		}
		if !cursor.Before(end) {
			return out
		}
	}
	add(end)
	return out
}

// clockOn is the wall-clock time clock ("HH:MM"; unparsable = hh:mm) on
// midnight's date.
func clockOn(midnight time.Time, clock string, hh, mm int) time.Time {
	if t, err := time.Parse("15:04", clock); err == nil {
		hh, mm = t.Hour(), t.Minute()
	}
	return time.Date(midnight.Year(), midnight.Month(), midnight.Day(), hh, mm, 0, 0, midnight.Location())
}

// BriefText is the morning brief's body, "Your day: 4 meetings, 3 due, 2
// waiting, 1 promise", leaving out the zero counts; "" when all are zero.
func BriefText(c Counts) string {
	var parts []string
	if c.Meetings > 0 {
		parts = append(parts, plural(c.Meetings, "meeting", "meetings"))
	}
	if c.Due > 0 {
		parts = append(parts, fmt.Sprintf("%d due", c.Due))
	}
	if c.Waiting > 0 {
		parts = append(parts, fmt.Sprintf("%d waiting", c.Waiting))
	}
	if c.Promises > 0 {
		parts = append(parts, plural(c.Promises, "promise", "promises"))
	}
	if len(parts) == 0 {
		return ""
	}
	return "Your day: " + strings.Join(parts, ", ")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
