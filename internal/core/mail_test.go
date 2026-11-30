package core

import (
	"slices"
	"strings"
	"testing"
	"time"

	"awesome-reminder/internal/mailwatch"
	"awesome-reminder/internal/model"
	"awesome-reminder/internal/scheduler"
	"awesome-reminder/internal/settings"
)

// Made-up fixtures only.
func capture(key, subject string, recv time.Time) mailwatch.Capture {
	return mailwatch.Capture{
		Header: mailwatch.Header{EntryID: "EID-" + key, MessageID: "<" + key + "@client-a.com>", ConversationID: "CONV-" + key,
			Received: recv, Subject: subject, SenderName: "Ana Diaz", SenderAddr: "Ana@Client-A.com"},
		Details: mailwatch.Details{To: []string{"me@mycompany.test"}, Preview: "Could you look at the draft?"},
	}
}

func TestMailItemIDStable(t *testing.T) {
	a, b := MailItemID("<x@client-a.com>"), MailItemID("<x@client-a.com>")
	if a != b || len(a) != 26 || !attachmentIDRe.MatchString(a) || a == MailItemID("<y@client-a.com>") {
		t.Fatalf("ids %q %q", a, b)
	}
}

func TestCreateMailFields(t *testing.T) {
	e := newEnv(t)
	recv := e.now.Add(-5 * time.Hour)
	it, created, err := e.c.CreateMail(capture("k1", `Re: "draft" #x tomorrow 9am`, recv), false)
	if err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	got, _ := e.c.Item(it.ID)
	if got.Text != "Reply to Ana Diaz: Re: ”draft” #x tomorrow 9am" {
		t.Fatalf("text %q", got.Text)
	}
	if got.Kind != model.KindTodo || got.DueAt != nil || !slices.Equal(got.Tags, []string{"inbox"}) {
		t.Fatalf("not parsed literally: %+v", got)
	}
	if !got.Reply || got.OwedTo != "Ana Diaz" || got.Source != "Outlook" || !got.CreatedAt.Equal(recv.UTC()) {
		t.Fatalf("reply fields: %+v", got)
	}
	if got.MailKey != "<k1@client-a.com>" || got.MailFrom != "ana@client-a.com" || got.MailEntryID != "EID-k1" || got.MailConversation != "CONV-k1" {
		t.Fatalf("mail fields: %+v", got)
	}
	if !strings.HasPrefix(got.Description, "From ana@client-a.com · received ") || !strings.Contains(got.Description, "> Could you look at the draft?") {
		t.Fatalf("description %q", got.Description)
	}
	m := capture("k2", "Hello", recv)
	m.Tag = "alpha"
	it2, _, _ := e.c.CreateMail(m, false)
	if !slices.Equal(it2.Tags, []string{"alpha"}) {
		t.Fatalf("tags %v", it2.Tags)
	}
}

func TestCreateMailDedupe(t *testing.T) {
	e := newEnv(t)
	m := capture("k1", "Hello", e.now.Add(-5*time.Hour))
	it, _, _ := e.c.CreateMail(m, false)
	if _, created, err := e.c.CreateMail(m, false); err != nil || created {
		t.Fatalf("second create: %v %v", created, err)
	}
	if ok, err := e.c.CloseMail(it.ID, model.ReplyDropped); err != nil || !ok {
		t.Fatalf("close: %v %v", ok, err)
	}
	if _, created, _ := e.c.CreateMail(m, false); created {
		t.Fatal("a closed email must never be recreated")
	}
}

func TestCreateMailSecondDevice(t *testing.T) {
	e := newEnv(t)
	m := capture("k1", "Hello", e.now.Add(-5*time.Hour))
	remote := model.Item{ID: MailItemID(m.Header.Key()), Kind: model.KindTodo, Text: "Reply to Ana Diaz: Hello", Tags: []string{"inbox"},
		TZ: "UTC", Status: model.StatusDone, CreatedAt: e.now.Add(-time.Hour), UpdatedAt: e.now, UpdatedBy: "other-device",
		Reply: true, ReplyOutcome: model.ReplyReplied, MailKey: m.Header.Key()}
	if _, err := e.c.ApplyRemoteItems([]model.Item{remote}); err != nil {
		t.Fatal(err)
	}
	if known, _ := e.c.KnownMail(m.Header.Key()); !known {
		t.Fatal("KnownMail")
	}
	if _, created, _ := e.c.CreateMail(m, false); created {
		t.Fatal("the other computer's item blocks a duplicate")
	}
}

func mailPlan(t *testing.T, e *env, id string, now time.Time) ([]scheduler.Alert, time.Time) {
	t.Helper()
	st, _ := e.c.Settings()
	items, _ := e.st.ListOpen()
	notified := func(k string) bool { ok, _ := e.st.WasNotified(k); return ok }
	fire, _, next := scheduler.Plan(items, SchedulerRules(st, ny), now, notified)
	var mine []scheduler.Alert
	for _, a := range fire {
		if a.ItemID == id {
			mine = append(mine, a)
		}
	}
	return mine, next
}

