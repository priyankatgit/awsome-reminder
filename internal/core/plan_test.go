package core

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"awesome-reminder/internal/model"
)

// planNow is Monday 30 Nov 2026 10:12 (UTC is the local zone here).
var planNow = time.Date(2026, 11, 30, 10, 12, 0, 0, time.UTC)

func newPlanEnv(t *testing.T, now time.Time) *env {
	t.Helper()
	e := newEnv(t)
	e.now = now
	e.c = New(e.st, func() time.Time { return e.now }, time.UTC)
	return e
}

// planSeed stores it as given, filling an ID, open status, its kind and a
// creation time an hour before now when unset.
func planSeed(t *testing.T, e *env, it model.Item) model.Item {
	t.Helper()
	if it.ID == "" {
		it.ID = ulid.Make().String()
	}
	if it.Status == "" {
		it.Status = model.StatusOpen
	}
	if it.Kind == "" {
		it.Kind = kindFor(it.DueAt)
	}
	if it.CreatedAt.IsZero() {
		it.CreatedAt = e.now.Add(-time.Hour)
	}
	if it.UpdatedAt.IsZero() {
		it.UpdatedAt = it.CreatedAt
	}
	if it.Tags == nil {
		it.Tags = []string{inboxTag}
	}
	it.TZ = "UTC"
	if err := e.st.Put(it); err != nil {
		t.Fatal(err)
	}
	return it
}

func planTP(y int, m time.Month, d, h, min int) *time.Time {
	t := time.Date(y, m, d, h, min, 0, 0, time.UTC)
	return &t
}

func planGet(t *testing.T, e *env, id string) model.Item {
	t.Helper()
	it, err := e.st.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return it
}

func TestPlanAtSetsTime(t *testing.T) {
	e := newPlanEnv(t, planNow)
	it := planSeed(t, e, model.Item{Text: "write the SOW"})
	at := *planTP(2026, 11, 30, 14, 0)
	before, err := e.c.PlanAt(it.ID, at)
	if err != nil {
		t.Fatal(err)
	}
	if before.ID != it.ID || before.DueAt != nil || before.SnoozeUntil != nil {
		t.Fatalf("before = %+v", before)
	}
	got := planGet(t, e, it.ID)
	if !equalTime(got.DueAt, &at) || got.Kind != model.KindReminder || got.SnoozeUntil != nil {
		t.Fatalf("got due %v kind %s snooze %v", got.DueAt, got.Kind, got.SnoozeUntil)
	}
}

func TestPlanAtOverdueMovesLater(t *testing.T) {
	e := newPlanEnv(t, planNow)
	it := planSeed(t, e, model.Item{Text: "call", DueAt: planTP(2026, 11, 30, 8, 0)})
	at := *planTP(2026, 11, 30, 14, 0)
	before, err := e.c.PlanAt(it.ID, at)
	if err != nil {
		t.Fatal(err)
	}
	if !equalTime(before.DueAt, it.DueAt) {
		t.Fatalf("before = %+v", before)
	}
	got := planGet(t, e, it.ID)
	if !equalTime(got.DueAt, &at) || got.SnoozeUntil != nil {
		t.Fatalf("got due %v snooze %v", got.DueAt, got.SnoozeUntil)
	}
}

func TestPlanAtDueLaterTodayKeepsDeadline(t *testing.T) {
	e := newPlanEnv(t, planNow)
	it := planSeed(t, e, model.Item{Text: "report", DueAt: planTP(2026, 11, 30, 17, 0)})
	at := *planTP(2026, 11, 30, 14, 0)
	if _, err := e.c.PlanAt(it.ID, at); err != nil {
		t.Fatal(err)
	}
	got := planGet(t, e, it.ID)
	if !equalTime(got.DueAt, it.DueAt) || !equalTime(got.SnoozeUntil, &at) || got.Kind != model.KindReminder {
		t.Fatalf("got due %v snooze %v kind %s", got.DueAt, got.SnoozeUntil, got.Kind)
	}
}

func TestPlanAtLaterDeadlineOtherDay(t *testing.T) {
	e := newPlanEnv(t, planNow)
	it := planSeed(t, e, model.Item{Text: "deck", DueAt: planTP(2026, 12, 4, 17, 0)})
	_, err := e.c.PlanAt(it.ID, *planTP(2026, 11, 30, 14, 0))
	if !errors.Is(err, ErrLaterDeadline) {
		t.Fatalf("err = %v, want ErrLaterDeadline", err)
	}
	got := planGet(t, e, it.ID)
	if !equalTime(got.DueAt, it.DueAt) || got.SnoozeUntil != nil || !got.UpdatedAt.Equal(it.UpdatedAt) {
		t.Fatalf("changed: %+v", got)
	}
}

