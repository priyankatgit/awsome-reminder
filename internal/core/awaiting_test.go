package core

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"awesome-reminder/internal/mailwatch"
	"awesome-reminder/internal/model"
	"awesome-reminder/internal/scheduler"
)

// Made-up fixtures only.
func askCapture(key string, sent, due time.Time) mailwatch.AwaitingCapture {
	return mailwatch.AwaitingCapture{
		Mail: mailwatch.SentMail{EntryID: "EID-" + key, MessageID: "<" + key + "@mycompany.test>", ConversationID: "CONV-" + key,
			SentOn: sent, Subject: "Go-live"},
		To:       mailwatch.Recipient{Name: "David Roe", Addr: "David@Client-A.com", To: true},
		ToAddrs:  []string{"David@Client-A.com", "david@client-a.com", " pat@client-a.com "},
		Sentence: "Could you confirm the go-live date?",
		What:     "confirm the go-live date",
		Due:      due,
	}
}

func mustAwaiting(t *testing.T, e *env, a mailwatch.AwaitingCapture) model.Item {
	t.Helper()
	it, created, err := e.c.CreateAwaiting(a)
	if err != nil || !created {
		t.Fatalf("create awaiting: created=%v err=%v", created, err)
	}
	return it
}

func TestCreateAwaitingFields(t *testing.T) {
	e := newEnv(t)
	sent := e.now.Add(-26 * time.Hour)
	due := e.now.Add(20 * time.Hour)
	a := askCapture("k1", sent, due)
	it := mustAwaiting(t, e, a)
	got, err := e.c.Item(it.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "Waiting on David: confirm the go-live date" || got.OwedTo != "David Roe" {
		t.Fatalf("text %q owed %q", got.Text, got.OwedTo)
	}
	if got.Reply || got.Kind != model.KindReminder || got.MailKind != model.MailKindAwaiting || model.MailKindAwaiting != "awaiting" {
		t.Fatalf("kind fields: %+v", got)
	}
	if got.ID != MailItemID(a.Key()) || got.MailKey != a.Mail.Key()+"#awaiting" || a.Key() != "<k1@mycompany.test>#awaiting" {
		t.Fatalf("key %q id %q", got.MailKey, got.ID)
	}
	if !slices.Equal(got.MailTo, []string{"david@client-a.com", "pat@client-a.com"}) {
		t.Fatalf("mail to %v", got.MailTo)
	}
	if !got.CreatedAt.Equal(sent.UTC()) || got.DueAt == nil || !got.DueAt.Equal(due.UTC()) || got.Status != model.StatusOpen {
		t.Fatalf("times: created %v due %v", got.CreatedAt, got.DueAt)
	}
	if !slices.Equal(got.Tags, []string{"inbox"}) || got.Source != MailSource || got.MailFrom != "david@client-a.com" ||
		got.MailEntryID != "EID-k1" || got.MailConversation != "CONV-k1" || got.MailFoundBy != e.c.DeviceID() {
		t.Fatalf("mail fields: %+v", got)
	}
	if !strings.Contains(got.Description, "> Could you confirm the go-live date?") ||
		!strings.Contains(got.Description, "You asked david@client-a.com this on ") {
		t.Fatalf("description %q", got.Description)
	}

	b := askCapture("k2", sent, due)
	b.Tag, b.To, b.What = "alpha", mailwatch.Recipient{Addr: "sam.lee@client-a.com"}, `  "the" file `
	it2 := mustAwaiting(t, e, b)
	if !slices.Equal(it2.Tags, []string{"alpha"}) || it2.OwedTo != "sam.lee" || it2.Text != "Waiting on sam.lee: ”the” file" {
		t.Fatalf("second: tags %v owed %q text %q", it2.Tags, it2.OwedTo, it2.Text)
	}
	c := askCapture("k3", sent, due)
	c.What = " "
	if it3 := mustAwaiting(t, e, c); it3.Text != "Waiting on David: reply" {
		t.Fatalf("empty what: %q", it3.Text)
	}
	f := askCapture("k4", e.now.Add(time.Hour), due) // a sent time in the future is clamped
	if it4 := mustAwaiting(t, e, f); !it4.CreatedAt.Equal(e.now.UTC()) {
		t.Fatalf("future sent: %v", it4.CreatedAt)
	}
}

func TestCreateAwaitingDedup(t *testing.T) {
	e := newEnv(t)
	a := askCapture("k1", e.now.Add(-time.Hour), e.now.Add(time.Hour))
	it := mustAwaiting(t, e, a)
	if _, created, err := e.c.CreateAwaiting(a); err != nil || created {
		t.Fatalf("second create: %v %v", created, err)
	}
	if _, err := e.c.Done(it.ID); err != nil {
		t.Fatal(err)
	}
	if _, created, err := e.c.CreateAwaiting(a); err != nil || created {
		t.Fatalf("closed one recreated: %v %v", created, err)
	}
	if _, _, err := e.c.CreateAwaiting(mailwatch.AwaitingCapture{}); err == nil {
		t.Fatal("no key: want an error")
	}
}

func TestCreateAwaitingDueAlreadyFiresNoReplay(t *testing.T) {
	e := newEnv(t)
	due := e.now.Add(-time.Hour)
	it := mustAwaiting(t, e, askCapture("k1", e.now.Add(-50*time.Hour), due))
	st, _ := e.c.Settings()
	fire, _, _ := scheduler.Plan([]model.Item{it}, SchedulerRules(st, ny), e.now, func(k string) bool {
		ok, _ := e.c.WasNotified(k)
		return ok
	})
	for _, a := range fire {
		if a.ItemID == it.ID {
			t.Fatalf("an alert due at creation replays: %+v", a)
		}
	}
}

func TestViewAwaitingOnly(t *testing.T) {
	e := newEnv(t)
	it := mustAwaiting(t, e, askCapture("k1", e.now.Add(-50*time.Hour), e.now.Add(-24*time.Hour)))
	v, err := e.c.View()
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Upcoming) != 0 || len(v.Tags) != 0 || len(v.Waiting) != 0 {
		t.Fatalf("leaked: upcoming %v tags %v waiting %v", v.Upcoming, v.Tags, v.Waiting)
	}
	if len(v.Awaiting) != 1 || v.Awaiting[0].Person != "David Roe" || v.Awaiting[0].Items[0].ID != it.ID {
		t.Fatalf("awaiting %+v", v.Awaiting)
	}
	empty := buildView(nil, nil, e.now)
	if empty.Awaiting == nil {
		t.Fatal("Awaiting must never be nil")
	}
}

