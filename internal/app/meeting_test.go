package app

import (
	"testing"
	"time"

	"awesome-reminder/internal/core"
	"awesome-reminder/internal/meeting"
	"awesome-reminder/internal/myday"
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
	id, err := items.AddMeetingTask("01JD00000000000000000000S1", "Meeting: Teams call (Tue 1 Dec, 11:30)", []string{"meeting"}, nil, "_Transcribing… 0%_")
	if err != nil {
		t.Fatal(err)
	}
	if d, ok, err := items.Description(id); !ok || err != nil || d != "_Transcribing… 0%_" {
		t.Fatalf("%q %v %v", d, ok, err)
	}
	c.Delete(id)
	if _, ok, err := items.Description(id); ok || err != nil {
		t.Fatal("a deleted task still counts")
	}
}

func TestCurrentMeeting(t *testing.T) {
	now := time.Date(2026, 12, 1, 11, 32, 0, 0, time.Local)
	at := func(h, m int) time.Time { return time.Date(2026, 12, 1, h, m, 0, 0, time.Local) }
	ms := []myday.Meeting{
		{Subject: "All day", Start: at(0, 0), End: at(23, 59), AllDay: true},
		{Subject: "Earlier", Start: at(10, 0), End: at(11, 0)},
		{Subject: "Room booking", Start: at(11, 0), End: at(12, 0)},
		{Subject: "Standup", Start: at(11, 30), End: at(11, 45), JoinURL: "https://teams.microsoft.com/l/meetup-join/x"},
		{Subject: "Later", Start: at(14, 0), End: at(15, 0)},
	}
	if m, ok := currentMeeting(ms, now); !ok || m.Subject != "Standup" {
		t.Fatalf("%+v %v", m, ok)
	}
	if m, ok := currentMeeting(ms[:3], now); !ok || m.Subject != "Room booking" {
		t.Fatalf("%+v %v", m, ok)
	}
	if _, ok := currentMeeting(ms[4:], now); ok {
		t.Fatal("a meeting 2 h away matched")
	}
}

func TestMeetingTimesUseEndOfDay(t *testing.T) {
	st, _ := store.Open(":memory:")
	defer st.Close()
	c := core.New(st, time.Now, time.Local)
	s, _ := c.Settings()
	s.EndOfDay = "18:30"
	if _, err := c.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	cfg := meetingTimes(c)()
	if cfg.EndOfDay.Hour != 18 || cfg.EndOfDay.Minute != 30 || cfg.DefaultTime != cfg.EndOfDay || cfg.Loc == nil {
		t.Fatalf("%+v", cfg)
	}
}

func TestMeetingCardPhases(t *testing.T) {
	h := newHarness(t)
	var events []string
	ui := meetingUI{svc: h.svc, emit: func(name string, _ any) { events = append(events, name) }, changed: func() {}}
	s := meeting.Session{ID: "S1", Subject: "Teams call", Start: time.Now(), Phase: meeting.PhaseRecording}
	ui.Live(s)
	s.Phase = meeting.PhaseLive
	ui.Live(s) // the first live line: the same card, now "live"
	cards := h.svc.PendingAlerts()
	if len(cards) != 1 || cards[0].Phase != meeting.PhaseLive {
		t.Fatalf("live card %+v", cards)
	}
	ui.LiveLine("S1", meeting.Line{Who: meeting.WhoOthers, Text: "hi"})
	if len(events) != 1 || events[0] != EventMeetingLive {
		t.Fatalf("events %v", events)
	}
	ui.Unlive("S1")
	s.Phase = meeting.PhaseTranscribing
	ui.Transcribing(s)
	h.svc.setMeetingProgress("S1", 40)
	cards = h.svc.PendingAlerts()
	if len(cards) != 1 || cards[0].Kind != KindMeetingDone || cards[0].Progress != 40 {
		t.Fatalf("after the call %+v", cards)
	}
	h.svc.dropMeetingCard(KindMeetingDone + ":S1") // filed
	if n := len(h.svc.PendingAlerts()); n != 0 {
		t.Fatalf("%d card(s) left", n)
	}
}
