package mailwatch

import (
	"strconv"
	"strings"
	"time"

	"awesome-reminder/internal/settings"
)

// WorkHours are the working hours the grace period counts: Start to End
// (minutes after midnight) on the working days, in Loc. With End <= Start or
// no working days, grace counts calendar hours.
type WorkHours struct {
	Days       func(time.Weekday) bool
	Start, End int
	Loc        *time.Location
}

// WorkHoursFrom takes the working days from Settings, the start of the day
// from DefaultTime (the time working-day nudges fire) and its end from
// EndOfDay.
func WorkHoursFrom(s settings.Settings, loc *time.Location) WorkHours {
	if loc == nil {
		loc = time.Local
	}
	return WorkHours{Days: s.IsWorkDay, Start: clockMinutes(s.DefaultTime, 9*60), End: clockMinutes(s.EndOfDay, 17*60+30), Loc: loc}
}

func clockMinutes(v string, def int) int {
	h, m, ok := strings.Cut(v, ":")
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if !ok || err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return def
	}
	return hh*60 + mm
}

func (w WorkHours) calendar() bool {
	if w.Days == nil || w.End <= w.Start {
		return true
	}
	for d := time.Sunday; d <= time.Saturday; d++ {
		if w.Days(d) {
			return false
		}
	}
	return true
}

func (w WorkHours) loc() *time.Location {
	if w.Loc == nil {
		return time.Local
	}
	return w.Loc
}

// window returns the working window of the calendar date of t (in Loc), and
// whether that date is a working day.
func (w WorkHours) window(t time.Time) (start, end time.Time, ok bool) {
	d := t.In(w.loc())
	start = time.Date(d.Year(), d.Month(), d.Day(), w.Start/60, w.Start%60, 0, 0, w.loc())
	end = time.Date(d.Year(), d.Month(), d.Day(), w.End/60, w.End%60, 0, 0, w.loc())
	return start, end, w.Days(d.Weekday())
}

// nextDay is midnight of the calendar day after t's, in Loc.
func (w WorkHours) nextDay(t time.Time) time.Time {
	d := t.In(w.loc())
	return time.Date(d.Year(), d.Month(), d.Day()+1, 0, 0, 0, 0, w.loc())
}

// Add returns t plus d of working time.
func (w WorkHours) Add(t time.Time, d time.Duration) time.Time {
	if w.calendar() || d <= 0 {
		return t.Add(d)
	}
	cur := t
	for range 800 { // a little over two years of days; the loop ends far sooner
		start, end, ok := w.window(cur)
		if ok {
			if cur.Before(start) {
				cur = start
			}
			if cur.Before(end) {
				if avail := end.Sub(cur); d <= avail {
					return cur.Add(d)
				} else {
					d -= avail
				}
			}
		}
		cur = w.nextDay(cur)
	}
	return cur.Add(d)
}

// Between returns the working time from a to b (zero if b is not after a).
func (w WorkHours) Between(a, b time.Time) time.Duration {
	if !b.After(a) {
		return 0
	}
	if w.calendar() {
		return b.Sub(a)
	}
	var total time.Duration
	cur := a
	for range 800 {
		if !cur.Before(b) {
			break
		}
		start, end, ok := w.window(cur)
		if ok {
			s, e := start, end
			if cur.After(s) {
				s = cur
			}
			if b.Before(e) {
				e = b
			}
			if e.After(s) {
				total += e.Sub(s)
			}
		}
		cur = w.nextDay(cur)
	}
	return total
}

// DayLength is one working day's length (24 h for calendar hours).
func (w WorkHours) DayLength() time.Duration {
	if w.calendar() {
		return 24 * time.Hour
	}
	return time.Duration(w.End-w.Start) * time.Minute
}