func TestPlanAtRefusesNotesRepliesAndMailKinds(t *testing.T) {
	e := newPlanEnv(t, planNow)
	at := *planTP(2026, 11, 30, 14, 0)
	note := planSeed(t, e, model.Item{Text: "idea", Kind: model.KindNote})
	reply := planSeed(t, e, model.Item{Text: "answer Sam", Reply: true, OwedTo: "Sam"})
	awaiting := planSeed(t, e, model.Item{Text: "Acme to send specs", MailKind: "awaiting", DueAt: planTP(2026, 11, 30, 9, 0)})
	done := planSeed(t, e, model.Item{Text: "old", Status: model.StatusDone, DoneAt: planTP(2026, 11, 29, 9, 0)})
	for _, c := range []struct {
		name string
		id   string
		want error
	}{
		{"note", note.ID, ErrNotATask},
		{"reply", reply.ID, ErrNotPlannable},
		{"awaiting", awaiting.ID, ErrNotPlannable},
		{"done", done.ID, ErrNotATask},
	} {
		if _, err := e.c.PlanAt(c.id, at); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
	}
	if got := planGet(t, e, awaiting.ID); !equalTime(got.DueAt, awaiting.DueAt) || got.SnoozeUntil != nil {
		t.Fatalf("awaiting changed: %+v", got)
	}
}

func TestPlanAtRecurringKeepsRule(t *testing.T) {
	e := newPlanEnv(t, planNow)
	it := planSeed(t, e, model.Item{Text: "inbox zero", DueAt: planTP(2026, 11, 30, 8, 0), RRule: "FREQ=DAILY"})
	at := *planTP(2026, 11, 30, 14, 0)
	if _, err := e.c.PlanAt(it.ID, at); err != nil {
		t.Fatal(err)
	}
	got := planGet(t, e, it.ID)
	if got.RRule != "FREQ=DAILY" || !equalTime(got.DueAt, it.DueAt) || !equalTime(got.SnoozeUntil, &at) {
		t.Fatalf("got rule %q due %v snooze %v", got.RRule, got.DueAt, got.SnoozeUntil)
	}
}

func TestRestoreTimesUndoesPlan(t *testing.T) {
	e := newPlanEnv(t, planNow)
	todo := planSeed(t, e, model.Item{Text: "write the SOW"})
	later := planSeed(t, e, model.Item{Text: "report", DueAt: planTP(2026, 11, 30, 17, 0), SnoozeUntil: planTP(2026, 11, 30, 11, 0)})
	at := *planTP(2026, 11, 30, 14, 0)
	var ts []Times
	for _, id := range []string{todo.ID, later.ID} {
		b, err := e.c.PlanAt(id, at)
		if err != nil {
			t.Fatal(err)
		}
		ts = append(ts, b)
	}
	notified := 0
	e.c.OnChange(func() { notified++ })
	ts = append(ts, Times{ID: ulid.Make().String()}) // missing: skipped
	if err := e.c.RestoreTimes(ts); err != nil {
		t.Fatal(err)
	}
	if notified != 1 {
		t.Fatalf("notified %d times, want 1", notified)
	}
	for _, want := range []model.Item{todo, later} {
		got := planGet(t, e, want.ID)
		if !equalTime(got.DueAt, want.DueAt) || !equalTime(got.SnoozeUntil, want.SnoozeUntil) || got.Kind != want.Kind {
			t.Errorf("%s: got due %v snooze %v kind %s, want %v %v %s", want.Text,
				got.DueAt, got.SnoozeUntil, got.Kind, want.DueAt, want.SnoozeUntil, want.Kind)
		}
	}
}

