package parser

import (
	"regexp"
	"strconv"
	"time"

	"github.com/teambition/rrule-go"
)

// byDayCodes is indexed by time.Weekday (Sunday = 0).
var byDayCodes = [...]string{"SU", "MO", "TU", "WE", "TH", "FR", "SA"}

var rruleDays = [...]rrule.Weekday{rrule.SU, rrule.MO, rrule.TU, rrule.WE, rrule.TH, rrule.FR, rrule.SA}

const weekdayRRule = "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR"

var weekdayNames = map[string]time.Weekday{
	"sun": time.Sunday, "sunday": time.Sunday,
	"mon": time.Monday, "monday": time.Monday,
	"tue": time.Tuesday, "tues": time.Tuesday, "tuesday": time.Tuesday,
	"wed": time.Wednesday, "wednesday": time.Wednesday,
	"thu": time.Thursday, "thur": time.Thursday, "thurs": time.Thursday, "thursday": time.Thursday,
	"fri": time.Friday, "friday": time.Friday,
	"sat": time.Saturday, "saturday": time.Saturday,
}

// weekdayAbbrevs are common words in technical text, so as a bare date they
// need an "on" before them or a clock time right after.
var weekdayAbbrevs = map[string]bool{"sun": true, "mon": true, "tue": true, "tues": true, "wed": true, "thu": true, "thur": true, "thurs": true, "fri": true, "sat": true}

var monthNames = map[string]time.Month{
	"jan": time.January, "january": time.January,
	"feb": time.February, "february": time.February,
	"mar": time.March, "march": time.March,
	"apr": time.April, "april": time.April,
	"may": time.May,
	"jun": time.June, "june": time.June,
	"jul": time.July, "july": time.July,
	"aug": time.August, "august": time.August,
	"sep": time.September, "sept": time.September, "september": time.September,
	"oct": time.October, "october": time.October,
	"nov": time.November, "november": time.November,
	"dec": time.December, "december": time.December,
}

