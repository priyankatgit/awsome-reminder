package myday

import (
	"context"
	"testing"
	"time"

	"awesome-reminder/internal/model"
	"awesome-reminder/internal/settings"
)

// Monday 30 Nov 2026, 10:12 UTC. All fixtures are made up.
var now = time.Date(2026, 11, 30, 10, 12, 0, 0, time.UTC)

func at(h, m int) time.Time { return time.Date(2026, 11, 30, h, m, 0, 0, time.UTC) }

func ptr(t time.Time) *time.Time { return &t }

func task(id string, due *time.Time) model.Item {
	k := model.KindTodo
	if due != nil {
		k = model.KindReminder
	}
	return model.Item{ID: id, Kind: k, Text: "task " + id, DueAt: due, Status: model.StatusOpen, CreatedAt: now.Add(-48 * time.Hour)}
}

func reply(id, person string, due *time.Time, created time.Time) model.Item {
	it := task(id, due)
	it.Reply, it.OwedTo, it.CreatedAt = true, person, created
	return it
}

func build(items []model.Item, cal Calendar) Day {
	return Build(Input{Open: items, Calendar: cal, Settings: settings.Defaults("windows"), Now: now, Loc: time.UTC})
}

func ids(items []model.Item) []string {
	out := []string{}
	for _, it := range items {
		out = append(out, it.ID)
	}
	return out
}

func eq(t *testing.T, what string, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: got %v want %v", what, got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("%s: got %v want %v", what, got, want)
		}
	}
}

func TestBuildDueAndWaiting(t *testing.T) {
	done := task("done", ptr(at(9, 0)))
	done.Status = model.StatusDone
	dropped := reply("dropped", "Sam", nil, now.Add(-time.Hour))
	dropped.ReplyOutcome = model.ReplyDropped
	items := []model.Item{
		task("tonight", ptr(at(23, 0))),
		task("overdue", ptr(at(8, 0))),
		task("tomorrow", ptr(at(24, 30))),
		task("undated", nil),
		done,
		reply("promise", "Alex", ptr(at(17, 30)), now.Add(-3*time.Hour)),
		reply("later", "Riya", ptr(at(24+9, 0)), now.Add(-2*time.Hour)),
		reply("owed", "Sam", nil, now.Add(-5*time.Hour)),
		dropped,
	}
	d := build(items, Calendar{State: CalendarNotConnected})
	eq(t, "due", ids(d.Due), []string{"overdue", "promise", "tonight"})
	var waiting []string
	for _, g := range d.Waiting {
		waiting = append(waiting, g.Person+":"+ids(g.Items)[0])
	}
	eq(t, "waiting", waiting, []string{"Sam:owed", "Riya:later"})
	if d.Counts != (Counts{Due: 2, Waiting: 2, Promises: 1}) {
		t.Fatalf("counts %+v", d.Counts)
	}
	if d.Date != "2026-11-30" || !d.WorkDay {
		t.Fatalf("date %q workday %v", d.Date, d.WorkDay)
	}
}

// A snooze that ends after the due time never hides an overdue item (the
// list's effective-time rule); one that ends tomorrow, before the due time,
// moves it out of today.
func TestBuildSnooze(t *testing.T) {
	over := task("over", ptr(at(8, 0)))
	over.SnoozeUntil = ptr(at(24+9, 0))
	moved := task("moved", ptr(at(24+12, 0)))
	moved.SnoozeUntil = ptr(at(11, 0)) // snoozed to earlier than due: comes back today
	d := build([]model.Item{over, moved}, Calendar{})
	eq(t, "due", ids(d.Due), []string{"over", "moved"})
}

func TestBuildEmptyIsNeverNil(t *testing.T) {
	d := build(nil, Calendar{})
	if d.Due == nil || d.Waiting == nil || d.Meetings == nil || d.Gaps == nil || d.Planned == nil || d.Plannable == nil {
		t.Fatalf("nil slice in %+v", d)
	}
	if d.Calendar != CalendarNotConnected {
		t.Fatalf("calendar %q", d.Calendar)
	}
	if !d.DayStart.Equal(at(9, 0)) || !d.DayEnd.Equal(at(18, 0)) {
		t.Fatalf("bounds %v %v", d.DayStart, d.DayEnd)
	}
}

