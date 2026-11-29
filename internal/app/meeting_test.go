package app

import (
	"testing"
	"time"

	"awesome-reminder/internal/core"
	"awesome-reminder/internal/meeting"
	"awesome-reminder/internal/store"
)

func TestMeetingCardsQueue(t *testing.T) {
	h := newHarness(t)
	ui := meetingUI{svc: h.svc, emit: func(string, any) {}, changed: func() {}}
	s := meeting.Session{ID: "S1", Subject: "Teams call", Start: time.Now()}
	ui.Ask(s)
	ui.Ask(s) // a repeat replaces, never doubles
	cards := h.svc.PendingAlerts()
	if len(cards) != 1 || cards[0].Kind != KindMeetingAsk || cards[0].Meeting != "S1" || cards[0].Text != "Teams call" || cards[0].ItemID != "" {
		t.Fatalf("ask cards %+v", cards)
	}
	ui.Unask("S1")
	ui.Live(s)
	cards = h.svc.PendingAlerts()
	if len(cards) != 1 || cards[0].Kind != KindMeetingLive || cards[0].Key != "meeting-live:S1" {
		t.Fatalf("live cards %+v", cards)
	}
	h.svc.DismissAlert(cards[0].Key) // × only hides it
	ui.Unlive("S1")                  // no card left: nothing to do
	if n := len(h.svc.PendingAlerts()); n != 0 {
		t.Fatalf("%d card(s) left", n)
	}
	if h.win.alertsShown == 0 || h.win.alertsHidden == 0 {
		t.Fatalf("window shown %d hidden %d", h.win.alertsShown, h.win.alertsHidden)
	}
}

func TestMeetingDue(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local)
	c := core.New(st, func() time.Time { return now }, time.Local)
	s, _ := c.Settings()
	s.EndOfDay = "18:00"
	if _, err := c.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	due := meetingDue(c)
	if d := due(now.Add(-time.Hour)); !d.Equal(time.Date(2026, 12, 1, 18, 0, 0, 0, time.Local)) {
		t.Fatalf("today %v", d)
	}
	now = time.Date(2026, 12, 1, 19, 0, 0, 0, time.Local)
	if d := due(now); !d.Equal(time.Date(2026, 12, 2, 18, 0, 0, 0, time.Local)) {
		t.Fatalf("after end of day %v", d)
	}
}

func TestMeetingItemsDescription(t *testing.T) {
	st, _ := store.Open(":memory:")
	defer st.Close()
	c := core.New(st, time.Now, time.Local)
	items := meetingItems{c}
	id, err := items.AddMeetingTask("Meeting: Teams call (Tue 1 Dec, 11:30)", []string{"meeting"}, nil, "_Transcribing… 0%_")
	if err != nil {
		t.Fatal(err)
	}
	if d, ok := items.Description(id); !ok || d != "_Transcribing… 0%_" {
		t.Fatalf("%q %v", d, ok)
	}
	c.Delete(id)
	if _, ok := items.Description(id); ok {
		t.Fatal("a deleted task still counts")
	}
}
