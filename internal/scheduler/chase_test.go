package scheduler

import (
	"strconv"
	"testing"
	"time"

	"awesome-reminder/internal/model"
)

func awaiting(id string, due, created time.Time) model.Item {
	it := rem(id, due, created)
	it.Text = "Waiting on Priya: the signed contract"
	it.MailKind = model.MailKindAwaiting
	return it
}

func TestChaseOneAlert(t *testing.T) {
	created := t0.Add(-72 * time.Hour)
	due := t0.Add(3 * time.Hour)
	it := awaiting("a", due, created)
	// Rules with leads, work days and a sweep on: still exactly one alert.
	r := Rules{Leads: leads, Sweep: true, DefaultTime: "09:00", EndOfDay: "17:30", Loc: time.UTC}

	// Before the chase time only the at-time alert is planned.
	fire, cov, next := Plan([]model.Item{it}, r, t0, none)
	if len(fire) != 0 || len(cov) != 0 || !next.Equal(due) {
		t.Fatalf("before due: fire=%v cov=%v next=%v", fire, cov, next)
	}

	now := due.Add(time.Minute)
	fire, cov, _ = Plan([]model.Item{it}, r, now, none)
	if len(fire) != 1 || len(cov) != 1 {
		t.Fatalf("at due: fire=%+v cov=%v", fire, cov)
	}
	want := "a|" + strconv.FormatInt(due.Unix(), 10) + "|0"
	a := fire[0]
	if a.Key != want || cov[0] != want || a.Kind != KindChase || a.Lead != 0 {
		t.Fatalf("alert=%+v cov=%v", a, cov)
	}
	if a.Text != "Chase Priya: the signed contract" || !a.WaitingSince.Equal(created) {
		t.Fatalf("text/since: %+v", a)
	}

	// Once notified nothing more fires for days: no nudges, no sweep.
	seen := func(k string) bool { return k == want }
	for _, d := range []time.Duration{time.Hour, 24 * time.Hour, 5 * 24 * time.Hour} {
		fire, cov, next = Plan([]model.Item{it}, r, now.Add(d), seen)
		// The only wake left is the daily end-of-day wrap (17:30), never the item.
		if len(fire) != 0 || len(cov) != 0 || !(next.IsZero() || (next.Hour() == 17 && next.Minute() == 30)) {
			t.Fatalf("after %v: fire=%+v cov=%v next=%v", d, fire, cov, next)
		}
	}

	// A moved chase time gives one new alert.
	moved := it
	d2 := due.Add(24 * time.Hour)
	moved.DueAt = &d2
	fire, _, _ = Plan([]model.Item{moved}, r, d2.Add(time.Minute), seen)
	if len(fire) != 1 || fire[0].Key != "a|"+strconv.FormatInt(d2.Unix(), 10)+"|0" {
		t.Fatalf("moved: %+v", fire)
	}
}

func TestChaseWaitingSinceIsTheClockRestart(t *testing.T) {
	due := t0.Add(-time.Minute)
	wrote := t0.Add(-24 * time.Hour)
	it := awaiting("a", due, t0.Add(-96*time.Hour))
	it.MailWroteSince = &wrote
	fire, _, _ := Plan([]model.Item{it}, rules, t0, none)
	if len(fire) != 1 || !fire[0].WaitingSince.Equal(wrote) {
		t.Fatalf("got %+v", fire)
	}
}

func TestChaseSnoozeIsAChaseCard(t *testing.T) {
	created := t0.Add(-72 * time.Hour)
	it := awaiting("a", t0.Add(-time.Hour), created)
	until := t0.Add(-5 * time.Minute)
	it.SnoozeUntil = &until
	fire, _, _ := Plan([]model.Item{it}, rules, t0, none)
	if len(fire) != 1 || !fire[0].Snooze || fire[0].Kind != KindChase ||
		fire[0].Text != "Chase Priya: the signed contract" || !fire[0].WaitingSince.Equal(created) {
		t.Fatalf("got %+v", fire)
	}
}
