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

// Slot is the fixed length of a planned task's block.
const Slot = 30 * time.Minute

// maxSuggest caps the suggestions offered for a gap.
const maxSuggest = 5

// Gap is a free stretch of the working day between meetings and planned
// tasks. Past gaps are over (or too short to plan into) and are drawn dim.
type Gap struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	Past  bool      `json:"past"`
	// Fits lists the IDs of the suggested tasks, the same for every gap;
	// never nil.
	Fits []string `json:"fits"`
}

// PlannedTask is an open (or done today) task holding a 30-minute block.
type PlannedTask struct {
	Item  model.Item `json:"item"`
	Start time.Time  `json:"start"`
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
	// Gaps are free stretches of at least 30 minutes in the working hours,
	// minus meetings and planned blocks. A quiet working day has gaps too.
	// They start at now rounded up to 15 minutes; ones already past are
	// flagged Past. None on a non-working day without meetings.
	Gaps   []Gap  `json:"gaps"`
	Counts Counts `json:"counts"`
	// DayStart and DayEnd bound the timeline: whole hours covering the
	// working day and from an hour before the first timed meeting to an hour
	// after the last, within today; the working hours rounded out to whole
	// hours (09:00 to 18:00 by default) without meetings.
	DayStart time.Time `json:"dayStart"`
	DayEnd   time.Time `json:"dayEnd"`
	// Planned are the tasks holding a block today (plan time inside the
	// working hours), by start; tasks done today are included, struck
	// through, and do not block time.
	Planned []PlannedTask `json:"planned"`
	// Plannable holds every open plannable task: the suggestions first in
	// order, then the rest oldest first.
	Plannable []model.Item `json:"plannable"`
}

// Input is what Build needs.
type Input struct {
	Open     []model.Item // the open items
	Calendar Calendar
	Settings settings.Settings
	Now      time.Time
	Loc      *time.Location // nil = time.Local
	Done     []model.Item   // items done today (drawn as planned blocks); may be nil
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
		Date:      midnight.Format(time.DateOnly),
		WorkDay:   in.Settings.IsWorkDay(now.Weekday()),
		Due:       []model.Item{},
		Waiting:   []core.PersonGroup{},
		Awaiting:  []core.PersonGroup{},
		Meetings:  []Meeting{},
		Calendar:  in.Calendar.State,
		Gaps:      []Gap{},
		Planned:   []PlannedTask{},
		Plannable: []model.Item{},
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

	var open []model.Item
	for _, it := range in.Open {
		if Plannable(it) {
			open = append(open, it)
			if pt, ok := PlanTime(it, midnight, tomorrow); ok && inHours(pt, workStart, workEnd) {
				d.Planned = append(d.Planned, PlannedTask{Item: it, Start: pt})
			}
		}
	}
	busy := make([]span, 0, len(timed)+len(d.Planned))
	for _, m := range timed {
		busy = append(busy, span{m.Start, m.End})
	}
	for _, p := range d.Planned {
		busy = append(busy, span{p.Start, p.Start.Add(Slot)})
	}
	for _, it := range in.Done {
		if it.Status != model.StatusDone || it.Kind == model.KindNote || it.Reply || it.MailKind != "" || it.DueAt == nil {
			continue
		}
		if due := it.DueAt.In(loc); inHours(due, workStart, workEnd) && !due.Before(midnight) && due.Before(tomorrow) {
			d.Planned = append(d.Planned, PlannedTask{Item: it, Start: due})
		}
	}
	sort.SliceStable(d.Planned, func(i, j int) bool { return d.Planned[i].Start.Before(d.Planned[j].Start) })
	sort.SliceStable(busy, func(i, j int) bool { return busy[i].start.Before(busy[j].start) })

	suggested := Suggest(open, now, workStart, workEnd)
	fits := make([]string, 0, len(suggested))
	inSuggested := map[string]bool{}
	for _, it := range suggested {
		fits = append(fits, it.ID)
		inSuggested[it.ID] = true
		d.Plannable = append(d.Plannable, it)
	}
	var rest []model.Item
	for _, it := range open {
		if !inSuggested[it.ID] {
			rest = append(rest, it)
		}
	}
	sort.SliceStable(rest, func(i, j int) bool { return rest[i].CreatedAt.Before(rest[j].CreatedAt) })
	d.Plannable = append(d.Plannable, rest...)

	if d.WorkDay || len(timed) > 0 {
		for _, g := range gaps(busy, workStart, workEnd, RoundUp15(now)) {
			g.Fits = append([]string{}, fits...)
			d.Gaps = append(d.Gaps, g)
		}
	}
	return d
}

type span struct{ start, end time.Time }

func inHours(t, workStart, workEnd time.Time) bool {
	return !t.Before(workStart) && t.Before(workEnd)
}

// Plannable reports whether it can hold a planned block: open, not a note,
// not a reply and not a mail item (promise, waiting on them).
func Plannable(it model.Item) bool {
	return it.Status == model.StatusOpen && it.Kind != model.KindNote && !it.Reply && it.MailKind == ""
}