func TestMoveToTomorrowKeepsClock(t *testing.T) {
	e := newPlanEnv(t, planNow)
	due := planSeed(t, e, model.Item{Text: "call", DueAt: planTP(2026, 11, 30, 15, 0), SnoozeUntil: planTP(2026, 11, 30, 11, 0)})
	todo := planSeed(t, e, model.Item{Text: "write the SOW"})
	reply := planSeed(t, e, model.Item{Text: "answer Sam", Reply: true, OwedTo: "Sam", DueAt: planTP(2026, 11, 30, 9, 0)})
	notified := 0
	e.c.OnChange(func() { notified++ })
	before, err := e.c.MoveToTomorrow([]string{due.ID, todo.ID, reply.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != 2 || before[0].ID != due.ID || before[1].ID != todo.ID ||
		!equalTime(before[0].DueAt, due.DueAt) || !equalTime(before[0].SnoozeUntil, due.SnoozeUntil) {
		t.Fatalf("before = %+v", before)
	}
	if notified != 1 {
		t.Fatalf("notified %d times, want 1", notified)
	}
	if got := planGet(t, e, due.ID); !equalTime(got.DueAt, planTP(2026, 12, 1, 15, 0)) || got.SnoozeUntil != nil {
		t.Errorf("due: got %v snooze %v", got.DueAt, got.SnoozeUntil)
	}
	if got := planGet(t, e, todo.ID); !equalTime(got.DueAt, planTP(2026, 12, 1, 9, 0)) || got.Kind != model.KindReminder {
		t.Errorf("todo: got %v kind %s", got.DueAt, got.Kind)
	}
	if got := planGet(t, e, reply.ID); !equalTime(got.DueAt, reply.DueAt) || !got.UpdatedAt.Equal(reply.UpdatedAt) {
		t.Errorf("reply changed: %+v", got)
	}
}

func TestMoveToTomorrowSkipsWeekend(t *testing.T) {
	e := newPlanEnv(t, time.Date(2026, 12, 4, 17, 40, 0, 0, time.UTC)) // Friday
	it := planSeed(t, e, model.Item{Text: "call", DueAt: planTP(2026, 12, 4, 11, 0)})
	if _, err := e.c.MoveToTomorrow([]string{it.ID}); err != nil {
		t.Fatal(err)
	}
	if got := planGet(t, e, it.ID); !equalTime(got.DueAt, planTP(2026, 12, 7, 11, 0)) {
		t.Fatalf("got %v, want Mon 7 Dec 11:00", got.DueAt)
	}
}

func TestMoveToTomorrowRecurringSkipsToNext(t *testing.T) {
	e := newPlanEnv(t, planNow)
	it := planSeed(t, e, model.Item{Text: "inbox zero", DueAt: planTP(2026, 11, 30, 8, 0), RRule: "FREQ=DAILY"})
	if _, err := e.c.MoveToTomorrow([]string{it.ID}); err != nil {
		t.Fatal(err)
	}
	got := planGet(t, e, it.ID)
	if !equalTime(got.DueAt, planTP(2026, 12, 1, 8, 0)) || got.RRule != "FREQ=DAILY" ||
		got.Status != model.StatusOpen || got.DoneAt != nil {
		t.Fatalf("got due %v rule %q status %s doneAt %v", got.DueAt, got.RRule, got.Status, got.DoneAt)
	}
}

func TestWrapUpCountsAndCaps(t *testing.T) {
	e := newPlanEnv(t, time.Date(2026, 11, 30, 17, 30, 0, 0, time.UTC))
	planSeed(t, e, model.Item{Text: "shipped", Status: model.StatusDone, DoneAt: planTP(2026, 11, 30, 11, 0)})
	planSeed(t, e, model.Item{Text: "standup notes", DueAt: planTP(2026, 12, 7, 8, 0), RRule: "FREQ=WEEKLY", DoneAt: planTP(2026, 11, 30, 8, 30)})
	planSeed(t, e, model.Item{Text: "jotted", Kind: model.KindNote, Status: model.StatusDone, DoneAt: planTP(2026, 11, 30, 12, 0)})
	planSeed(t, e, model.Item{Text: "yesterday", Status: model.StatusDone, DoneAt: planTP(2026, 11, 29, 16, 0)})
	// Seven leftovers, created in an order different from their due times.
	var left []model.Item
	for i, h := range []int{16, 9, 12, 7, 15, 10, 11} {
		left = append(left, planSeed(t, e, model.Item{Text: "task", DueAt: planTP(2026, 11, 30, h, 0),
			CreatedAt: e.now.Add(-time.Duration(10-i) * time.Hour)}))
	}
	planSeed(t, e, model.Item{Text: "overdue", DueAt: planTP(2026, 11, 27, 9, 0), Status: model.StatusDone, DoneAt: planTP(2026, 11, 28, 9, 0)})
	planSeed(t, e, model.Item{Text: "tomorrow", DueAt: planTP(2026, 12, 1, 10, 0)})
	planSeed(t, e, model.Item{Text: "undated"})
	planSeed(t, e, model.Item{Text: "answer Sam", Reply: true, OwedTo: "Sam", CreatedAt: e.now.Add(-2 * time.Hour)})
	planSeed(t, e, model.Item{Text: "answer Priya", Reply: true, OwedTo: "Priya", CreatedAt: e.now.Add(-5 * time.Hour)})

	w, err := e.c.WrapUp(e.now)
	if err != nil {
		t.Fatal(err)
	}
	if w.Done != 2 {
		t.Errorf("Done = %d, want 2", w.Done)
	}
	// Oldest effective time first: 07, 09, 10, 11, 12; 15 and 16 are more.
	wantIDs := []string{left[3].ID, left[1].ID, left[5].ID, left[6].ID, left[2].ID}
	var gotIDs []string
	for _, l := range w.Left {
		gotIDs = append(gotIDs, l.ID)
		if l.Text != "task" {
			t.Errorf("line text %q", l.Text)
		}
	}
	if len(w.LeftIDs) != 7 || !reflect.DeepEqual(w.LeftIDs[:5], wantIDs) {
		t.Errorf("LeftIDs = %v, want all 7 with %v first", w.LeftIDs, wantIDs)
	}
	if !reflect.DeepEqual(gotIDs, wantIDs) || w.LeftMore != 2 {
		t.Errorf("Left = %v more %d, want %v more 2", gotIDs, w.LeftMore, wantIDs)
	}
	if !reflect.DeepEqual(w.People, []string{"Priya", "Sam"}) {
		t.Errorf("People = %v", w.People)
	}
	if !w.NextDay.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) || w.NextDue != 1 {
		t.Errorf("NextDay %v NextDue %d, want Tue 1 Dec and 1", w.NextDay, w.NextDue)
	}
	if w.Tomorrow != "" {
		t.Errorf("Tomorrow = %q, want empty (the app fills it)", w.Tomorrow)
	}
}

func TestWrapUpExcludesMailKinds(t *testing.T) {
	e := newPlanEnv(t, time.Date(2026, 11, 30, 17, 30, 0, 0, time.UTC))
	planSeed(t, e, model.Item{Text: "Acme to send specs", MailKind: "awaiting", DueAt: planTP(2026, 11, 30, 9, 0)})
	w, err := e.c.WrapUp(e.now)
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Left) != 0 || w.LeftMore != 0 || w.Left == nil || w.People == nil {
		t.Fatalf("wrap = %+v", w)
	}
}