func TestGroupAwaiting(t *testing.T) {
	at := func(h int) *time.Time { u := time.Date(2026, 12, 3, h, 0, 0, 0, time.UTC); return &u }
	item := func(id, person string, due *time.Time) model.Item {
		return model.Item{ID: id, OwedTo: person, DueAt: due, MailKind: model.MailKindAwaiting}
	}
	got := GroupAwaiting([]model.Item{
		item("a", "Sam", at(15)),
		item("b", "David Roe", at(12)),
		item("c", "sam", at(9)),
		item("d", "", at(1)),
		item("e", "David Roe", at(10)),
	})
	var flat []string
	for _, g := range got {
		for _, it := range g.Items {
			flat = append(flat, g.Person+":"+it.ID)
		}
	}
	want := []string{"sam:c", "sam:a", "David Roe:e", "David Roe:b", ":d"}
	if !slices.Equal(flat, want) {
		t.Fatalf("groups %v, want %v", flat, want)
	}
	if g := GroupAwaiting(nil); g == nil || len(g) != 0 {
		t.Fatalf("empty: %v", g)
	}
}

func TestAwaitingNotOwed(t *testing.T) {
	e := newEnv(t)
	it := mustAwaiting(t, e, askCapture("k1", e.now.Add(-50*time.Hour), e.now.Add(-24*time.Hour)))
	ids, err := e.c.SnoozeRepliesUntil(e.now.Add(24 * time.Hour))
	if err != nil || len(ids) != 0 {
		t.Fatalf("sweep snoozed %v %v", ids, err)
	}
	if got, _ := e.c.Item(it.ID); got.SnoozeUntil != nil {
		t.Fatal("awaiting item snoozed by the sweep")
	}
	st, _ := e.c.Settings()
	r := SchedulerRules(st, ny)
	if !r.Sweep {
		t.Fatal("sweep is off by default?")
	}
	sweepAt := time.Date(2026, 11, 25, 17, 31, 0, 0, ny)
	fire, _, _ := scheduler.Plan([]model.Item{it}, r, sweepAt, func(string) bool { return false })
	for _, a := range fire {
		if a.Kind == scheduler.KindSweep {
			t.Fatalf("a sweep for an awaiting item: %+v", a)
		}
	}
	open, err := e.c.OpenMail()
	if err != nil || len(open) != 1 || open[0].ID != it.ID {
		t.Fatalf("OpenMail %v %v", open, err)
	}
}