// PlanTime is when it sits on today's plan: its snooze when that falls today,
// else its due time when that falls today. False when neither does, and when
// it is snoozed to a later day (it holds no block today).
func PlanTime(it model.Item, midnight, tomorrow time.Time) (time.Time, bool) {
	today := func(t time.Time) bool { return !t.Before(midnight) && t.Before(tomorrow) }
	if it.SnoozeUntil != nil && today(*it.SnoozeUntil) {
		return it.SnoozeUntil.In(midnight.Location()), true
	}
	if it.SnoozeUntil != nil && !it.SnoozeUntil.Before(tomorrow) {
		return time.Time{}, false
	}
	if it.DueAt != nil && today(*it.DueAt) {
		return it.DueAt.In(midnight.Location()), true
	}
	return time.Time{}, false
}

// RoundUp15 rounds t up to the next quarter hour (t itself when it is on one).
func RoundUp15(t time.Time) time.Time {
	f := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute()/15*15, 0, 0, t.Location())
	if f.Equal(t) {
		return t
	}
	return f.Add(15 * time.Minute)
}

func priorityRank(p string) int {
	switch p {
	case model.PriorityHigh:
		return 0
	case model.PriorityMedium:
		return 1
	case model.PriorityLow:
		return 2
	}
	return 3
}

// Suggest picks up to five open plannable tasks worth planning: overdue ones
// (oldest first), then ones due later today that hold no slot (earliest
// first), then undated todos by priority (high to low, oldest first), then
// the other undated todos oldest first. Tasks snoozed ahead are already
// planned and left out.
func Suggest(open []model.Item, now time.Time, workStart, workEnd time.Time) []model.Item {
	loc := now.Location()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	tomorrow := midnight.AddDate(0, 0, 1)
	var overdue, tonight, prio, plain []model.Item
	for _, it := range open {
		if !Plannable(it) {
			continue
		}
		if it.SnoozeUntil != nil && it.SnoozeUntil.After(now) {
			continue
		}
		if it.DueAt == nil {
			if it.Kind != model.KindTodo {
				continue
			}
			if it.Priority != model.PriorityNone {
				prio = append(prio, it)
			} else {
				plain = append(plain, it)
			}
			continue
		}
		eff := core.EffectiveTime(it, now)
		switch {
		case eff.Before(now):
			overdue = append(overdue, it)
		case eff.Before(tomorrow):
			if pt, ok := PlanTime(it, midnight, tomorrow); !ok || !inHours(pt, workStart, workEnd) {
				tonight = append(tonight, it)
			}
		}
	}
	byEff := func(s []model.Item) {
		sort.SliceStable(s, func(i, j int) bool {
			return core.EffectiveTime(s[i], now).Before(core.EffectiveTime(s[j], now))
		})
	}
	byAge := func(s []model.Item) {
		sort.SliceStable(s, func(i, j int) bool { return s[i].CreatedAt.Before(s[j].CreatedAt) })
	}
	byEff(overdue)
	byEff(tonight)
	sort.SliceStable(prio, func(i, j int) bool {
		if ri, rj := priorityRank(prio[i].Priority), priorityRank(prio[j].Priority); ri != rj {
			return ri < rj
		}
		return prio[i].CreatedAt.Before(prio[j].CreatedAt)
	})
	byAge(plain)
	out := []model.Item{}
	for _, group := range [][]model.Item{overdue, tonight, prio, plain} {
		out = append(out, group...)
	}
	if len(out) > maxSuggest {
		out = out[:maxSuggest]
	}
	return out
}

// bounds is the timeline's span (see Day.DayStart). timed is sorted by start.
func bounds(timed []Meeting, workStart, workEnd, midnight, tomorrow time.Time) (time.Time, time.Time) {
	if len(timed) == 0 {
		return floorHour(workStart), ceilHour(workEnd)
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
// busy span (meeting or planned block) covers; busy is sorted by start. A gap
// ending at or before nowR is Past; one straddling nowR starts there, or is
// returned whole and Past when under minGap would be left.
func gaps(busy []span, start, end, nowR time.Time) []Gap {
	out := []Gap{}
	if !end.After(start) {
		return out
	}
	cursor := start
	add := func(to time.Time) {
		if to.After(end) {
			to = end
		}
		if to.Sub(cursor) < minGap {
			return
		}
		g := Gap{Start: cursor, End: to}
		switch {
		case !to.After(nowR):
			g.Past = true
		case cursor.Before(nowR):
			if to.Sub(nowR) >= minGap {
				g.Start = nowR
			} else {
				g.Past = true
			}
		}
		out = append(out, g)
	}
	for _, m := range busy {
		if !m.start.Before(end) {
			break
		}
		if m.start.After(cursor) {
			add(m.start)
		}
		if m.end.After(cursor) {
			cursor = m.end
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