func meeting(key string, sh, sm, eh, em int) Meeting {
	return Meeting{Key: key, Subject: "Meeting " + key, Start: at(sh, sm), End: at(eh, em)}
}

func gapStrings(gs []Gap) []string {
	out := []string{}
	for _, g := range gs {
		out = append(out, g.Start.Format("15:04")+"-"+g.End.Format("15:04"))
	}
	return out
}

func TestGaps(t *testing.T) {
	allDay := Meeting{Key: "holiday", Start: at(0, 0), End: at(24, 0), AllDay: true}
	cal := Calendar{State: CalendarOK, Meetings: []Meeting{
		meeting("b", 10, 30, 12, 0),
		meeting("a", 10, 0, 11, 0),
		meeting("c", 13, 0, 14, 40),
		meeting("d", 15, 0, 16, 0), // 14:40-15:00 is only 20 minutes
		allDay,
	}}
	d := build(nil, cal)
	eq(t, "gaps", gapStrings(d.Gaps), []string{"09:00-10:00", "12:00-13:00", "16:00-17:30"})
	if len(d.Gaps) != 3 || !d.Gaps[0].Past || d.Gaps[1].Past || d.Gaps[2].Past {
		t.Fatalf("past flags %+v", d.Gaps)
	}
	if d.Counts.Meetings != 4 || len(d.Meetings) != 5 || d.Meetings[0].Key != "holiday" {
		t.Fatalf("meetings %d %v", d.Counts.Meetings, d.Meetings)
	}
}

// Meetings outside the working day only trim it; one covering the end of
// the day leaves no gap after it.
func TestGapsEdges(t *testing.T) {
	cal := Calendar{State: CalendarOK, Meetings: []Meeting{meeting("early", 8, 0, 9, 45), meeting("late", 17, 0, 19, 0)}}
	eq(t, "gaps", gapStrings(build(nil, cal).Gaps), []string{"10:15-17:00"})
	eq(t, "no meetings: rest of the day", gapStrings(build(nil, Calendar{State: CalendarOK}).Gaps), []string{"10:15-17:30"})
}

func TestGapsNoMeetingsNonWorkDay(t *testing.T) {
	sat := time.Date(2026, 11, 28, 10, 12, 0, 0, time.UTC)
	d := Build(Input{Settings: settings.Defaults("windows"), Now: sat, Loc: time.UTC})
	if len(d.Gaps) != 0 {
		t.Fatalf("gaps %v", gapStrings(d.Gaps))
	}
}

func TestGapStraddlingNowTooShortIsPast(t *testing.T) {
	late := time.Date(2026, 11, 30, 17, 10, 0, 0, time.UTC)
	d := Build(Input{Settings: settings.Defaults("windows"), Now: late, Loc: time.UTC})
	eq(t, "gaps", gapStrings(d.Gaps), []string{"09:00-17:30"})
	if !d.Gaps[0].Past {
		t.Fatalf("not past: %+v", d.Gaps[0])
	}
}

func plannedStarts(d Day) []string {
	out := []string{}
	for _, p := range d.Planned {
		out = append(out, p.Item.ID+"@"+p.Start.Format("15:04"))
	}
	return out
}

func TestPlannedTasksShrinkGaps(t *testing.T) {
	d := build([]model.Item{task("a", ptr(at(14, 0)))}, Calendar{})
	eq(t, "gaps", gapStrings(d.Gaps), []string{"10:15-14:00", "14:30-17:30"})
	eq(t, "planned", plannedStarts(d), []string{"a@14:00"})
}

func TestPromisesDoNotBlockTime(t *testing.T) {
	p := task("p", ptr(at(15, 0)))
	p.MailKind = model.MailKindPromise
	d := build([]model.Item{reply("r", "Sam", ptr(at(14, 0)), now.Add(-time.Hour)), p}, Calendar{})
	eq(t, "gaps", gapStrings(d.Gaps), []string{"10:15-17:30"})
	if len(d.Planned) != 0 {
		t.Fatalf("planned %v", plannedStarts(d))
	}
}

