package myday

import (
	"fmt"
	"strings"
	"time"

	"awesome-reminder/internal/core"
	"awesome-reminder/internal/model"
)

// Lines is the day as compact lines, one fact each, for the local AI's day
// summary (Summarize in My day and the morning brief): the model sees only
// what My day shows. Times are in now's location.
func Lines(d Day, now time.Time) []string {
	loc := now.Location()
	clock := func(t time.Time) string { return t.In(loc).Format("15:04") }
	span := func(a, b time.Time) string { return clock(a) + "–" + clock(b) }
	subject := func(s string) string {
		if s = strings.TrimSpace(s); s == "" {
			return "(no subject)"
		}
		return s
	}

	lines := []string{"now " + clock(now)}
	for _, m := range d.Meetings {
		if m.AllDay {
			lines = append(lines, "all day: "+subject(m.Subject))
		} else {
			lines = append(lines, span(m.Start, m.End)+" meeting: "+subject(m.Subject))
		}
	}
	for _, g := range d.Gaps {
		if g.Past {
			continue
		}
		lines = append(lines, "free: "+span(g.Start, g.End))
	}
	for _, it := range d.Due {
		lines = append(lines, dueLine(it, now, clock))
	}
	for _, g := range d.Waiting {
		who := strings.TrimSpace(g.Person)
		if who == "" {
			who = "someone"
		}
		for _, it := range g.Items {
			lines = append(lines, fmt.Sprintf("waiting on you: %s, re: %s, %s", who, strings.TrimSpace(it.Text), ago(now.Sub(it.CreatedAt))))
		}
	}
	for _, g := range d.Awaiting {
		for _, it := range g.Items {
			if l, ok := awaitingLine(it, now); ok {
				lines = append(lines, l)
			}
		}
	}
	return lines
}

// awaitingLine is "waiting on David since Mon: confirm the go-live date" for
// a reply awaited whose chase time is today or earlier; since is the day the
// ask was sent, with the date once it is more than 6 days back.
func awaitingLine(it model.Item, now time.Time) (string, bool) {
	loc := now.Location()
	y, m, dd := now.Date()
	tomorrow := time.Date(y, m, dd+1, 0, 0, 0, 0, loc)
	if it.DueAt == nil || !core.EffectiveTime(it, now).Before(tomorrow) {
		return "", false
	}
	who, what, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(it.Text), "Waiting on "), ": ")
	if !ok {
		who, _, _ = strings.Cut(strings.TrimSpace(it.OwedTo), " ")
		what = strings.TrimSpace(it.Text)
	}
	if who = strings.TrimSpace(who); who == "" {
		who = "someone"
	}
	sent := it.CreatedAt.In(loc)
	sy, sm, sd := sent.Date()
	days := int(time.Date(y, m, dd, 0, 0, 0, 0, time.UTC).Sub(time.Date(sy, sm, sd, 0, 0, 0, 0, time.UTC)) / (24 * time.Hour))
	since := sent.Format("Mon")
	if days > 6 {
		since = sent.Format("Mon 2 Jan")
	}
	return "waiting on " + who + " since " + since + ": " + strings.TrimSpace(what), true
}

func dueLine(it model.Item, now time.Time, clock func(time.Time) string) string {
	text := strings.TrimSpace(it.Text)
	kind := ""
	if it.Reply {
		kind = " (promise)"
		if who := strings.TrimSpace(it.OwedTo); who != "" {
			kind = " (promise to " + who + ")"
		}
	}
	if it.DueAt == nil {
		return "to do: " + text + kind
	}
	due := *it.DueAt
	if !due.Before(now) {
		return "due " + clock(due) + ": " + text + kind
	}
	y1, m1, d1 := due.In(now.Location()).Date()
	y2, m2, d2 := now.Date()
	if y1 == y2 && m1 == m2 && d1 == d2 {
		return "overdue since " + clock(due) + ": " + text + kind
	}
	return "overdue since " + ago(now.Sub(due)) + ": " + text + kind
}

// ago is a coarse duration: "5 hours", "2 days".
func ago(d time.Duration) string {
	if d >= 24*time.Hour {
		n := int(d / (24 * time.Hour))
		return plural(n, "day", "days")
	}
	h := max(1, int(d/time.Hour))
	return plural(h, "hour", "hours")
}