func TestGotItAndDropAwaiting(t *testing.T) {
	e := newEnv(t)
	a := mustAwaiting(t, e, askCapture("k1", e.now.Add(-time.Hour), e.now.Add(time.Hour)))
	got, err := e.c.Done(a.ID)
	if err != nil || got.Status != model.StatusDone || got.ReplyOutcome != model.ReplyReplied {
		t.Fatalf("done: %+v %v", got, err)
	}
	b := mustAwaiting(t, e, askCapture("k2", e.now.Add(-time.Hour), e.now.Add(time.Hour)))
	got, err = e.c.DropReply(b.ID)
	if err != nil || got.Status != model.StatusDone || got.ReplyOutcome != model.ReplyDropped || got.DoneAt == nil {
		t.Fatalf("drop: %+v %v", got, err)
	}
	if _, err := e.c.DropReply(b.ID); !errors.Is(err, ErrReplyClosed) {
		t.Fatalf("drop closed: %v", err)
	}
	if _, err := e.c.DropReply(a.ID); !errors.Is(err, ErrReplyClosed) {
		t.Fatalf("drop got-it: %v", err)
	}
	plain := mustCapture(t, e, "water plants tomorrow 9am")
	if _, err := e.c.DropReply(plain.ID); !errors.Is(err, ErrNotReply) {
		t.Fatalf("drop plain: %v", err)
	}
}

func TestCloseMailAwaiting(t *testing.T) {
	e := newEnv(t)
	a := mustAwaiting(t, e, askCapture("k1", e.now.Add(-time.Hour), e.now.Add(time.Hour)))
	if ok, err := e.c.CloseMail(a.ID, model.ReplyReplied); err != nil || !ok {
		t.Fatalf("close: %v %v", ok, err)
	}
	got, _ := e.c.Item(a.ID)
	if got.Status != model.StatusDone || got.ReplyOutcome != model.ReplyReplied {
		t.Fatalf("closed: %+v", got)
	}
	if ok, err := e.c.CloseMail(a.ID, model.ReplyReplied); err != nil || ok {
		t.Fatalf("close again: %v %v", ok, err)
	}
	if open, _ := e.c.OpenMail(); len(open) != 0 {
		t.Fatalf("open after close: %v", open)
	}
}