func TestPlannedDoneTodayIsDrawnNotBusy(t *testing.T) {
	done := task("d", ptr(at(11, 0)))
	done.Status = model.StatusDone
	d := Build(Input{Done: []model.Item{done}, Settings: settings.Defaults("windows"), Now: now, Loc: time.UTC})
	eq(t, "gaps", gapStrings(d.Gaps), []string{"10:15-17:30"})
	eq(t, "planned", plannedStarts(d), []string{"d@11:00"})
	if d.Planned[0].Item.Status != model.StatusDone {
		t.Fatal("not done")
	}
}

func TestPlannedUsesSnoozeToday(t *testing.T) {
	it := task("s", ptr(at(16, 0)))
	it.SnoozeUntil = ptr(at(11, 0))
	d := build([]model.Item{it}, Calendar{})
	eq(t, "planned", plannedStarts(d), []string{"s@11:00"})
	eq(t, "gaps", gapStrings(d.Gaps), []string{"10:15-11:00", "11:30-17:30"})
}

func TestPlannedSnoozedToLaterDayHoldsNoBlock(t *testing.T) {
	it := task("s", ptr(at(14, 0)))
	it.SnoozeUntil = ptr(at(11, 0).AddDate(0, 0, 1))
	d := build([]model.Item{it}, Calendar{})
	eq(t, "planned", plannedStarts(d), []string{})
	eq(t, "gaps", gapStrings(d.Gaps), []string{"10:15-17:30"})
}

func suggestFixture() []model.Item {
	mk := func(id string, due *time.Time, prio string, age time.Duration) model.Item {
		it := task(id, due)
		it.Priority = prio
		it.CreatedAt = now.Add(-age)
		return it
	}
	note := mk("note", nil, "", time.Hour)
	note.Kind = model.KindNote
	return []model.Item{
		mk("new", nil, "", time.Hour),
		mk("old", nil, "", 72*time.Hour),
		mk("low", nil, model.PriorityLow, time.Hour),
		mk("high", nil, model.PriorityHigh, time.Hour),
		mk("slot", ptr(at(15, 0)), "", time.Hour),
		mk("tonight", ptr(at(20, 0)), "", time.Hour),
		mk("o2", ptr(at(9, 30)), "", time.Hour),
		mk("o1", ptr(at(8, 0)), "", time.Hour),
		note,
		reply("rep", "Sam", ptr(at(8, 0)), now.Add(-time.Hour)),
	}
}

func TestSuggestOrderAndCap(t *testing.T) {
	want := []string{"o1", "o2", "tonight", "high", "low"}
	d := build(suggestFixture(), Calendar{})
	for _, g := range d.Gaps {
		eq(t, "fits", g.Fits, want)
	}
	if len(d.Gaps) == 0 {
		t.Fatal("no gaps")
	}
	eq(t, "suggest", ids(Suggest(suggestFixture(), now, at(9, 0), at(17, 30))), want)
}

func TestSuggestSkipsSnoozedAhead(t *testing.T) {
	it := task("o", ptr(at(8, 0)))
	it.SnoozeUntil = ptr(at(11, 0))
	eq(t, "suggest", ids(Suggest([]model.Item{it}, now, at(9, 0), at(17, 30))), []string{})
}

func TestPlannableExcludesMailKinds(t *testing.T) {
	it := task("w", ptr(at(14, 0)))
	it.MailKind = "awaiting"
	d := build([]model.Item{it}, Calendar{})
	if len(d.Planned) != 0 || len(d.Plannable) != 0 || len(d.Gaps) != 1 || len(d.Gaps[0].Fits) != 0 {
		t.Fatalf("%+v", d)
	}
}

func TestPlannableOrder(t *testing.T) {
	items := suggestFixture()
	fri := task("fri", ptr(at(24*4+10, 0)))
	fri.CreatedAt = now.Add(-100 * time.Hour)
	items = append(items, fri)
	d := build(items, Calendar{})
	eq(t, "plannable", ids(d.Plannable), []string{"o1", "o2", "tonight", "high", "low", "fri", "old", "new", "slot"})
}

