package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"awesome-reminder/internal/myday"
	"awesome-reminder/internal/reply"
	"awesome-reminder/internal/scheduler"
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

func briefAlert(day string) scheduler.Alert {
	return scheduler.Alert{Key: "brief|" + day, DueAt: mydayNow, Kind: scheduler.KindBrief}
}

func TestBriefCardText(t *testing.T) {
	h := newHarnessAt(t, func() time.Time { return mydayNow })
	if _, err := h.svc.Capture("send the report at 4pm"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.CaptureReply("reply about the access request", reply.Meta{OwedTo: "Sam", Source: "Teams"}); err != nil {
		t.Fatal(err)
	}
	h.svc.showAlerts([]scheduler.Alert{briefAlert("2026-11-30")})
	cards := h.svc.PendingAlerts()
	if len(cards) != 1 || cards[0].Kind != scheduler.KindBrief || cards[0].Text != "Your day: 1 due, 1 waiting" || cards[0].ItemID != "" {
		t.Fatalf("cards %+v", cards)
	}
	if h.win.alertsShown != 1 {
		t.Fatalf("shown %d", h.win.alertsShown)
	}
}

func TestBriefEmptyNotShown(t *testing.T) {
	h := newHarnessAt(t, func() time.Time { return mydayNow })
	h.svc.showAlerts([]scheduler.Alert{briefAlert("2026-11-30")})
	if n := len(h.svc.PendingAlerts()); n != 0 || h.win.alertsShown != 0 {
		t.Fatalf("cards %d shown %d", n, h.win.alertsShown)
	}
}

// The sweep and the brief both belong to no item: neither replaces or
// blocks the other, and a newer brief replaces an older one.
func TestBriefAndSweepCoexist(t *testing.T) {
	h := newHarnessAt(t, func() time.Time { return mydayNow })
	if _, err := h.svc.Capture("send the report at 4pm"); err != nil {
		t.Fatal(err)
	}
	sweep := scheduler.Alert{Key: "sweep|2026-11-30", DueAt: mydayNow.Add(7 * time.Hour), Kind: scheduler.KindSweep, People: []string{"Sam"}}
	h.svc.showAlerts([]scheduler.Alert{sweep})
	h.svc.showAlerts([]scheduler.Alert{briefAlert("2026-11-30")})
	if got := keys(h.svc.PendingAlerts()); len(got) != 2 {
		t.Fatalf("queue %v", got)
	}
	later := briefAlert("2026-12-01")
	later.DueAt = mydayNow.Add(24 * time.Hour)
	h.svc.showAlerts([]scheduler.Alert{later})
	got := keys(h.svc.PendingAlerts())
	if len(got) != 2 || got[0] != "sweep|2026-11-30" || got[1] != "brief|2026-12-01" {
		t.Fatalf("queue %v", got)
	}
}

// waitCards polls the alert queue until cond holds (the brief is async).
func waitCards(t *testing.T, h *harness, what string, cond func([]AlertCard) bool) []AlertCard {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		cards := h.svc.PendingAlerts()
		if cond(cards) {
			return cards
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s: %+v", what, cards)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func briefWithAI(t *testing.T, summary func(ctx context.Context, lines []string) (string, error)) *harness {
	t.Helper()
	h := newHarnessAt(t, func() time.Time { return mydayNow })
	if _, err := h.svc.Capture("send the report at 4pm"); err != nil {
		t.Fatal(err)
	}
	h.svc.d.BriefSummary = summary
	oldWait, oldLate := briefWait, briefLate
	briefWait, briefLate = 200*time.Millisecond, 2*time.Second
	t.Cleanup(func() { briefWait, briefLate = oldWait, oldLate })
	return h
}

func TestBriefUsesTheDaySummary(t *testing.T) {
	var got []string
	h := briefWithAI(t, func(_ context.Context, lines []string) (string, error) {
		got = lines
		return "You have one task due at 16:00.", nil
	})
	h.svc.showAlerts([]scheduler.Alert{briefAlert("2026-11-30")})
	// Under heavy load the 200 ms wait may pass first: the summary then
	// replaces the counts, so either way the card ends with it.
	waitCards(t, h, "the summary", func(c []AlertCard) bool { return len(c) == 1 && c[0].Text == "You have one task due at 16:00." })
	// Quiet days now have gaps too: the 16:00 task holds a slot between two.
	want := []string{"now 10:00", "free: 10:00–16:00", "free: 16:30–17:30", "due 16:00: send the report"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] || got[3] != want[3] {
		t.Fatalf("lines %q", got)
	}
}

func TestBriefFallsBackToCounts(t *testing.T) {
	h := briefWithAI(t, func(context.Context, []string) (string, error) { return "", errors.New("engine stopped") })
	h.svc.showAlerts([]scheduler.Alert{briefAlert("2026-11-30")})
	cards := waitCards(t, h, "the brief", func(c []AlertCard) bool { return len(c) == 1 })
	if cards[0].Text != "Your day: 1 due" {
		t.Fatalf("text %q", cards[0].Text)
	}
}

func TestBriefLateSummaryReplacesCounts(t *testing.T) {
	release := make(chan struct{})
	h := briefWithAI(t, func(ctx context.Context, _ []string) (string, error) {
		select {
		case <-release:
			return "A late summary.", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	})
	h.svc.showAlerts([]scheduler.Alert{briefAlert("2026-11-30")})
	waitCards(t, h, "the counts after the wait", func(c []AlertCard) bool { return len(c) == 1 && c[0].Text == "Your day: 1 due" })
	close(release)
	waitCards(t, h, "the late summary", func(c []AlertCard) bool { return len(c) == 1 && c[0].Text == "A late summary." })
}

func TestBriefDoesNotHoldOtherCards(t *testing.T) {
	release := make(chan struct{})
	h := briefWithAI(t, func(ctx context.Context, _ []string) (string, error) {
		select {
		case <-release:
			return "Done.", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	})
	it, err := h.svc.Capture("call the bank at 3pm")
	if err != nil {
		t.Fatal(err)
	}
	item := scheduler.Alert{Key: it.ID + "|due", ItemID: it.ID, Text: it.Text, DueAt: *it.DueAt}
	start := time.Now()
	h.svc.showAlerts([]scheduler.Alert{briefAlert("2026-11-30"), item})
	if d := time.Since(start); d > time.Second { // store reads only; the summary would block 2 s
		t.Fatalf("showAlerts blocked for %v", d)
	}
	if got := keys(h.svc.PendingAlerts()); len(got) != 1 || got[0] != it.ID+"|due" {
		t.Fatalf("queue %v: the item's card must show at once", got)
	}
	close(release) // the brief lands next to it
	waitCards(t, h, "the brief", func(c []AlertCard) bool { return len(c) == 2 })
}

func TestBriefStopsAtShutdown(t *testing.T) {
	started := make(chan struct{})
	h := briefWithAI(t, func(ctx context.Context, _ []string) (string, error) {
		close(started)
		<-ctx.Done()
		return "", ctx.Err()
	})
	life, quit := context.WithCancel(context.Background())
	h.svc.d.Life = life
	briefWait = time.Minute // quitting comes first, whatever the load (restored by briefWithAI)
	h.svc.showAlerts([]scheduler.Alert{briefAlert("2026-11-30")})
	<-started
	quit()
	done := make(chan struct{})
	go func() { h.svc.waitBriefs(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("waitBriefs did not return after shutdown")
	}
	if n := len(h.svc.PendingAlerts()); n != 0 || h.win.alertsShown != 0 {
		t.Fatalf("a brief was shown while quitting: %d cards, %d shows", n, h.win.alertsShown)
	}
}