func TestLaterDeadlineSnoozedTonightIsNotLeftover(t *testing.T) {
	e := newPlanEnv(t, time.Date(2026, 11, 30, 17, 30, 0, 0, time.UTC))
	// Due next Wednesday, snoozed to tonight: its effective time is today,
	// but its deadline is not.
	it := planSeed(t, e, model.Item{Text: "deck", DueAt: planTP(2026, 12, 9, 17, 0), SnoozeUntil: planTP(2026, 11, 30, 20, 0)})
	w, err := e.c.WrapUp(e.now)
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Left) != 0 || w.LeftMore != 0 {
		t.Fatalf("Left = %+v more %d, want none", w.Left, w.LeftMore)
	}
	moved, err := e.c.MoveToTomorrow([]string{it.ID})
	if err != nil {
		t.Fatal(err)
	}
	got := planGet(t, e, it.ID)
	if len(moved) != 0 || !equalTime(got.DueAt, it.DueAt) || !equalTime(got.SnoozeUntil, it.SnoozeUntil) {
		t.Fatalf("moved %+v; got due %v snooze %v", moved, got.DueAt, got.SnoozeUntil)
	}
}

func TestDoneSinceSkipsMailClosesAndDrops(t *testing.T) {
	e := newPlanEnv(t, planNow)
	at := planTP(2026, 11, 30, 9, 0)
	keep := planSeed(t, e, model.Item{Text: "shipped", Status: model.StatusDone, DoneAt: at})
	promise := planSeed(t, e, model.Item{Text: "send deck", MailKind: "promise", Status: model.StatusDone, DoneAt: at})
	replied := planSeed(t, e, model.Item{Text: "answer Sam", Reply: true, Status: model.StatusDone, ReplyOutcome: model.ReplyReplied, DoneAt: at})
	planSeed(t, e, model.Item{Text: "Acme specs", MailKind: "awaiting", Status: model.StatusDone, DoneAt: at})
	planSeed(t, e, model.Item{Text: "answer Priya", Reply: true, Status: model.StatusDone, ReplyOutcome: model.ReplyDropped, DoneAt: at})
	got, err := e.c.DoneSince(time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, it := range got {
		ids[it.ID] = true
	}
	if len(got) != 3 || !ids[keep.ID] || !ids[promise.ID] || !ids[replied.ID] {
		t.Fatalf("DoneSince = %+v, want the task, the promise and the replied reply", got)
	}
}

func TestDoneSinceStopsAtOlder(t *testing.T) {
	e := newPlanEnv(t, planNow)
	today := planSeed(t, e, model.Item{Text: "shipped", Status: model.StatusDone, DoneAt: planTP(2026, 11, 30, 9, 0)})
	planSeed(t, e, model.Item{Text: "old", Status: model.StatusDone, DoneAt: planTP(2026, 11, 29, 9, 0)})
	planSeed(t, e, model.Item{Text: "older", Status: model.StatusDone, DoneAt: planTP(2026, 11, 2, 9, 0)})
	got, err := e.c.DoneSince(time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != today.ID {
		t.Fatalf("DoneSince = %+v, want only today's", got)
	}
}
