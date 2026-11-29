package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"awesome-reminder/internal/myday"
)

type fakeMeetings struct {
	cal      myday.Calendar
	err      error
	from, to time.Time
}

func (f *fakeMeetings) Meetings(_ context.Context, from, to time.Time) (myday.Calendar, error) {
	f.from, f.to = from, to
	return f.cal, f.err
}

// Monday 30 Nov 2026, 10:00 UTC (the harness core runs in UTC).
var mydayNow = time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)

func TestMyDayNotConnected(t *testing.T) {
	h := newHarnessAt(t, func() time.Time { return mydayNow })
	if _, err := h.svc.Capture("pay the invoice at 3pm"); err != nil {
		t.Fatal(err)
	}
	d, err := h.svc.MyDay()
	if err != nil {
		t.Fatal(err)
	}
	if d.Calendar != myday.CalendarNotConnected || len(d.Due) != 1 || d.Counts.Due != 1 {
		t.Fatalf("got %+v", d)
	}
}

func TestMyDayUsesSource(t *testing.T) {
	h := newHarnessAt(t, func() time.Time { return mydayNow })
	m := myday.Meeting{Key: "k1", Subject: "Standup", Start: mydayNow.Add(time.Hour), End: mydayNow.Add(90 * time.Minute)}
	src := &fakeMeetings{cal: myday.Calendar{State: myday.CalendarOK, Meetings: []myday.Meeting{m}}}
	h.svc.d.Meetings = src
	d, err := h.svc.MyDay()
	if err != nil {
		t.Fatal(err)
	}
	if d.Calendar != myday.CalendarOK || len(d.Meetings) != 1 || d.Counts.Meetings != 1 {
		t.Fatalf("got %+v", d)
	}
	wantFrom := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	if !src.from.Equal(wantFrom) || !src.to.Equal(wantFrom.AddDate(0, 0, 1)) {
		t.Fatalf("asked for %v to %v", src.from, src.to)
	}
}

func TestMyDaySourceError(t *testing.T) {
	h := newHarnessAt(t, func() time.Time { return mydayNow })
	h.svc.d.Meetings = &fakeMeetings{err: errors.New("COM unavailable")}
	d, err := h.svc.MyDay()
	if err != nil {
		t.Fatal(err)
	}
	if d.Calendar != myday.CalendarOutlookClosed || d.Meetings == nil || len(d.Meetings) != 0 {
		t.Fatalf("got %+v", d)
	}
}

func TestOpenMyDay(t *testing.T) {
	h := newHarness(t)
	h.svc.OpenMyDay()
	if len(h.win.opened) != 1 || h.win.opened[0] != MyDayFocus {
		t.Fatalf("opened %v", h.win.opened)
	}
}