func TestRestartAwaiting(t *testing.T) {
	e := newEnv(t)
	sent := e.now.Add(-50 * time.Hour)
	a := mustAwaiting(t, e, askCapture("k1", sent, e.now.Add(-time.Hour)))
	wrote := e.now.Add(-2 * time.Hour)
	due := e.now.Add(46 * time.Hour)
	if err := e.c.RestartAwaiting(a.ID, wrote, due); err != nil {
		t.Fatal(err)
	}
	got, _ := e.c.Item(a.ID)
	if got.DueAt == nil || !got.DueAt.Equal(due.UTC()) || got.MailWroteSince == nil || !got.MailWroteSince.Equal(wrote.UTC()) {
		t.Fatalf("restart: due %v wrote %v", got.DueAt, got.MailWroteSince)
	}
	// Not after the current MailWroteSince: ignored.
	if err := e.c.RestartAwaiting(a.ID, wrote, due.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.c.Item(a.ID); !got.DueAt.Equal(due.UTC()) {
		t.Fatalf("same wrote moved it: %v", got.DueAt)
	}
	// The ask email itself (sent time, to the second): ignored.
	b := mustAwaiting(t, e, askCapture("k2", sent, e.now.Add(-time.Hour)))
	if err := e.c.RestartAwaiting(b.ID, sent.Add(500*time.Millisecond), due); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.c.Item(b.ID); got.MailWroteSince != nil {
		t.Fatalf("own email restarted: %v", got.MailWroteSince)
	}
	// Closed: ignored.
	if _, err := e.c.Done(b.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.c.RestartAwaiting(b.ID, wrote, due); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.c.Item(b.ID); got.MailWroteSince != nil || got.Status != model.StatusDone {
		t.Fatalf("closed restarted: %+v", got)
	}
	// Not an awaiting item: ignored.
	plain := mustCapture(t, e, "water plants tomorrow 9am")
	if err := e.c.RestartAwaiting(plain.ID, wrote, due); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.c.Item(plain.ID); got.MailWroteSince != nil {
		t.Fatal("plain item restarted")
	}
}

func TestChaseTomorrow(t *testing.T) {
	e := newEnv(t)
	e.now = time.Date(2026, 11, 25, 15, 0, 0, 0, ny) // Wednesday
	a := mustAwaiting(t, e, askCapture("k1", e.now.Add(-50*time.Hour), e.now.Add(-time.Hour)))
	if err := e.c.Snooze(a.ID, "1h"); err != nil {
		t.Fatal(err)
	}
	got, err := e.c.ChaseTomorrow(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 11, 26, 9, 0, 0, 0, ny); got.DueAt == nil || !got.DueAt.Equal(want) || got.SnoozeUntil != nil {
		t.Fatalf("Wed: due %v snooze %v, want %v", got.DueAt, got.SnoozeUntil, want)
	}
	e.now = time.Date(2026, 11, 27, 15, 0, 0, 0, ny) // Friday
	got, err = e.c.ChaseTomorrow(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 11, 30, 9, 0, 0, 0, ny); !got.DueAt.Equal(want) {
		t.Fatalf("Fri: due %v, want %v", got.DueAt, want)
	}
	if _, err := e.c.Done(a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.ChaseTomorrow(a.ID); !errors.Is(err, ErrReplyClosed) {
		t.Fatalf("closed: %v", err)
	}
	plain := mustCapture(t, e, "water plants tomorrow 9am")
	if _, err := e.c.ChaseTomorrow(plain.ID); err == nil {
		t.Fatal("plain item: want an error")
	}
}

func TestRemoteAwaitingValidity(t *testing.T) {
	e := newEnv(t)
	it := mustAwaiting(t, e, askCapture("k1", e.now.Add(-time.Hour), e.now.Add(time.Hour)))
	if err := validRemoteItem(it); err != nil {
		t.Fatalf("created item rejected: %v", err)
	}
	noDue := it
	noDue.DueAt, noDue.Kind = nil, model.KindTodo
	if validRemoteItem(noDue) == nil {
		t.Fatal("awaiting without a due time accepted")
	}
	reply := it
	reply.Reply = true
	if validRemoteItem(reply) == nil {
		t.Fatal("awaiting reply accepted")
	}
}

func TestPendingCountSkipsAwaiting(t *testing.T) {
	e := newEnv(t)
	mustCapture(t, e, "a")
	mustAwaiting(t, e, askCapture("k-badge", e.now.Add(-time.Hour), e.now.Add(time.Hour)))
	if n, err := e.c.PendingCount(); err != nil || n != 1 {
		t.Fatalf("n=%d %v, want 1 (awaiting items stay out of the badge)", n, err)
	}
}

func TestCreateAwaitingNeedsDue(t *testing.T) {
	e := newEnv(t)
	_, created, err := e.c.CreateAwaiting(askCapture("k-nodue", e.now.Add(-time.Hour), time.Time{}))
	if err == nil || created {
		t.Fatalf("created=%v err=%v, want an error", created, err)
	}
	if n, _ := e.c.PendingCount(); n != 0 {
		t.Fatalf("an item was stored: %d", n)
	}
	if known, _ := e.c.KnownMail("<k-nodue@mycompany.test>#awaiting"); known {
		t.Fatal("mail key recorded")
	}
}

// One open awaiting item per conversation: a follow-up ask in the same
// conversation creates nothing while the first is open; a closed one does
// not block a new one, and no conversation never matches.
func TestCreateAwaitingOnePerConversation(t *testing.T) {
	e := newEnv(t)
	first := mustAwaiting(t, e, askCapture("k1", e.now.Add(-2*time.Hour), e.now.Add(time.Hour)))
	follow := askCapture("k2", e.now.Add(-time.Hour), e.now.Add(2*time.Hour))
	follow.Mail.ConversationID = first.MailConversation
	if _, created, err := e.c.CreateAwaiting(follow); err != nil || created {
		t.Fatalf("follow-up ask with one open: created=%v err=%v", created, err)
	}
	if _, err := e.c.Item(MailItemID(follow.Key())); err == nil {
		t.Fatal("a second open item in the conversation")
	}
	other := askCapture("k3", e.now.Add(-time.Hour), e.now.Add(2*time.Hour)) // another conversation
	mustAwaiting(t, e, other)

	if _, err := e.c.Done(first.ID); err != nil {
		t.Fatal(err)
	}
	again := askCapture("k4", e.now.Add(-time.Minute), e.now.Add(3*time.Hour))
	again.Mail.ConversationID = first.MailConversation
	if it := mustAwaiting(t, e, again); it.MailConversation != first.MailConversation {
		t.Fatalf("conversation %q", it.MailConversation)
	}

	a, b := askCapture("k5", e.now, e.now.Add(time.Hour)), askCapture("k6", e.now, e.now.Add(time.Hour))
	a.Mail.ConversationID, b.Mail.ConversationID = "", ""
	mustAwaiting(t, e, a)
	mustAwaiting(t, e, b)
}

// The text names the first name, as meeting prep does: "Last, First" gives
// the first name; OwedTo stays the full display name.
func TestAwaitingTextFirstName(t *testing.T) {
	e := newEnv(t)
	a := askCapture("k1", e.now.Add(-time.Hour), e.now.Add(time.Hour))
	a.To = mailwatch.Recipient{Name: "Roe, David", Addr: "david.roe@client-a.com", To: true}
	if it := mustAwaiting(t, e, a); it.Text != "Waiting on David: confirm the go-live date" || it.OwedTo != "Roe, David" {
		t.Fatalf("last, first: text %q owed %q", it.Text, it.OwedTo)
	}
}
