package app

import (
	"testing"
	"time"

	"awesome-reminder/internal/core"
	"awesome-reminder/internal/myday"
	"awesome-reminder/internal/scheduler"
)

func TestWrapTomorrowLine(t *testing.T) {
	mon := time.Date(2026, 11, 30, 17, 30, 0, 0, time.UTC)
	fri := time.Date(2026, 11, 27, 17, 30, 0, 0, time.UTC)
	tue := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	nextMon := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	standup := myday.Meeting{Subject: "Standup", Start: tue.Add(9*time.Hour + 30*time.Minute), End: tue.Add(10 * time.Hour)}
	cal := func(m ...myday.Meeting) myday.Calendar { return myday.Calendar{State: myday.CalendarOK, Meetings: m} }
	later := myday.Meeting{Subject: "Retro", Start: tue.Add(14 * time.Hour), End: tue.Add(15 * time.Hour)}
	allDay := myday.Meeting{Subject: "Offsite", AllDay: true, Start: tue, End: tue.AddDate(0, 0, 1)}
	mondayStandup := standup
	mondayStandup.Start = nextMon.Add(9*time.Hour + 30*time.Minute)

	cases := []struct {
		name string
		w    core.Wrap
		now  time.Time
		cal  myday.Calendar
		want string
	}{
		{"first meeting", core.Wrap{NextDay: tue, NextDue: 2}, mon, cal(later, standup), "Tomorrow starts 09:30 with Standup"},
		{"three tasks", core.Wrap{NextDay: tue, NextDue: 3}, mon, cal(), "Tomorrow: 3 tasks due"},
		{"one task", core.Wrap{NextDay: tue, NextDue: 1}, mon, cal(), "Tomorrow: 1 task due"},
		{"nothing", core.Wrap{NextDay: tue}, mon, cal(), ""},
		{"friday to monday", core.Wrap{NextDay: nextMon}, fri, cal(mondayStandup), "Monday starts 09:30 with Standup"},
		{"friday count", core.Wrap{NextDay: nextMon, NextDue: 2}, fri, cal(), "Monday: 2 tasks due"},
		{"all-day only", core.Wrap{NextDay: tue, NextDue: 2}, mon, cal(allDay), "Tomorrow: 2 tasks due"},
		{"calendar off", core.Wrap{NextDay: tue, NextDue: 2}, mon, myday.Calendar{State: myday.CalendarOutlookClosed}, "Tomorrow: 2 tasks due"},
		{"no working day", core.Wrap{NextDue: 2}, mon, cal(standup), ""},
	}
	// The configured zone decides the day label and the clock.
	ist := time.FixedZone("IST", 5*3600+1800)
	lateIST := time.Date(2026, 11, 30, 23, 0, 0, 0, ist)
	nextIST := time.Date(2026, 12, 1, 0, 0, 0, 0, ist)
	istStandup := myday.Meeting{Subject: "Standup", Start: nextIST.Add(9*time.Hour + 30*time.Minute).UTC(), End: nextIST.Add(10 * time.Hour).UTC()}
	cases = append(cases, struct {
		name string
		w    core.Wrap
		now  time.Time
		cal  myday.Calendar
		want string
	}{"zone", core.Wrap{NextDay: nextIST}, lateIST, cal(istStandup), "Tomorrow starts 09:30 with Standup"})
	for _, c := range cases {
		if got := wrapTomorrow(c.w, c.now, c.cal); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// wrapNow is Monday 30 Nov 2026, 17:30 UTC.
var wrapNow = time.Date(2026, 11, 30, 17, 30, 0, 0, time.UTC)

func sweepAlert() scheduler.Alert {
	return scheduler.Alert{Key: "sweep|2026-11-30", DueAt: wrapNow, Kind: scheduler.KindSweep}
}

func TestSweepCardCarriesWrap(t *testing.T) {
	h := newHarnessAt(t, func() time.Time { return wrapNow })
	it, err := h.svc.Capture("pay the invoice today at 3pm")
	if err != nil {
		t.Fatal(err)
	}
	h.svc.d.Meetings = &fakeMeetings{cal: myday.Calendar{State: myday.CalendarOK, Meetings: []myday.Meeting{
		{Subject: "Standup", Start: time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC), End: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)},
	}}}
	c, stale := h.svc.card(sweepAlert())
	if stale || c.Wrap == nil {
		t.Fatalf("stale=%v wrap=%v", stale, c.Wrap)
	}
	if len(c.Wrap.Left) != 1 || c.Wrap.Left[0].ID != it.ID {
		t.Fatalf("left %+v", c.Wrap.Left)
	}
	if c.Wrap.Tomorrow != "Tomorrow starts 09:30 with Standup" {
		t.Fatalf("tomorrow %q", c.Wrap.Tomorrow)
	}
	if c.Wrap.People == nil {
		t.Fatal("People is nil")
	}
	if o, _ := h.svc.card(scheduler.Alert{Key: "x|1", ItemID: it.ID, DueAt: wrapNow}); o.Wrap != nil {
		t.Fatal("an item card carries a wrap")
	}
}

func TestSweepCardStaleWhenClean(t *testing.T) {
	h := newHarnessAt(t, func() time.Time { return wrapNow })
	if _, stale := h.svc.card(sweepAlert()); !stale {
		t.Fatal("a wrap with nothing to say is shown")
	}
}

func TestMoveToTomorrowKeepsWrapCard(t *testing.T) {
	h := newHarnessAt(t, func() time.Time { return wrapNow })
	it, err := h.svc.Capture("pay the invoice today at 3pm")
	if err != nil {
		t.Fatal(err)
	}
	h.svc.showAlerts([]scheduler.Alert{
		sweepAlert(),
		{Key: it.ID + "|1", ItemID: it.ID, Text: it.Text, DueAt: *it.DueAt},
	})
	if n := len(h.svc.PendingAlerts()); n != 2 {
		t.Fatalf("queue %v", keys(h.svc.PendingAlerts()))
	}
	ts, err := h.svc.MoveToTomorrow([]string{it.ID})
	if err != nil || len(ts) != 1 {
		t.Fatalf("moved %v, %v", ts, err)
	}
	got := h.svc.PendingAlerts()
	if len(got) != 1 || got[0].Kind != scheduler.KindSweep {
		t.Fatalf("queue %v", keys(got))
	}
}

func TestPlanAtDropsCards(t *testing.T) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	h := newHarnessAt(t, func() time.Time { return now })
	it, err := h.svc.Capture("write the report")
	if err != nil {
		t.Fatal(err)
	}
	card := scheduler.Alert{Key: it.ID + "|1", ItemID: it.ID, Text: it.Text, DueAt: now}
	h.svc.showAlerts([]scheduler.Alert{card})
	if len(h.svc.PendingAlerts()) != 1 {
		t.Fatal("no card")
	}
	at := time.Date(2026, 11, 30, 14, 0, 0, 0, time.UTC)
	prev, err := h.svc.PlanAt(it.ID, at)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(h.svc.PendingAlerts()); n != 0 {
		t.Fatalf("queue %v", keys(h.svc.PendingAlerts()))
	}
	// A card valid at the planned time, so it really is queued.
	card.DueAt = at
	h.svc.showAlerts([]scheduler.Alert{card})
	if len(h.svc.PendingAlerts()) != 1 {
		t.Fatal("card at the planned time was not queued")
	}
	if err := h.svc.RestoreTimes([]core.Times{prev}); err != nil {
		t.Fatal(err)
	}
	if n := len(h.svc.PendingAlerts()); n != 0 {
		t.Fatalf("restore left %v", keys(h.svc.PendingAlerts()))
	}
}