var (
	isoRe     = regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2})$`)
	dayNumRe  = regexp.MustCompile(`^(\d{1,2})(?:st|nd|rd|th)?$`)
	countRe   = regexp.MustCompile(`^\d{1,4}$`)
	tonightAt = Clock{20, 0}
)

type dateKind int

const (
	dkToday dateKind = iota
	dkTomorrow
	dkTonight
	dkWeekday     // bare weekday: today if still ahead, else the next one
	dkNextWeekday // "next friday": strictly after today
	dkNextWeek
	dkEarlyNextWeek // "early next week": the day after NextWeekDay
	dkAbs           // explicit calendar date (year may be unset)
	dkRelDays       // "in N days/weeks": keeps the current clock
	dkRelDur        // "in N minutes/hours": absolute offset from now
)

type datePart struct {
	kind  dateKind
	wd    time.Weekday
	month time.Month
	day   int
	year  int // 0 = pick the next occurrence
	days  int
	dur   time.Duration
}

// recurPart is a recognised "every ..." phrase.
type recurPart struct {
	rule string
	days []time.Weekday // empty = every day
}

// parseWhen finds the first time phrase in tokens and returns the due time
// (UTC), RRULE and the remaining tokens. Quoted tokens are never consumed.
func parseWhen(tokens []token, now time.Time, cfg Config) (due *time.Time, rrule string, rest []token) {
	p, ok := findPhrase(tokens)
	if !ok {
		return nil, "", nil
	}
	start := phraseStart(tokens, p)
	rest = append(rest, tokens[:start]...)
	rest = append(rest, tokens[p.start+p.n:]...)
	if rest == nil {
		rest = []token{}
	}
	t, rrule := resolvePhrase(p, now, cfg)
	u := t.UTC()
	return &u, rrule, rest
}

// findPhrase returns the time phrase to use: the first strong one, else the
// first weak one ("at 5" on its own is only used when nothing stronger exists).
func findPhrase(tokens []token) (phrase, bool) {
	var weak *phrase
	for i := range tokens {
		if tokens[i].Quoted {
			continue
		}
		p := matchPhrase(tokens, i)
		if p.n == 0 {
			continue
		}
		p.start = i
		if p.strong() {
			return p, true
		}
		if weak == nil {
			weak = &p
		}
	}
	if weak == nil {
		return phrase{}, false
	}
	return *weak, true
}

// phraseStart widens the phrase to take a connector ("by", "on", "at", "for")
// right before it.
func phraseStart(tokens []token, p phrase) int {
	if p.start > 0 && !tokens[p.start-1].Quoted && isConnector(tokens[p.start-1].Text) {
		return p.start - 1
	}
	return p.start
}

// resolvePhrase turns a phrase into a local time and an RRULE ("" if none).
func resolvePhrase(p phrase, now time.Time, cfg Config) (time.Time, string) {
	loc := cfg.Loc
	if loc == nil {
		loc = time.UTC
	}
	now = now.In(loc)

	var clock *Clock
	if p.clock != nil {
		c := *p.clock
		if p.ckind == ckEndOfDay && cfg.EndOfDay != (Clock{}) {
			c = cfg.EndOfDay
		}
		// "tonight at 9" means 21:00 unless am was given explicitly.
		if p.date != nil && p.date.kind == dkTonight && p.ckind != ckExplicit && p.ckind != ckEndOfDay && c.Hour < 12 {
			c.Hour += 12
		}
		clock = &c
	}
	switch {
	case p.rec != nil:
		c := cfg.DefaultTime
		if clock != nil {
			c = *clock
		}
		return firstOccurrence(*p.rec, c, now, loc), p.rec.rule
	case p.date != nil:
		return resolveDate(*p.date, clock, now, cfg, loc), ""
	default:
		return clockOnly(*clock, now, loc), ""
	}
}

// phrase is one recognised time phrase: tokens[start:start+n].
type phrase struct {
	rec      *recurPart
	date     *datePart
	clock    *Clock
	ckind    clockKind
	start, n int
}

// strong reports whether the phrase may take precedence over a weak one.
func (p phrase) strong() bool {
	return p.rec != nil || p.date != nil || (p.clock != nil && p.ckind != ckWeakAt)
}

// matchPhrase greedily takes at most one recurrence-or-date part and one time
// part, in either order, starting at toks[i]. A bare "H:MM" is only accepted
// next to a date or recurrence part.
func matchPhrase(toks []token, i int) phrase {
	var p phrase
	pos := i
	for {
		if p.rec == nil && p.date == nil {
			if r, k, ok := matchRecur(toks, pos); ok {
				p.rec, pos = &r, pos+k
				continue
			}
			if d, k, ok := matchDate(toks, pos); ok {
				p.date, pos = &d, pos+k
				if d.kind == dkRelDur {
					break // an absolute offset takes no time of day
				}
				continue
			}
		}
		if p.clock == nil && (p.date == nil || p.date.kind != dkRelDur) {
			if c, k, kind, ok := matchClock(toks, pos); ok {
				p.clock, p.ckind, pos = &c, kind, pos+k
				continue
			}
		}
		break
	}
	if p.rec == nil && p.date == nil && p.clock != nil && p.ckind == ckBareColon {
		return phrase{}
	}
	p.n = pos - i
	return p
}

func matchRecur(toks []token, i int) (recurPart, int, bool) {
	if w, ok := word(toks, i); !ok || w != "every" {
		return recurPart{}, 0, false
	}
	w, ok := word(toks, i+1)
	if !ok {
		return recurPart{}, 0, false
	}
	switch w {
	case "day":
		return recurPart{rule: "FREQ=DAILY"}, 2, true
	case "weekday", "weekdays":
		return recurPart{rule: weekdayRRule, days: []time.Weekday{1, 2, 3, 4, 5}}, 2, true
	}
	if wd, ok := weekdayNames[w]; ok {
		return recurPart{rule: "FREQ=WEEKLY;BYDAY=" + byDayCodes[wd], days: []time.Weekday{wd}}, 2, true
	}
	return recurPart{}, 0, false
}

func matchDate(toks []token, i int) (datePart, int, bool) {
	w, ok := word(toks, i)
	if !ok {
		return datePart{}, 0, false
	}
	if toks[i].prose {
		if d, k, ok := matchProseDate(toks, i, w); ok {
			return d, k, true
		}
	}
	switch w {
	case "today":
		return datePart{kind: dkToday}, 1, true
	case "tomorrow", "tmrw":
		return datePart{kind: dkTomorrow}, 1, true
	case "tonight":
		return datePart{kind: dkTonight}, 1, true
	case "next":
		if n, ok := word(toks, i+1); ok {
			if n == "week" {
				return datePart{kind: dkNextWeek}, 2, true
			}
			if wd, ok := weekdayNames[n]; ok {
				return datePart{kind: dkNextWeekday, wd: wd}, 2, true
			}
		}
		return datePart{}, 0, false
	case "in":
		return matchRelative(toks, i)
	}
	if wd, ok := weekdayNames[w]; ok {
		if weekdayAbbrevs[w] {
			prev, _ := word(toks, i-1)
			if _, _, _, hasClock := matchClock(toks, i+1); prev != "on" && !(prev == "by" && toks[i].prose) && !hasClock {
				return datePart{}, 0, false
			}
		}
		return datePart{kind: dkWeekday, wd: wd}, 1, true
	}
	if m := isoRe.FindStringSubmatch(w); m != nil {
		y, _ := strconv.Atoi(m[1])
		mo, _ := strconv.Atoi(m[2])
		d, _ := strconv.Atoi(m[3])
		if validDate(y, time.Month(mo), d) {
			return datePart{kind: dkAbs, year: y, month: time.Month(mo), day: d}, 1, true
		}
		return datePart{}, 0, false
	}
	// "28 nov" / "nov 28"
	if m := dayNumRe.FindStringSubmatch(w); m != nil {
		if mon, ok := word(toks, i+1); ok {
			if month, ok := monthNames[mon]; ok {
				d, _ := strconv.Atoi(m[1])
				if validDate(2024, month, d) {
					return datePart{kind: dkAbs, month: month, day: d}, 2, true
				}
			}
		}
		return datePart{}, 0, false
	}
	if month, ok := monthNames[w]; ok {
		if dw, ok := word(toks, i+1); ok {
			if m := dayNumRe.FindStringSubmatch(dw); m != nil {
				d, _ := strconv.Atoi(m[1])
				if validDate(2024, month, d) {
					return datePart{kind: dkAbs, month: month, day: d}, 2, true
				}
			}
		}
	}
	return datePart{}, 0, false
}

// matchProseDate recognises the date phrases only FindWhen knows: "early
// next week", "later this week", "this week", "eow" and "[the] end of [the]
// week". w is toks[i] lowercased.
func matchProseDate(toks []token, i int, w string) (datePart, int, bool) {
	switch w {
	case "early":
		if n, _ := word(toks, i+1); n == "next" {
			if wk, _ := word(toks, i+2); wk == "week" {
				return datePart{kind: dkEarlyNextWeek}, 3, true
			}
		}
		return datePart{}, 0, false
	case "later":
		if n, _ := word(toks, i+1); n == "this" {
			if wk, _ := word(toks, i+2); wk == "week" {
				return endOfWeek, 3, true
			}
		}
		return datePart{}, 0, false
	case "this":
		if wk, _ := word(toks, i+1); wk == "week" {
			return endOfWeek, 2, true
		}
		return datePart{}, 0, false
	case "eow":
		return endOfWeek, 1, true
	case "the", "end":
		if k := matchEndOfWeek(toks, i); k > 0 {
			return endOfWeek, k, true
		}
		return datePart{}, 0, false
	}
	return datePart{}, 0, false
}

// endOfWeek is "this week", "later this week" and "end of the week": the
// Friday of this week, by the bare-weekday rules.
var endOfWeek = datePart{kind: dkWeekday, wd: time.Friday}

// matchEndOfWeek recognises "[the] end of [the] week" at toks[i] and returns
// the number of tokens consumed (0 = none).
func matchEndOfWeek(toks []token, i int) int {
	pos := i
	if w, _ := word(toks, pos); w == "the" {
		pos++
	}
	if w, _ := word(toks, pos); w != "end" {
		return 0
	}
	if w, _ := word(toks, pos+1); w != "of" {
		return 0
	}
	pos += 2
	if w, _ := word(toks, pos); w == "the" {
		pos++
	}
	if w, _ := word(toks, pos); w != "week" {
		return 0
	}
	return pos + 1 - i
}

// vagueCounts are the counts in "in a couple of days" and "in a few days".
var vagueCounts = map[string]int{"couple": 2, "few": 3}

// matchRelative handles "in N unit", "in an hour", "in a minute",
// and, in prose only, "in a couple of days" and "in a few days".
func matchRelative(toks []token, i int) (datePart, int, bool) {
	pos := i + 1
	cnt, ok := word(toks, pos)
	if !ok {
		return datePart{}, 0, false
	}
	n := 1
	switch {
	case countRe.MatchString(cnt):
		n, _ = strconv.Atoi(cnt)
		pos++
	case cnt == "a" || cnt == "an":
		pos++
		if v, _ := word(toks, pos); vagueCounts[v] > 0 && toks[pos].prose {
			n = vagueCounts[v]
			pos++
			if of, _ := word(toks, pos); of == "of" {
				pos++
			}
		}
	case vagueCounts[cnt] > 0 && toks[pos].prose:
		n = vagueCounts[cnt]
		pos++
		if of, _ := word(toks, pos); of == "of" {
			pos++
		}
	default:
		return datePart{}, 0, false
	}
	unit, ok := word(toks, pos)
	if !ok {
		return datePart{}, 0, false
	}
	k := pos + 1 - i
	switch unit {
	case "m", "min", "mins", "minute", "minutes":
		return datePart{kind: dkRelDur, dur: time.Duration(n) * time.Minute}, k, true
	case "h", "hr", "hrs", "hour", "hours":
		return datePart{kind: dkRelDur, dur: time.Duration(n) * time.Hour}, k, true
	case "d", "day", "days":
		return datePart{kind: dkRelDays, days: n}, k, true
	case "w", "week", "weeks":
		return datePart{kind: dkRelDays, days: 7 * n}, k, true
	}
	return datePart{}, 0, false
}

func validDate(y int, m time.Month, d int) bool {
	if m < time.January || m > time.December || d < 1 {
		return false
	}
	t := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	return t.Month() == m && t.Day() == d
}

func at(loc *time.Location, y int, m time.Month, d int, c Clock) time.Time {
	return time.Date(y, m, d, c.Hour, c.Minute, 0, 0, loc)
}

// clockOnly resolves a bare time of day: today if still ahead, else tomorrow.
func clockOnly(c Clock, now time.Time, loc *time.Location) time.Time {
	y, m, d := now.Date()
	t := at(loc, y, m, d, c)
	if !t.After(now) {
		t = at(loc, y, m, d+1, c)
	}
	return t
}

func resolveDate(dp datePart, clock *Clock, now time.Time, cfg Config, loc *time.Location) time.Time {
	y, m, d := now.Date()
	pick := func(def Clock) Clock {
		if clock != nil {
			return *clock
		}
		return def
	}
	switch dp.kind {
	case dkRelDur:
		return at(loc, y, m, d, Clock{now.Hour(), now.Minute()}).Add(dp.dur)
	case dkRelDays:
		return at(loc, y, m, d+dp.days, pick(Clock{now.Hour(), now.Minute()}))
	case dkToday:
		if clock != nil {
			return at(loc, y, m, d, *clock)
		}
		next := at(loc, y, m, d, Clock{now.Hour() + 1, 0})
		if def := at(loc, y, m, d, cfg.DefaultTime); def.After(next) {
			return def
		}
		return next
	case dkTomorrow:
		return at(loc, y, m, d+1, pick(cfg.DefaultTime))
	case dkTonight:
		return at(loc, y, m, d, pick(tonightAt))
	case dkWeekday:
		c := pick(cfg.DefaultTime)
		off := (int(dp.wd) - int(now.Weekday()) + 7) % 7
		t := at(loc, y, m, d+off, c)
		if !t.After(now) {
			t = at(loc, y, m, d+off+7, c)
		}
		return t
	case dkNextWeekday:
		off := (int(dp.wd) - int(now.Weekday()) + 7) % 7
		if off == 0 {
			off = 7
		}
		return at(loc, y, m, d+off, pick(cfg.DefaultTime))
	case dkNextWeek, dkEarlyNextWeek:
		off := (int(cfg.NextWeekDay) - int(now.Weekday()) + 7) % 7
		if off == 0 {
			off = 7
		}
		if dp.kind == dkEarlyNextWeek {
			off++
		}
		return at(loc, y, m, d+off, pick(cfg.NextWeekTime))
	default: // dkAbs
		c := pick(cfg.DefaultTime)
		if dp.year != 0 {
			return at(loc, dp.year, dp.month, dp.day, c)
		}
		today := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
		if time.Date(y, dp.month, dp.day, 0, 0, 0, 0, time.UTC).Before(today) {
			y++
		}
		return at(loc, y, dp.month, dp.day, c)
	}
}

// firstOccurrence returns the first occurrence of the recurrence strictly
// after now, with DTSTART = today at the given clock in loc.
func firstOccurrence(rec recurPart, c Clock, now time.Time, loc *time.Location) time.Time {
	y, m, d := now.Date()
	opt := rrule.ROption{Freq: rrule.DAILY, Dtstart: at(loc, y, m, d, c)}
	if len(rec.days) > 0 {
		opt.Freq = rrule.WEEKLY
		for _, wd := range rec.days {
			opt.Byweekday = append(opt.Byweekday, rruleDays[wd])
		}
	}
	r, err := rrule.NewRRule(opt)
	if err != nil {
		return at(loc, y, m, d+1, c)
	}
	t := r.After(now, false)
	if t.IsZero() {
		return at(loc, y, m, d+1, c)
	}
	return t.In(loc)
}
