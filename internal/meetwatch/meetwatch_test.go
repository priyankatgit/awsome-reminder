package meetwatch

import (
	"context"
	"fmt"
	"testing"
	"time"

	"awesome-reminder/internal/mailwatch"
	"awesome-reminder/internal/myday"
	"awesome-reminder/internal/settings"
)

// Made-up meetings only.
type env struct {
	t        *testing.T
	now      time.Time
	st       settings.Settings
	meetings []myday.Meeting
	running  bool
	readErr  error
	stErr    error
	reads    int
	notified map[string]bool
	fired    []HeadsUp
	w        *Watcher
}

func newEnv(t *testing.T) *env {
	e := &env{t: t, now: time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC), st: settings.Defaults("windows"), running: true, notified: map[string]bool{}}
	e.st.Calendar.On = true
	e.w = New(Deps{
		Read: func(_ context.Context, from, to time.Time) ([]myday.Meeting, error) {
			e.reads++
			if !e.running {
				return nil, mailwatch.ErrNotRunning
			}
			if e.readErr != nil {
				return nil, e.readErr
			}
			return overlapping(e.meetings, from, to), nil
		},
		Settings: func() (settings.Settings, error) {
			if e.stErr != nil {
				return settings.Settings{}, e.stErr
			}
			return e.st, nil
		},
		Notified:     func(k string) (bool, error) { return e.notified[k], nil },
		MarkNotified: func(k string, _ time.Time) error { e.notified[k] = true; return nil },
		Now:          func() time.Time { return e.now },
		Loc:          time.UTC,
		OnHeadsUp:    func(h HeadsUp) { e.fired = append(e.fired, h) },
	})
	return e
}

func (e *env) meeting(id string, start time.Time, mins int, mod ...func(*myday.Meeting)) myday.Meeting {
	m := myday.Meeting{Key: id + "|" + start.Format(time.DateOnly), Subject: "Standup " + id, Start: start, End: start.Add(time.Duration(mins) * time.Minute)}
	for _, f := range mod {
		f(&m)
	}
	e.meetings = append(e.meetings, m)
	return m
}

func at(h, m int) time.Time { return time.Date(2026, 11, 30, h, m, 0, 0, time.UTC) }

func (e *env) poll() {
	e.t.Helper()
	if err := e.w.PollOnce(context.Background()); err != nil {
		e.t.Fatal(err)
	}
}

func TestHeadsUpOncePerOccurrence(t *testing.T) {
	e := newEnv(t)
	e.meeting("a", at(9, 30), 15)
	e.poll()
	if next := e.w.Check(); !next.Equal(at(9, 25)) || len(e.fired) != 0 {
		t.Fatalf("next %v fired %d", next, len(e.fired))
	}
	e.now = at(9, 25)
	e.w.Check()
	e.w.Check()
	if len(e.fired) != 1 || e.fired[0].Lead != 5*time.Minute {
		t.Fatalf("fired %+v", e.fired)
	}
}

func TestSkips(t *testing.T) {
	e := newEnv(t)
	e.meeting("solo", at(9, 30), 30, func(m *myday.Meeting) { m.Solo = true })
	e.meeting("allday", at(0, 0), 24*60, func(m *myday.Meeting) { m.AllDay = true })
	e.poll()
	e.now = at(9, 27)
	e.w.Check()
	if len(e.fired) != 0 {
		t.Fatalf("fired %+v", e.fired)
	}
	e.st.Calendar.SkipSolo = false
	e.w.Check()
	if len(e.fired) != 1 || e.fired[0].Meeting.Subject != "Standup solo" {
		t.Fatalf("solo with skip off: %+v", e.fired)
	}
	e.st.Calendar.HeadsUp = 0
	e.meeting("b", at(9, 29), 10)
	e.poll()
	e.w.Check()
	if len(e.fired) != 1 {
		t.Fatal("heads-up off")
	}
}

func TestLateAppFiresBeforeStartOnly(t *testing.T) {
	e := newEnv(t)
	e.meeting("a", at(9, 30), 30)
	e.meeting("b", at(8, 50), 30)
	e.now = at(9, 28)
	e.poll()
	e.w.Check()
	if len(e.fired) != 1 || e.fired[0].Meeting.Subject != "Standup a" {
		t.Fatalf("fired %+v", e.fired)
	}
}

func TestRescheduleAlertsAgainOnce(t *testing.T) {
	e := newEnv(t)
	e.meeting("a", at(9, 30), 30)
	e.poll()
	e.now = at(9, 26)
	e.w.Check()
	e.meetings[0].Start, e.meetings[0].End = at(9, 45), at(10, 15) // moved; same key
	e.poll()
	e.w.Check()
	if len(e.fired) != 1 {
		t.Fatal("not yet due at the new time")
	}
	e.now = at(9, 41)
	e.w.Check()
	e.w.Check()
	if len(e.fired) != 2 || e.fired[1].Key == e.fired[0].Key {
		t.Fatalf("fired %+v", e.fired)
	}
}