func TestCreateMailNudgeNow(t *testing.T) {
	e := newEnv(t) // Wednesday 25 Nov 2026, 10:00 New York
	it, _, _ := e.c.CreateMail(capture("k1", "Hello", e.now.Add(-26*time.Hour)), false)
	fire, _ := mailPlan(t, e, it.ID, e.now)
	if len(fire) != 1 || fire[0].Kind != scheduler.KindNudge || fire[0].Missed {
		t.Fatalf("fire = %+v", fire)
	}
	if !fire[0].WaitingSince.Equal(it.CreatedAt) {
		t.Fatal("waiting since the email arrived")
	}
}

func TestCreateMailQuiet(t *testing.T) {
	e := newEnv(t)
	s, _ := e.c.Settings()
	s.EndOfDaySweep = false // only this item's nudges count for next
	if _, err := e.c.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	it, _, _ := e.c.CreateMail(capture("k1", "Hello", e.now.Add(-26*time.Hour)), true)
	if it.SnoozeUntil != nil {
		t.Fatal("a quiet item is not snoozed")
	}
	fire, next := mailPlan(t, e, it.ID, e.now)
	if len(fire) != 0 {
		t.Fatalf("quiet item fired: %+v", fire)
	}
	want := time.Date(2026, 11, 26, 9, 0, 0, 0, ny) // the next working morning
	if !next.Equal(want) {
		t.Fatalf("next = %v, want %v", next.In(ny), want)
	}
}

func TestCloseMail(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.c.CreateMail(capture("a", "Hello", e.now.Add(-5*time.Hour)), false)
	if ok, _ := e.c.CloseMail(a.ID, model.ReplyReplied); !ok {
		t.Fatal("close")
	}
	got, _ := e.c.Item(a.ID)
	if got.Status != model.StatusDone || got.ReplyOutcome != model.ReplyReplied || got.DoneAt == nil || got.SnoozeUntil != nil {
		t.Fatalf("closed = %+v", got)
	}
	if ok, _ := e.c.CloseMail(a.ID, model.ReplyDropped); ok {
		t.Fatal("a closed item is left alone")
	}
	if ok, err := e.c.CloseMail("01JD0000000000000000000009", model.ReplyDropped); ok || err != nil {
		t.Fatalf("missing: %v %v", ok, err)
	}
	plain := mustCapture(t, e, "call Sam")
	if ok, _ := e.c.CloseMail(plain.ID, model.ReplyDropped); ok {
		t.Fatal("only mail items")
	}
	if open, _ := e.c.OpenMail(); len(open) != 0 {
		t.Fatalf("open mail = %v", open)
	}
}

func TestSaveSettingsKeepsMail(t *testing.T) {
	e := newEnv(t)
	draft, _ := e.c.Settings() // the Settings window opens
	if _, err := e.c.SaveMailSettings(func(m *settings.Mail) {
		m.CategoryOn = true
		m.Rules = append(m.Rules, settings.MailRule{Kind: settings.MailRuleDomain, Value: "sentry.io"})
	}); err != nil {
		t.Fatal(err)
	}
	draft.LeadTimes = []time.Duration{30 * time.Minute} // then the form is saved
	note, err := e.c.SaveSettings(draft)
	if err != nil || note != "" {
		t.Fatalf("note %q err %v", note, err)
	}
	got, _ := e.c.Settings()
	if !got.Mail.CategoryOn || !slices.Contains(got.Mail.Rules, settings.MailRule{Kind: settings.MailRuleDomain, Value: "sentry.io"}) {
		t.Fatalf("the email change was reverted: %+v", got.Mail)
	}
	if !slices.Equal(got.LeadTimes, []time.Duration{30 * time.Minute}) {
		t.Fatal("the form's change was lost")
	}
}

func TestSaveMailSettingsStampsShared(t *testing.T) {
	e := newEnv(t)
	before, _ := e.c.Settings()
	if _, err := e.c.SaveMailSettings(func(m *settings.Mail) { m.OutsideOn = true }); err != nil {
		t.Fatal(err)
	}
	s, _ := e.c.Settings()
	if !s.SharedUpdatedAt.Equal(before.SharedUpdatedAt) {
		t.Fatal("a switch is per device: no shared stamp")
	}
	m, err := e.c.SaveMailSettings(func(m *settings.Mail) { m.Grace = time.Hour; m.Category = "  clients " })
	if err != nil || m.Category != "clients" {
		t.Fatalf("m=%+v err=%v", m, err)
	}
	s, _ = e.c.Settings()
	if !s.SharedUpdatedAt.After(before.SharedUpdatedAt) || s.SharedUpdatedBy != e.st.DeviceID() {
		t.Fatal("a shared change is stamped")
	}
	if _, err := e.c.SaveMailSettings(func(m *settings.Mail) { m.Grace = 3 * time.Hour }); err == nil {
		t.Fatal("invalid grace must fail")
	}
}