func TestBounds(t *testing.T) {
	cases := []struct {
		name       string
		meetings   []Meeting
		start, end time.Time
	}{
		{"none", nil, at(9, 0), at(18, 0)},
		{"rounded out", []Meeting{meeting("a", 8, 15, 8, 45), meeting("b", 16, 10, 17, 0)}, at(7, 0), at(18, 0)},
		{"covers the working day", []Meeting{meeting("a", 10, 0, 11, 0)}, at(9, 0), at(18, 0)},
		{"late meeting", []Meeting{meeting("a", 18, 0, 19, 0)}, at(9, 0), at(20, 0)},
		{"clamped to today", []Meeting{meeting("a", 0, 30, 1, 0), meeting("b", 23, 0, 24+1, 0)}, at(0, 0), at(24, 0)},
		{"all-day only", []Meeting{{Key: "x", Start: at(0, 0), End: at(24, 0), AllDay: true}}, at(9, 0), at(18, 0)},
	}
	for _, c := range cases {
		d := build(nil, Calendar{State: CalendarOK, Meetings: c.meetings})
		if !d.DayStart.Equal(c.start) || !d.DayEnd.Equal(c.end) {
			t.Errorf("%s: got %v-%v want %v-%v", c.name, d.DayStart, d.DayEnd, c.start, c.end)
		}
	}
}

// Meetings on other days are not today's.
func TestMeetingsOtherDays(t *testing.T) {
	cal := Calendar{State: CalendarOK, Meetings: []Meeting{
		{Key: "yesterday", Start: at(-24+10, 0), End: at(-24+11, 0)},
		{Key: "tomorrow", Start: at(24+10, 0), End: at(24+11, 0)},
		{Key: "overnight", Start: at(-1, 0), End: at(0, 30)},
	}}
	d := build(nil, cal)
	if len(d.Meetings) != 1 || d.Meetings[0].Key != "overnight" {
		t.Fatalf("meetings %v", d.Meetings)
	}
}

// Today's bounds come from the local date, so they hold across a DST change.
func TestBuildLocalDayAcrossDST(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no tz data")
	}
	// Sunday 1 Nov 2026 is the fall-back day (25 hours) in New York.
	sun := time.Date(2026, 11, 1, 20, 0, 0, 0, ny)
	late := task("late", ptr(time.Date(2026, 11, 1, 23, 30, 0, 0, ny)))
	next := task("next", ptr(time.Date(2026, 11, 2, 0, 30, 0, 0, ny)))
	d := Build(Input{Open: []model.Item{late, next}, Settings: settings.Defaults("windows"), Now: sun, Loc: ny})
	eq(t, "due", ids(d.Due), []string{"late"})
	if d.Date != "2026-11-01" || d.WorkDay {
		t.Fatalf("date %q workday %v", d.Date, d.WorkDay)
	}
}

func TestBriefText(t *testing.T) {
	cases := []struct {
		c    Counts
		want string
	}{
		{Counts{Meetings: 2, Due: 3, Waiting: 1, Promises: 1}, "Your day: 2 meetings, 3 due, 1 waiting, 1 promise"},
		{Counts{Meetings: 1, Promises: 2}, "Your day: 1 meeting, 2 promises"},
		{Counts{Due: 1}, "Your day: 1 due"},
		{Counts{}, ""},
	}
	for _, c := range cases {
		if got := BriefText(c.c); got != c.want {
			t.Errorf("%+v: got %q want %q", c.c, got, c.want)
		}
	}
}

func TestNoMeetings(t *testing.T) {
	cal, err := NoMeetings{}.Meetings(context.Background(), at(0, 0), at(24, 0))
	if err != nil || cal.State != CalendarNotConnected || cal.Meetings == nil || len(cal.Meetings) != 0 {
		t.Fatalf("got %+v, %v", cal, err)
	}
}

// A source may give UTC times; the rail is rounded to the user's whole
// hours (here a half-hour offset).
func TestBoundsInUserZone(t *testing.T) {
	ist := time.FixedZone("IST", 5*3600+1800)
	local := time.Date(2026, 11, 30, 10, 0, 0, 0, ist)
	m := Meeting{Key: "a", Start: time.Date(2026, 11, 30, 7, 0, 0, 0, ist).UTC(), End: time.Date(2026, 11, 30, 7, 30, 0, 0, ist).UTC()}
	d := Build(Input{Calendar: Calendar{State: CalendarOK, Meetings: []Meeting{m}}, Settings: settings.Defaults("windows"), Now: local, Loc: ist})
	if got := d.DayStart.In(ist).Format("15:04"); got != "06:00" {
		t.Fatalf("start %s", got)
	}
	if got := d.DayEnd.In(ist).Format("15:04"); got != "18:00" {
		t.Fatalf("end %s", got)
	}
}