func TestOffReadsNothing(t *testing.T) {
	e := newEnv(t)
	e.st.Calendar.On = false
	e.poll()
	cal, _ := e.w.Meetings(context.Background(), at(0, 0), at(23, 59))
	if e.reads != 0 || cal.State != myday.CalendarOff || e.w.Status().State != StateOff {
		t.Fatalf("reads %d cal %+v", e.reads, cal)
	}
}

func TestMeetingsSource(t *testing.T) {
	e := newEnv(t)
	e.meeting("a", at(10, 0), 30)
	e.meeting("tomorrow", at(10, 0).AddDate(0, 0, 1), 30)
	cal, _ := e.w.Meetings(context.Background(), at(0, 0), at(0, 0).AddDate(0, 0, 1))
	if cal.State != myday.CalendarOK || len(cal.Meetings) != 1 || e.reads != 1 {
		t.Fatalf("cal %+v reads %d", cal, e.reads)
	}
	e.w.Meetings(context.Background(), at(0, 0), at(0, 0).AddDate(0, 0, 1))
	if e.reads != 1 {
		t.Fatal("a fresh read is reused")
	}
	e.running = false
	e.now = e.now.Add(2 * time.Minute)
	cal, _ = e.w.Meetings(context.Background(), at(0, 0), at(0, 0).AddDate(0, 0, 1))
	if cal.State != myday.CalendarOutlookClosed || len(cal.Meetings) != 1 {
		t.Fatalf("Outlook closed: today's copy, got %+v", cal)
	}
	if e.w.Status().State != StateWaiting {
		t.Fatal("status waiting")
	}
	e.now = e.now.AddDate(0, 0, 1) // the next day, Outlook still closed
	cal, _ = e.w.Meetings(context.Background(), at(0, 0).AddDate(0, 0, 1), at(0, 0).AddDate(0, 0, 2))
	if len(cal.Meetings) != 0 {
		t.Fatal("yesterday's copy is not shown")
	}
}

func TestStatusCountsToday(t *testing.T) {
	e := newEnv(t)
	e.meeting("a", at(10, 0), 30)
	e.meeting("b", at(11, 0), 30)
	e.meeting("all", at(0, 0), 24*60, func(m *myday.Meeting) { m.AllDay = true })
	e.poll()
	if s := e.w.Status(); s.State != StateWatching || s.Today != 2 {
		t.Fatalf("status %+v", s)
	}
}

func TestBlockedStopsReading(t *testing.T) {
	e := newEnv(t)
	e.readErr = mailwatch.ErrBlocked
	_ = e.w.PollOnce(context.Background())
	reads := e.reads
	_ = e.w.PollOnce(context.Background())
	if e.reads != reads || e.w.Status().State != StateBlocked {
		t.Fatalf("reads %d status %+v", e.reads, e.w.Status())
	}
}

func TestBusyOutlookKeepsTodaysCopyAndStatus(t *testing.T) {
	e := newEnv(t)
	e.meeting("a", at(10, 0), 30)
	e.poll()
	e.now = e.now.Add(2 * time.Minute)
	e.readErr = fmt.Errorf("Outlook was busy")
	cal, _ := e.w.Meetings(context.Background(), at(0, 0), at(0, 0).AddDate(0, 0, 1))
	if cal.State != myday.CalendarOK || len(cal.Meetings) != 1 {
		t.Fatalf("busy: %+v", cal)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	e.readErr = context.Canceled
	_, _ = e.w.Meetings(ctx, at(0, 0), at(0, 0).AddDate(0, 0, 1))
	if e.w.Status().State != StateWatching {
		t.Fatalf("a caller's short wait must not change the status: %+v", e.w.Status())
	}
}

func TestSettingsErrorKeepsSwitch(t *testing.T) {
	e := newEnv(t)
	e.poll()
	e.stErr = fmt.Errorf("disk busy")
	if _, on := e.w.settings(); !on {
		t.Fatal("one failed read keeps the last switch")
	}
}

func TestNoHeadsUpFromYesterdaysRead(t *testing.T) {
	e := newEnv(t)
	e.meeting("a", at(9, 30).AddDate(0, 0, 1), 30) // tomorrow
	e.poll()
	e.running = false // Outlook closed overnight
	e.now = at(9, 26).AddDate(0, 0, 1)
	e.w.Check()
	if len(e.fired) != 0 {
		t.Fatal("yesterday's copy may be stale: no heads-up from it")
	}
}

func TestOffClearsCache(t *testing.T) {
	e := newEnv(t)
	e.meeting("a", at(9, 30), 30)
	e.poll()
	e.st.Calendar.On = false
	e.w.settings()
	e.st.Calendar.On = true
	e.running = false
	e.now = at(9, 26)
	e.w.Check()
	if len(e.fired) != 0 {
		t.Fatal("switching off drops the copy")
	}
}
