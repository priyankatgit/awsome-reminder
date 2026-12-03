package app

import (
	"context"
	"testing"
	"time"

	"awesome-reminder/internal/mailwatch"
	"awesome-reminder/internal/meetwatch"
	"awesome-reminder/internal/model"
	"awesome-reminder/internal/myday"
	"awesome-reminder/internal/settings"
)

// fakeCalendar is an Outlook calendar with made-up meetings.
type fakeCalendar struct {
	running   bool
	meetings  []myday.Meeting
	displayed []string
}

func (f *fakeCalendar) Meetings(context.Context, time.Time, time.Time) ([]myday.Meeting, error) {
	if !f.running {
		return nil, mailwatch.ErrNotRunning
	}
	return f.meetings, nil
}

func (f *fakeCalendar) Display(_ context.Context, id string) error {
	if !f.running {
		return mailwatch.ErrNotRunning
	}
	f.displayed = append(f.displayed, id)
	return nil
}

func TestMeetingHeadsUpCard(t *testing.T) {
	h := newHarness(t)
	start := time.Now().Add(5 * time.Minute)
	hu := meetwatch.HeadsUp{Key: "meet|abc|1", Lead: 5 * time.Minute, Meeting: myday.Meeting{
		Key: "g|d", Subject: "Sprint review", Start: start, End: start.Add(time.Hour), Location: "Room 4",
		JoinURL: "https://teams.microsoft.com/l/meetup-join/x", EntryID: "EID1"}}
	h.svc.showMeeting(hu)
	h.svc.showMeeting(hu)
	cards := h.svc.PendingAlerts()
	if len(cards) != 1 {
		t.Fatalf("cards %+v", cards)
	}
	c := cards[0]
	if c.Kind != KindHeadsUp || c.Text != "Sprint review" || c.JoinURL == "" || c.Location != "Room 4" || c.EntryID != "EID1" || c.ItemID != "" {
		t.Fatalf("card %+v", c)
	}
	moved := hu
	moved.Key = "meet|abc|2"
	h.svc.showMeeting(moved)
	if cards := h.svc.PendingAlerts(); len(cards) != 1 || cards[0].Key != "meet|abc|2" {
		t.Fatalf("rescheduled: %+v", cards)
	}
	c = h.svc.PendingAlerts()[0]
	h.svc.DismissAlert(c.Key)
	if len(h.svc.PendingAlerts()) != 0 {
		t.Fatal("dismiss")
	}
}

func prepHeadsUp(m myday.Meeting) meetwatch.HeadsUp {
	m.Key, m.Start, m.End = "g|d", time.Now().Add(5*time.Minute), time.Now().Add(time.Hour)
	return meetwatch.HeadsUp{Key: "meet|prep|1", Lead: 5 * time.Minute, Meeting: m}
}

func TestMeetingHeadsUpPrep(t *testing.T) {
	h := newHarness(t)
	now := time.Now().UTC()
	if err := h.st.Put(model.Item{
		ID: "01PROMISE", Kind: model.KindTodo, Text: "Send Priya the deck", MailKind: "promise",
		MailTo: []string{"priya@client.com"}, Reply: true, Status: model.StatusOpen,
		CreatedAt: now, UpdatedAt: now, UpdatedBy: "test",
	}); err != nil {
		t.Fatal(err)
	}
	h.svc.showMeeting(prepHeadsUp(myday.Meeting{Subject: "Q3", Agenda: []string{"Review Q3"},
		Attendees: []myday.Attendee{{Name: "Priya Shah", Addr: "priya@client.com"}}}))
	cards := h.svc.PendingAlerts()
	if len(cards) != 1 || cards[0].Prep == nil {
		t.Fatalf("cards %+v", cards)
	}
	p := cards[0].Prep
	if len(p.People) != 1 || p.People[0] != "Priya" || len(p.Agenda) != 1 || p.Agenda[0] != "Review Q3" ||
		len(p.Open) != 1 || p.Open[0].ID != "01PROMISE" || p.Open[0].Kind != "promise" {
		t.Fatalf("prep %+v", p)
	}
}

func TestMeetingHeadsUpNoPrep(t *testing.T) {
	h := newHarness(t)
	h.svc.showMeeting(prepHeadsUp(myday.Meeting{Subject: "Focus"}))
	cards := h.svc.PendingAlerts()
	if len(cards) != 1 || cards[0].Prep != nil {
		t.Fatalf("cards %+v", cards)
	}
}

func TestMeetingHeadsUpPrepStoreError(t *testing.T) {
	h := newHarness(t)
	h.st.Close()
	h.svc.showMeeting(prepHeadsUp(myday.Meeting{Subject: "Q3",
		Attendees: []myday.Attendee{{Name: "Priya Shah", Addr: "priya@client.com"}}}))
	cards := h.svc.PendingAlerts()
	if len(cards) != 1 || cards[0].Prep != nil {
		t.Fatalf("cards %+v", cards)
	}
}

func TestCalendarServiceSettingsAndOpen(t *testing.T) {
	h := newHarness(t)
	f := &fakeCalendar{running: true}
	cs := newCalendarService(h.svc.d.Core, h.svc, f, nil)
	got, err := cs.SaveSettings(settings.Calendar{On: true, HeadsUp: 10 * time.Minute, SkipSolo: false, MorningBrief: false, MyDayMorning: true})
	if err != nil || !got.On || got.HeadsUp != 10*time.Minute {
		t.Fatalf("got %+v err %v", got, err)
	}
	if _, err := cs.SaveSettings(settings.Calendar{HeadsUp: 7 * time.Minute}); err == nil {
		t.Fatal("7 minutes is not an option")
	}
	if appRules(h.svc.d.Core).Brief {
		t.Fatal("the morning brief follows the setting")
	}
	if err := cs.OpenMeeting("EID1"); err != nil || len(f.displayed) != 1 {
		t.Fatalf("open %v %v", err, f.displayed)
	}
	f.running = false
	if err := cs.OpenMeeting("EID1"); err == nil || err.Error() != "Open Outlook (classic) first" {
		t.Fatalf("closed: %v", err)
	}
	if cs.OpenMeeting("") == nil {
		t.Fatal("no entry ID")
	}
}

func TestMyDayUsesCalendar(t *testing.T) {
	h := newHarness(t)
	now := time.Now()
	f := &fakeCalendar{running: true, meetings: []myday.Meeting{{Key: "g|d", Subject: "Standup", Start: now.Add(time.Hour), End: now.Add(2 * time.Hour)}}}
	cs := newCalendarService(h.svc.d.Core, h.svc, f, nil)
	h.svc.d.Meetings = cs.w
	d, err := h.svc.MyDay()
	if err != nil || d.Calendar != myday.CalendarOff {
		t.Fatalf("off: %v %v", d.Calendar, err)
	}
	if _, err := cs.SaveSettings(settings.Calendar{On: true, HeadsUp: 5 * time.Minute, SkipSolo: true, MorningBrief: true, MyDayMorning: true}); err != nil {
		t.Fatal(err)
	}
	d, _ = h.svc.MyDay()
	if d.Calendar != myday.CalendarOK || len(d.Meetings) != 1 && now.Add(time.Hour).Day() == now.Day() {
		t.Fatalf("on: %v %+v", d.Calendar, d.Meetings)
	}
}
