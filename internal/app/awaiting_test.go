package app

import (
	"reflect"
	"testing"
	"time"

	"awesome-reminder/internal/model"
	"awesome-reminder/internal/scheduler"
)

func TestChaseTomorrowDropsCards(t *testing.T) {
	h := newHarness(t)
	putReminder(t, h, "A", "Waiting on David: confirm the go-live date", []string{"inbox"}, "")
	putReminder(t, h, "B", "call Sam", nil, "")
	it, err := h.st.Get("A")
	if err != nil {
		t.Fatal(err)
	}
	it.MailKind, it.MailKey, it.OwedTo = model.MailKindAwaiting, "<k@mycompany.test>#awaiting", "David Roe"
	if err := h.st.Put(it); err != nil {
		t.Fatal(err)
	}
	h.svc.showAlerts([]scheduler.Alert{alert("A", "a-now"), alert("B", "b-now")})
	if err := h.svc.ChaseTomorrow("A"); err != nil {
		t.Fatal(err)
	}
	if got := keys(h.svc.PendingAlerts()); !reflect.DeepEqual(got, []string{"b-now"}) {
		t.Fatalf("queue %v, want [b-now]", got)
	}
	got, _ := h.st.Get("A")
	if got.DueAt == nil || !got.DueAt.After(time.Now()) || got.Status != model.StatusOpen {
		t.Fatalf("not moved: %+v", got)
	}
	// A plain reminder is refused and keeps its card.
	if err := h.svc.ChaseTomorrow("B"); err == nil {
		t.Fatal("ChaseTomorrow of a plain reminder succeeded")
	}
	if len(h.svc.PendingAlerts()) != 1 {
		t.Fatal("failed ChaseTomorrow dropped the card")
	}
}