func TestSetMailProjectRetags(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.c.CreateMail(capture("a", "Hello", e.now.Add(-5*time.Hour)), false)
	other := capture("b", "Hi", e.now.Add(-5*time.Hour))
	other.Header.SenderAddr = "sam@shopname.com"
	b, _, _ := e.c.CreateMail(other, false)
	if err := e.c.SetMailProject("client-a.com", "#Alpha"); err != nil {
		t.Fatal(err)
	}
	ga, _ := e.c.Item(a.ID)
	gb, _ := e.c.Item(b.ID)
	if !slices.Equal(ga.Tags, []string{"alpha"}) || !slices.Equal(gb.Tags, []string{"inbox"}) {
		t.Fatalf("tags %v %v", ga.Tags, gb.Tags)
	}
	s, _ := e.c.Settings()
	if tag, ok := s.Mail.ProjectFor("x@client-a.com"); !ok || tag != "alpha" {
		t.Fatal("mapping saved")
	}
	if err := e.c.SetMailProject("client-a.com", "9bad"); err == nil {
		t.Fatal("bad tag")
	}
}

func TestStaleDraftAfterRemoteThenMailSave(t *testing.T) {
	e := newEnv(t)
	draft, _ := e.c.Settings() // the form opens
	remote := draft.Shared()
	remote.DefaultTime = "07:15" // another computer's change lands
	if ok, err := e.c.ApplyRemoteShared(remote, e.now.Add(time.Minute), "dev-b"); err != nil || !ok {
		t.Fatalf("applied=%v err=%v", ok, err)
	}
	e.now = e.now.Add(2 * time.Minute)
	if _, err := e.c.SaveMailSettings(func(m *settings.Mail) { m.Grace = time.Hour }); err != nil { // then the email section saves
		t.Fatal(err)
	}
	draft.LeadTimes = []time.Duration{30 * time.Minute}
	note, err := e.c.SaveSettings(draft) // the stale form saves
	if err != nil || note != SettingsChangedElsewhere {
		t.Fatalf("note %q err %v", note, err)
	}
	got, _ := e.c.Settings()
	if got.DefaultTime != "07:15" || got.Mail.Grace != time.Hour {
		t.Fatalf("the other computer's change was reverted: %+v", got)
	}
}

func TestSaveCalendarSettings(t *testing.T) {
	e := newEnv(t)
	draft, _ := e.c.Settings() // the Settings form opens
	if _, err := e.c.SaveCalendarSettings(func(c *settings.Calendar) { c.On = true }); err != nil {
		t.Fatal(err)
	}
	s, _ := e.c.Settings()
	if !s.Calendar.On || !s.SharedUpdatedAt.Equal(draft.SharedUpdatedAt) {
		t.Fatal("the switch is per device: saved, not stamped")
	}
	if _, err := e.c.SaveCalendarSettings(func(c *settings.Calendar) { c.HeadsUp = 10 * time.Minute; c.MorningBrief = false }); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.SaveCalendarSettings(func(c *settings.Calendar) { c.HeadsUp = 3 * time.Minute }); err == nil {
		t.Fatal("3 minutes is not an option")
	}
	draft.LeadTimes = []time.Duration{30 * time.Minute}
	if note, err := e.c.SaveSettings(draft); err != nil || note != "" {
		t.Fatalf("form save after a calendar save: %q %v", note, err)
	}
	s, _ = e.c.Settings()
	if s.Calendar.HeadsUp != 10*time.Minute || s.Calendar.MorningBrief || !s.Calendar.On || s.LeadTimes[0] != 30*time.Minute {
		t.Fatalf("got %+v", s)
	}
}

func TestApplyRemoteSharedOldDocKeepsCalendar(t *testing.T) {
	e := newEnv(t)
	if _, err := e.c.SaveCalendarSettings(func(c *settings.Calendar) { c.HeadsUp = 15 * time.Minute }); err != nil {
		t.Fatal(err)
	}
	s, _ := e.c.Settings()
	remote := s.Shared()
	remote.Calendar = settings.CalendarShared{HeadsUp: -1}
	remote.DefaultTime = "07:15"
	if ok, err := e.c.ApplyRemoteShared(remote, e.now.Add(time.Hour), "dev-old"); err != nil || !ok {
		t.Fatalf("applied=%v err=%v", ok, err)
	}
	got, _ := e.c.Settings()
	if got.DefaultTime != "07:15" || got.Calendar.HeadsUp != 15*time.Minute {
		t.Fatalf("got %+v", got.Calendar)
	}
}

func TestSaveMailSettingsPromiseSwitchAlone(t *testing.T) {
	e := newEnv(t)
	if _, err := e.c.SaveMailSettings(func(m *settings.Mail) { m.PromisesOn = true }); err != nil {
		t.Fatal(err)
	}
	if s, _ := e.c.Settings(); !s.Mail.PromisesOn {
		t.Fatal("the promise switch alone is saved")
	}
}
