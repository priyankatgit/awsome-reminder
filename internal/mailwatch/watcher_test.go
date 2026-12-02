package mailwatch_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"testing"
	"time"

	"awesome-reminder/internal/core"
	"awesome-reminder/internal/mailwatch"
	"awesome-reminder/internal/model"
	"awesome-reminder/internal/promise"
	"awesome-reminder/internal/settings"
	"awesome-reminder/internal/store"
)

// Made-up fixtures only: client-a.com, shopname.com, mycompany.test.
const me = "me@mycompany.test"

// fakeOutlook is an in-memory Outlook.
type fakeOutlook struct {
	running  bool
	blocked  bool
	inbox    []mailwatch.Header
	details  map[string]mailwatch.Details // by EntryID
	sent     map[string]time.Time
	states   map[string]mailwatch.State // by EntryID; missing = in the Inbox
	polls    int
	opened   int
	stateErr error
	sentRows []mailwatch.SentMail
	sentDet  map[string]mailwatch.SentDetails // by EntryID
	sentOpen int
}

func newOutlook() *fakeOutlook {
	return &fakeOutlook{running: true, details: map[string]mailwatch.Details{}, sent: map[string]time.Time{}, states: map[string]mailwatch.State{},
		sentDet: map[string]mailwatch.SentDetails{}}
}

func (f *fakeOutlook) Poll(ctx context.Context, fn func(mailwatch.Conn) error) error {
	f.polls++
	if !f.running {
		return mailwatch.ErrNotRunning
	}
	return fn(f)
}
func (f *fakeOutlook) Display(context.Context, string) error { return nil }
func (f *fakeOutlook) Me() ([]string, error)                 { return []string{me}, nil }
func (f *fakeOutlook) Inbox(since time.Time) ([]mailwatch.Header, error) {
	var out []mailwatch.Header
	for _, h := range f.inbox {
		if s, ok := f.states[h.EntryID]; ok && (!s.Found || s.Folder != mailwatch.FolderInbox) {
			continue
		}
		out = append(out, h)
	}
	return out, nil
}
func (f *fakeOutlook) Details(id string) (mailwatch.Details, error) {
	if f.blocked {
		return mailwatch.Details{}, mailwatch.ErrBlocked
	}
	f.opened++
	return f.details[id], nil
}
func (f *fakeOutlook) Sent(time.Time) (map[string]time.Time, error) { return f.sent, nil }
func (f *fakeOutlook) SentMail(since time.Time) ([]mailwatch.SentMail, error) {
	var out []mailwatch.SentMail
	for _, s := range f.sentRows {
		if !s.SentOn.Before(since) {
			out = append(out, s)
		}
	}
	return out, nil
}
func (f *fakeOutlook) SentDetails(id string) (mailwatch.SentDetails, error) {
	f.sentOpen++
	return f.sentDet[id], nil
}

// send puts a sent email to `to` (made up) in Sent Items, in conversation conv.
func (f *fakeOutlook) send(n int, conv, to, body string, on time.Time) mailwatch.SentMail {
	s := mailwatch.SentMail{EntryID: fmt.Sprintf("SENT%d", n), MessageID: fmt.Sprintf("<s%d@mycompany.test>", n), ConversationID: conv, SentOn: on, Subject: "Re: access"}
	f.sentRows = append(f.sentRows, s)
	f.sentDet[s.EntryID] = mailwatch.SentDetails{Recipients: []mailwatch.Recipient{{Name: "Ana Diaz", Addr: to, To: true}}, Body: body}
	if on.After(f.sent[conv]) {
		f.sent[conv] = on
	}
	return s
}
func (f *fakeOutlook) State(id string) (mailwatch.State, error) {
	if f.stateErr != nil {
		return mailwatch.State{}, f.stateErr
	}
	if s, ok := f.states[id]; ok {
		return s, nil
	}
	for _, h := range f.inbox {
		if h.EntryID == id {
			return mailwatch.State{Found: true, Folder: mailwatch.FolderInbox, FlagComplete: h.FlagComplete, Categories: h.Categories}, nil
		}
	}
	return mailwatch.State{}, nil
}

// add puts a client email from sender into the Inbox, addressed to me.
func (f *fakeOutlook) add(n int, sender, subject string, recv time.Time, cats ...string) mailwatch.Header {
	h := mailwatch.Header{EntryID: fmt.Sprintf("EID%d", n), MessageID: fmt.Sprintf("<m%d@client-a.com>", n),
		ConversationID: fmt.Sprintf("C%d", n), Received: recv, Subject: subject, SenderName: "Ana Diaz", SenderAddr: sender, Categories: cats}
	f.inbox = append(f.inbox, h)
	f.details[h.EntryID] = mailwatch.Details{To: []string{me}, Preview: "Hello there"}
	return h
}

type env struct {
	t        *testing.T
	now      time.Time
	st       *store.Store
	c        *core.Core
	o        *fakeOutlook
	w        *mailwatch.Watcher
	deps     mailwatch.Deps
	ai       fakeAI
	summary  [][2]int
	closedID []string
	promised []int
}

func newEnv(t *testing.T) *env {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	e := &env{t: t, now: time.Date(2026, 11, 25, 15, 0, 0, 0, time.UTC), st: st, o: newOutlook()} // Wednesday
	e.c = core.New(st, func() time.Time { return e.now }, time.UTC)
	e.setMail(func(m *settings.Mail) { m.CategoryOn, m.OutsideOn = true, true })
	e.deps = mailwatch.Deps{
		Reader: e.o, Items: e.c, Settings: e.c.Settings, GetMeta: e.c.SyncMeta, SetMeta: e.c.SetSyncMeta,
		Now: func() time.Time { return e.now }, Loc: time.UTC, DeviceID: st.DeviceID(),
		OnSummary:  func(n, over int) { e.summary = append(e.summary, [2]int{n, over}) },
		OnClosed:   func(id string) { e.closedID = append(e.closedID, id) },
		OnPromises: func(n int) { e.promised = append(e.promised, n) },
		AI:         &e.ai,
	}
	e.w = mailwatch.New(e.deps)
	return e
}

func (e *env) setMail(fn func(*settings.Mail)) {
	e.t.Helper()
	if _, err := e.c.SaveMailSettings(fn); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) poll() {
	e.t.Helper()
	if err := e.w.PollOnce(context.Background()); err != nil {
		e.t.Fatalf("poll: %v", err)
	}
}

func (e *env) open() []model.Item {
	e.t.Helper()
	items, err := e.c.OpenMail()
	if err != nil {
		e.t.Fatal(err)
	}
	return items
}

func (e *env) item(h mailwatch.Header) model.Item {
	e.t.Helper()
	it, err := e.c.Item(core.MailItemID(h.Key()))
	if err != nil {
		e.t.Fatalf("item for %s: %v", h.EntryID, err)
	}
	return it
}

// warm runs a first (backlog) poll with an empty Inbox, so later polls are
// regular ones.
func (e *env) warm() {
	e.t.Helper()
	e.poll()
	e.summary = nil
}

func TestBacklogOneCard(t *testing.T) {
	e := newEnv(t)
	for i := range 5 {
		e.o.add(i, "ana@client-a.com", "Question", e.now.Add(-time.Duration(i+26)*time.Hour))
	}
	e.poll()
	if n := len(e.open()); n != 5 {
		t.Fatalf("open = %d", n)
	}
	if len(e.summary) != 1 || e.summary[0] != [2]int{5, 0} {
		t.Fatalf("summary = %v", e.summary)
	}
	for _, it := range e.open() {
		if it.SnoozeUntil != nil {
			t.Fatal("backlog items are quiet")
		}
	}
	e.poll()
	if len(e.summary) != 1 {
		t.Fatal("the next poll adds nothing and shows no card")
	}
}

func TestCap50(t *testing.T) {
	e := newEnv(t)
	for i := range 60 {
		e.o.add(i, "ana@client-a.com", "Question", e.now.Add(-time.Duration(26*60+i)*time.Minute))
	}
	e.poll()
	if n := len(e.open()); n != 50 {
		t.Fatalf("open = %d", n)
	}
	if len(e.summary) != 1 || e.summary[0] != [2]int{50, 10} || e.w.Status().Over != 10 {
		t.Fatalf("summary = %v status %+v", e.summary, e.w.Status())
	}
	// The newest 50 were taken.
	if _, err := e.c.Item(core.MailItemID("<m59@client-a.com>")); err == nil {
		t.Fatal("the oldest should have been left out")
	}
}

func TestRegularPollCards(t *testing.T) {
	e := newEnv(t)
	e.warm()
	h := e.o.add(1, "ana@client-a.com", "Question", e.now.Add(-26*time.Hour))
	e.poll()
	it := e.item(h)
	if it.SnoozeUntil == nil || len(e.summary) != 0 {
		t.Fatalf("a regular find nudges at once: %+v summary %v", it, e.summary)
	}
}

func TestBurstIsBacklog(t *testing.T) {
	e := newEnv(t)
	e.warm()
	for i := range 4 {
		e.o.add(i, "ana@client-a.com", "Question", e.now.Add(-26*time.Hour))
	}
	e.poll()
	if len(e.summary) != 1 || e.summary[0][0] != 4 {
		t.Fatalf("summary = %v", e.summary)
	}
}

func TestGraceNotYet(t *testing.T) {
	e := newEnv(t)
	e.warm()
	h := e.o.add(1, "ana@client-a.com", "Question", e.now.Add(-time.Hour)) // 14:00, owed at 09:00+... tomorrow
	e.poll()
	if len(e.open()) != 0 || e.o.opened != 0 {
		t.Fatal("within grace: nothing added, nothing opened")
	}
	e.now = e.now.Add(24 * time.Hour)
	e.poll()
	if e.item(h).Status != model.StatusOpen {
		t.Fatal("after grace it is added")
	}
}

func TestClosingRules(t *testing.T) {
	type tc struct {
		name    string
		cats    []string
		act     func(e *env, h mailwatch.Header)
		outcome string // "" stays open
	}
	cases := []tc{
		{"reply sent", nil, func(e *env, h mailwatch.Header) { e.o.sent[h.ConversationID] = e.now }, model.ReplyReplied},
		{"replied (last verb)", nil, func(e *env, h mailwatch.Header) { e.o.inbox[0].Replied = true }, model.ReplyReplied},
		{"deleted", nil, func(e *env, h mailwatch.Header) {
			e.o.states[h.EntryID] = mailwatch.State{Found: true, Folder: mailwatch.FolderDeleted}
		}, model.ReplyDropped},
		{"gone for good", nil, func(e *env, h mailwatch.Header) { e.o.states[h.EntryID] = mailwatch.State{Found: false} }, model.ReplyDropped},
		{"archived", nil, func(e *env, h mailwatch.Header) {
			e.o.states[h.EntryID] = mailwatch.State{Found: true, Folder: mailwatch.FolderArchive}
		}, model.ReplyDropped},
		{"flag complete", nil, func(e *env, h mailwatch.Header) { e.o.inbox[0].FlagComplete = true }, model.ReplyDropped},
		{"moved to another folder", nil, func(e *env, h mailwatch.Header) {
			e.o.states[h.EntryID] = mailwatch.State{Found: true, Folder: mailwatch.FolderOther}
		}, ""},
		{"category removed, by category", []string{"aws-reminder"}, func(e *env, h mailwatch.Header) { e.o.inbox[0].Categories = nil }, model.ReplyDropped},
		{"category removed, outside too", []string{"aws-reminder"}, func(e *env, h mailwatch.Header) { e.o.inbox[0].Categories = nil }, ""},
		{"nothing happened", nil, func(*env, mailwatch.Header) {}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			sender := "ana@client-a.com"
			if c.name == "category removed, by category" {
				sender = "noreply@client-a.com" // excluded from the outside source: only the category counts
			}
			h := e.o.add(1, sender, "Question", e.now.Add(-26*time.Hour), c.cats...)
			e.poll()
			if it := e.item(h); it.Status != model.StatusOpen {
				t.Fatalf("not created: %+v", it)
			}
			c.act(e, h)
			e.now = e.now.Add(5 * time.Minute)
			e.poll()
			it := e.item(h)
			if c.outcome == "" {
				if it.Status != model.StatusOpen {
					t.Fatalf("closed: %+v", it)
				}
				return
			}
			if it.Status != model.StatusDone || it.ReplyOutcome != c.outcome || len(e.closedID) != 1 {
				t.Fatalf("got %s/%s closed %v", it.Status, it.ReplyOutcome, e.closedID)
			}
			// Never recreated while the email stays in the Inbox.
			e.poll()
			if e.item(h).Status != model.StatusDone {
				t.Fatal("reopened")
			}
		})
	}
}

func TestNotRunning(t *testing.T) {
	e := newEnv(t)
	e.o.running = false
	e.o.add(1, "ana@client-a.com", "Question", e.now.Add(-26*time.Hour))
	if err := e.w.PollOnce(context.Background()); err != mailwatch.ErrNotRunning {
		t.Fatalf("err = %v", err)
	}
	if e.w.Status().State != mailwatch.StateWaiting || len(e.open()) != 0 {
		t.Fatalf("status %+v", e.w.Status())
	}
}

func TestBlockedStops(t *testing.T) {
	e := newEnv(t)
	e.o.blocked = true
	e.o.add(1, "ana@client-a.com", "Question", e.now.Add(-26*time.Hour))
	if err := e.w.PollOnce(context.Background()); err != mailwatch.ErrBlocked {
		t.Fatalf("err = %v", err)
	}
	polls := e.o.polls
	_ = e.w.PollOnce(context.Background())
	if e.o.polls != polls || e.w.Status().State != mailwatch.StateBlocked {
		t.Fatal("a blocked watcher must not touch Outlook again")
	}
}

func TestOffNoAttach(t *testing.T) {
	e := newEnv(t)
	e.setMail(func(m *settings.Mail) { m.CategoryOn, m.OutsideOn = false, false })
	e.poll()
	if e.o.polls != 0 || e.w.Status().State != mailwatch.StateOff {
		t.Fatal("both off: Outlook is never touched")
	}
}

func TestNewSourceIsBacklog(t *testing.T) {
	e := newEnv(t)
	e.setMail(func(m *settings.Mail) { m.OutsideOn = false })
	e.warm()
	e.o.add(1, "ana@client-a.com", "Question", e.now.Add(-26*time.Hour))
	e.setMail(func(m *settings.Mail) { m.OutsideOn = true })
	e.poll()
	if len(e.summary) != 1 {
		t.Fatalf("turning a source on is a backlog: %v", e.summary)
	}
}

func TestClosedOverWeekendIsNotBacklog(t *testing.T) {
	e := newEnv(t)
	e.now = time.Date(2026, 11, 27, 17, 0, 0, 0, time.UTC) // Friday
	e.warm()
	e.now = time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC) // Monday: 1 h 30 m of working time later
	e.o.add(1, "ana@client-a.com", "Question", time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC))
	e.poll()
	if len(e.summary) != 0 {
		t.Fatal("a weekend is not a working day away")
	}
	e.now = e.now.Add(3 * 24 * time.Hour) // Thursday, no poll since Monday
	e.o.add(2, "ana@client-a.com", "Another", time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC))
	e.poll()
	if len(e.summary) != 1 {
		t.Fatal("three working days away is a backlog")
	}
}

func TestExcludedList(t *testing.T) {
	e := newEnv(t)
	for i := range 25 {
		e.o.add(i, fmt.Sprintf("noreply%d@client-a.com", i), "Status", e.now.Add(-26*time.Hour))
	}
	h := e.o.add(99, "sam@lists.example.org", "Community", e.now.Add(-26*time.Hour))
	e.o.details[h.EntryID] = mailwatch.Details{To: []string{me}, Headers: "List-Id: <x.example.org>\r\n"}
	e.poll()
	s := e.w.Status()
	if len(s.Excluded) != 20 || s.RuleCounts["name:noreply"] != 25 || s.RuleCounts["headers:"] != 1 {
		t.Fatalf("excluded %d counts %v", len(s.Excluded), s.RuleCounts)
	}
	if len(e.open()) != 0 {
		t.Fatal("nothing owed")
	}
	e.poll()
	if len(e.w.Status().Excluded) != 20 {
		t.Fatal("a second poll does not duplicate entries")
	}
}

func TestSecondDeviceNoDuplicate(t *testing.T) {
	e := newEnv(t)
	h := e.o.add(1, "ana@client-a.com", "Question", e.now.Add(-26*time.Hour))
	remote := model.Item{ID: core.MailItemID(h.Key()), Kind: model.KindTodo, Text: "Reply to Ana Diaz: Question", Tags: []string{"inbox"},
		TZ: "UTC", Status: model.StatusDone, CreatedAt: h.Received, UpdatedAt: e.now, UpdatedBy: "other", Reply: true,
		ReplyOutcome: model.ReplyDropped, MailKey: h.Key()}
	if _, err := e.c.ApplyRemoteItems([]model.Item{remote}); err != nil {
		t.Fatal(err)
	}
	e.poll()
	if len(e.open()) != 0 || e.o.opened != 0 {
		t.Fatal("known on another computer: not created, not even opened")
	}
}

func TestProjectsAndUnmapped(t *testing.T) {
	e := newEnv(t)
	e.setMail(func(m *settings.Mail) { m.Projects = []settings.MailProject{{Key: "client-a.com", Tag: "alpha"}} })
	a := e.o.add(1, "ana@client-a.com", "Question", e.now.Add(-26*time.Hour))
	b := e.o.add(2, "pat@gmail.com", "Hi", e.now.Add(-26*time.Hour))
	e.poll()
	if tags := e.item(a).Tags; len(tags) != 1 || tags[0] != "alpha" {
		t.Fatalf("tags %v", tags)
	}
	if e.item(b).Tags[0] != "inbox" {
		t.Fatal("unmapped goes to inbox")
	}
	s := e.w.Status()
	if len(s.Unmapped) != 1 || s.Unmapped[0] != "pat@gmail.com" || s.AccountDomain != "mycompany.test" || s.Waiting != 2 {
		t.Fatalf("status %+v", s)
	}
}

func TestLogsNoPII(t *testing.T) {
	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(old)
	e := newEnv(t)
	h := e.o.add(1, "ana@client-a.com", "Secret project Falcon", e.now.Add(-26*time.Hour))
	e.o.add(2, "noreply@shopname.com", "Your receipt", e.now.Add(-26*time.Hour))
	e.poll()
	e.o.sent[h.ConversationID] = e.now
	e.poll()
	out := buf.String()
	if out == "" {
		t.Fatal("expected a log line with counts")
	}
	for _, bad := range []string{"ana", "client-a", "Falcon", "shopname", "receipt", "Ana Diaz", "mycompany"} {
		if strings.Contains(strings.ToLower(out), strings.ToLower(bad)) {
			t.Fatalf("log leaks %q: %s", bad, out)
		}
	}
}

// moveOut takes the email out of this poll's Inbox rows (as if older than
// the 7-day window or moved), so closing must ask Outlook.
func (e *env) moveOut(h mailwatch.Header, st mailwatch.State) {
	e.o.states[h.EntryID] = st
}

func TestOtherDevicesItemNotClosedHere(t *testing.T) {
	e := newEnv(t)
	h := e.o.add(1, "ana@client-a.com", "Question", e.now.Add(-26*time.Hour))
	remote := model.Item{ID: core.MailItemID(h.Key()), Kind: model.KindTodo, Text: "Reply to Ana Diaz: Question", Tags: []string{"inbox"},
		TZ: "UTC", Status: model.StatusOpen, CreatedAt: h.Received, UpdatedAt: e.now, UpdatedBy: "other", Reply: true,
		MailKey: h.Key(), MailEntryID: "EID-ON-THE-OTHER-COMPUTER", MailFoundBy: "other-device"}
	if _, err := e.c.ApplyRemoteItems([]model.Item{remote}); err != nil {
		t.Fatal(err)
	}
	e.o.inbox = nil // this computer's Outlook doesn't have it (another mailbox)
	e.poll()
	if it := e.item(h); it.Status != model.StatusOpen {
		t.Fatalf("another computer's item was closed here: %+v", it)
	}
}

func TestStateErrorKeepsOpen(t *testing.T) {
	e := newEnv(t)
	h := e.o.add(1, "ana@client-a.com", "Question", e.now.Add(-26*time.Hour))
	e.poll()
	e.moveOut(h, mailwatch.State{Found: true, Folder: mailwatch.FolderOther})
	e.o.stateErr = fmt.Errorf("GetItemFromID failed (0x80040115)")
	e.poll()
	if e.item(h).Status != model.StatusOpen {
		t.Fatal("an Outlook error is not a deletion")
	}
}

func TestReplyAfterWindowCloses(t *testing.T) {
	e := newEnv(t)
	h := e.o.add(1, "ana@client-a.com", "Question", e.now.Add(-26*time.Hour))
	e.poll()
	e.moveOut(h, mailwatch.State{Found: true, Folder: mailwatch.FolderOther, Replied: true})
	e.poll()
	if it := e.item(h); it.Status != model.StatusDone || it.ReplyOutcome != model.ReplyReplied {
		t.Fatalf("got %+v", it)
	}
}

func TestFlaggedCompleteNeverCreated(t *testing.T) {
	e := newEnv(t)
	h := e.o.add(1, "ana@client-a.com", "Question", e.now.Add(-26*time.Hour))
	e.o.inbox[0].FlagComplete = true
	e.poll()
	if _, err := e.c.Item(core.MailItemID(h.Key())); err == nil {
		t.Fatal("an email already completed in Outlook is not owed")
	}
}

func TestLeftoverOverCapStaysQuiet(t *testing.T) {
	e := newEnv(t)
	for i := range 52 {
		e.o.add(i, "ana@client-a.com", "Question", e.now.Add(-time.Duration(26*60+i)*time.Minute))
	}
	e.poll()
	if len(e.open()) != 50 {
		t.Fatalf("open = %d", len(e.open()))
	}
	e.now = e.now.Add(5 * time.Minute)
	e.poll()
	if len(e.open()) != 52 || len(e.summary) != 2 || e.summary[1] != [2]int{2, 0} {
		t.Fatalf("open %d summary %v", len(e.open()), e.summary)
	}
	for _, it := range e.open() {
		if it.SnoozeUntil != nil {
			t.Fatal("leftovers are added quietly")
		}
	}
}

const nl = "\n"

func promiseItem(t *testing.T, e *env, s mailwatch.SentMail) model.Item {
	t.Helper()
	it, err := e.c.Item(core.MailItemID(s.Key() + "#promise"))
	if err != nil {
		t.Fatalf("no promise for %s: %v", s.EntryID, err)
	}
	return it
}

func promisesOn(e *env) {
	e.setMail(func(m *settings.Mail) { m.CategoryOn, m.OutsideOn, m.PromisesOn = false, false, true })
}

func TestPromiseFromSentEmail(t *testing.T) {
	e := newEnv(t) // Wednesday 25 Nov 15:00 UTC
	promisesOn(e)
	s := e.o.send(1, "C1", "ana@client-a.com", "Hi Ana,"+nl+nl+"I will send you the access details by tomorrow."+nl+nl+"Thanks", e.now.Add(-time.Hour))
	e.poll()
	it := promiseItem(t, e, s)
	if it.Kind != model.KindReminder || it.DueAt == nil || !it.Reply || it.MailKind != model.MailKindPromise || it.OwedTo != "Ana Diaz" {
		t.Fatalf("item %+v", it)
	}
	if want := time.Date(2026, 11, 26, 17, 30, 0, 0, time.UTC); !it.DueAt.Equal(want) {
		t.Fatalf("due %v, want end of day tomorrow %v", it.DueAt, want)
	}
	if len(e.promised) != 1 || e.promised[0] != 1 {
		t.Fatalf("the first scan is quiet with one card: %v", e.promised)
	}
	// Not opened twice.
	opens := e.o.sentOpen
	e.poll()
	if e.o.sentOpen != opens {
		t.Fatal("a sent email is read once")
	}
}

func TestPromiseOnlyToClients(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	internal := e.o.send(1, "C1", "boss@mycompany.test", "I will send you the numbers by tomorrow.", e.now.Add(-time.Hour))
	excluded := e.o.send(2, "C2", "noreply@client-a.com", "I will send you the numbers by tomorrow.", e.now.Add(-time.Hour))
	filler := e.o.send(3, "C3", "ana@client-a.com", "Thanks, will do. Let me know if anything else is needed.", e.now.Add(-time.Hour))
	e.poll()
	for _, s := range []mailwatch.SentMail{internal, excluded, filler} {
		if _, err := e.c.Item(core.MailItemID(s.Key() + "#promise")); err == nil {
			t.Fatalf("%s should not be a promise", s.EntryID)
		}
	}
}

func TestPromiseClosesOnLaterReply(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	s := e.o.send(1, "C1", "ana@client-a.com", "I'll get back to you by EOD.", e.now.Add(-time.Hour))
	e.poll()
	e.now = e.now.Add(10 * time.Minute)
	e.o.send(2, "C1", "ana@client-a.com", "Here are the details.", e.now.Add(-time.Minute))
	e.poll()
	if it := promiseItem(t, e, s); it.Status != model.StatusDone || it.ReplyOutcome != model.ReplyReplied {
		t.Fatalf("got %s/%s", it.Status, it.ReplyOutcome)
	}
	// Closed promises are never recreated.
	e.poll()
	if it := promiseItem(t, e, s); it.Status != model.StatusDone {
		t.Fatal("reopened")
	}
}

func TestPromiseWroteSince(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	s := e.o.send(1, "C1", "ana@client-a.com", "I'll get back to you by EOD.", e.now.Add(-time.Hour))
	e.poll()
	e.now = e.now.Add(10 * time.Minute)
	later := e.o.send(2, "C9", "ana@client-a.com", "New topic: the invoice.", e.now.Add(-time.Minute))
	e.poll()
	it := promiseItem(t, e, s)
	if it.Status != model.StatusOpen || it.MailWroteSince == nil || !it.MailWroteSince.Equal(later.SentOn.Truncate(time.Millisecond)) {
		t.Fatalf("got %+v", it)
	}
}

func TestPromiseFirstScanWindow(t *testing.T) {
	e := newEnv(t) // Wednesday
	promisesOn(e)
	old := e.o.send(1, "C1", "ana@client-a.com", "I'll get back to you by EOD.", e.now.Add(-6*24*time.Hour))                        // last Thursday: outside 3 working days
	stale := e.o.send(2, "C2", "ana@client-a.com", "I'll get back to you by EOD.", time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC))  // Monday EOD: overdue > 1 working day
	recent := e.o.send(3, "C3", "ana@client-a.com", "I'll get back to you by EOD.", time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)) // Tuesday EOD: 1 working day ago at most
	e.poll()
	for _, s := range []mailwatch.SentMail{old, stale} {
		if _, err := e.c.Item(core.MailItemID(s.Key() + "#promise")); err == nil {
			t.Fatalf("%s should be skipped by the first scan", s.EntryID)
		}
	}
	promiseItem(t, e, recent)
	// Later polls never reach back past the first scan's start.
	e.now = e.now.Add(time.Hour)
	e.poll()
	if _, err := e.c.Item(core.MailItemID(old.Key() + "#promise")); err == nil {
		t.Fatal("older mail is never read later")
	}
	// A new promise after the first scan is not quiet.
	e.promised = nil
	n := e.o.send(4, "C4", "ana@client-a.com", "I will send the draft contract on Monday.", e.now.Add(-time.Minute))
	e.poll()
	if len(e.promised) != 0 || promiseItem(t, e, n).Status != model.StatusOpen {
		t.Fatalf("regular promise: cards %v", e.promised)
	}
}

func TestPromisesOnlyNeedsNoMailSources(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	e.o.add(1, "ana@client-a.com", "Question", e.now.Add(-26*time.Hour))
	e.poll()
	if len(e.open()) != 0 || e.o.polls == 0 {
		t.Fatal("promises alone poll, but create no unanswered-email items")
	}
}

func TestPromiseKeptInSamePassNotCreated(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	p := e.o.send(1, "C1", "ana@client-a.com", "I'll get back to you by EOD.", e.now.Add(-2*time.Hour))
	e.o.send(2, "C1", "ana@client-a.com", "Here it is.", e.now.Add(-time.Hour))
	e.poll()
	if _, err := e.c.Item(core.MailItemID(p.Key() + "#promise")); err == nil {
		t.Fatal("a promise already followed up in its thread is not created")
	}
}

func TestWroteSinceInSamePass(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	p := e.o.send(1, "C1", "ana@client-a.com", "I'll get back to you by EOD.", e.now.Add(-2*time.Hour))
	e.o.send(2, "C9", "ana@client-a.com", "Another topic.", e.now.Add(-time.Hour))
	e.poll()
	if it := promiseItem(t, e, p); it.MailWroteSince == nil {
		t.Fatal("a later email in the same pass is noted")
	}
}

func TestPromiseSwitchOffOnRestartsFirstScan(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	e.poll()
	e.promised = nil
	e.setMail(func(m *settings.Mail) { m.PromisesOn = false })
	e.poll()
	e.now = e.now.Add(time.Hour)
	e.o.send(1, "C1", "ana@client-a.com", "I will send the draft contract on Monday.", e.now.Add(-time.Minute))
	promisesOn(e)
	e.poll()
	if len(e.promised) != 1 {
		t.Fatalf("turning promises on again is a new quiet first scan: %v", e.promised)
	}
}

// fakeAI is a local model that answers from fixed verdicts. Off (the zero
// value) it is not usable, so the rules alone apply.
type fakeAI struct {
	on       bool
	promise  bool   // Confirm's verdict for every sentence
	what     string // Confirm's what
	delivers bool
	err      error // Confirm fails with it
	failN    int   // Confirm fails its first failN calls
	// deliverBlock: Delivers waits for its context to end.
	deliverBlock bool
	// offOnConfirm: AI is switched off while Confirm runs (ai.Manager then
	// fails with ErrUnavailable).
	offOnConfirm bool
	// started, when set, is signalled by Confirm, which then waits for its
	// context to end.
	started  chan struct{}
	confirms int
	checks   int
	asked    [][]string // the sentences of each Confirm
}

func (f *fakeAI) Usable() bool { return f.on }
func (f *fakeAI) Confirm(ctx context.Context, _ string, sentences []string) ([]promise.Verdict, error) {
	f.confirms++
	f.asked = append(f.asked, sentences)
	if f.started != nil {
		f.started <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if f.offOnConfirm {
		f.on = false
		return nil, errors.New("ai: not available")
	}
	if f.err != nil {
		return nil, f.err
	}
	if f.confirms <= f.failN {
		return nil, errors.New("model timed out")
	}
	out := make([]promise.Verdict, len(sentences))
	for i := range out {
		out[i] = promise.Verdict{IsPromise: f.promise, What: f.what}
	}
	return out, nil
}
func (f *fakeAI) Delivers(ctx context.Context, _, _ string) (bool, error) {
	f.checks++
	if f.deliverBlock {
		<-ctx.Done()
		return false, ctx.Err()
	}
	return f.delivers, nil
}

func TestAIConfirmsAndNamesThePromise(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	e.ai = fakeAI{on: true, promise: true, what: "send the access details"}
	s := e.o.send(1, "C1", "ana@client-a.com", "I'll get back to you by EOD.", e.now.Add(-time.Hour))
	e.poll()
	e.w.RunPromiseQueue(context.Background())
	if it := promiseItem(t, e, s); it.Text != "Promised Ana Diaz: send the access details" || e.ai.confirms != 1 {
		t.Fatalf("got %q confirms %d", it.Text, e.ai.confirms)
	}
}

func TestAIRejectsCandidate(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	e.ai = fakeAI{on: true, promise: false}
	s := e.o.send(1, "C1", "ana@client-a.com", "I'll get back to you by EOD.", e.now.Add(-time.Hour))
	e.poll()
	e.w.RunPromiseQueue(context.Background())
	if _, err := e.c.Item(core.MailItemID(s.Key() + "#promise")); err == nil {
		t.Fatal("the model said no: no promise")
	}
}

// One worker run decides every queued email, oldest first.
func TestAIQueueDecidesAllInOneRun(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	e.ai = fakeAI{on: true, promise: true, what: "send it"}
	a := e.o.send(1, "C1", "ana@client-a.com", "I'll get back to you by EOD.", e.now.Add(-2*time.Hour))
	b := e.o.send(2, "C2", "ana@client-a.com", "I will send the draft on Monday.", e.now.Add(-time.Hour))
	e.poll()
	e.w.RunPromiseQueue(context.Background())
	promiseItem(t, e, a)
	promiseItem(t, e, b)
	if e.ai.confirms != 2 || e.ai.asked[0][0] != "I'll get back to you by EOD." {
		t.Fatalf("confirms %d asked %q", e.ai.confirms, e.ai.asked)
	}
}

func TestAIDeliveryClosesPromise(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	s := e.o.send(1, "C1", "ana@client-a.com", "I'll get back to you by EOD.", e.now.Add(-time.Hour))
	e.poll() // rules alone
	e.ai = fakeAI{on: true, delivers: true}
	e.now = e.now.Add(10 * time.Minute)
	e.o.send(2, "C9", "ana@client-a.com", "Here are the access details you asked for.", e.now.Add(-time.Minute))
	e.poll()
	if it := promiseItem(t, e, s); it.Status != model.StatusDone || it.ReplyOutcome != model.ReplyReplied || e.ai.checks != 1 {
		t.Fatalf("got %s/%s checks %d", it.Status, it.ReplyOutcome, e.ai.checks)
	}
}

func TestAIDeliveryNoKeepsNote(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	s := e.o.send(1, "C1", "ana@client-a.com", "I'll get back to you by EOD.", e.now.Add(-time.Hour))
	e.poll()
	e.ai = fakeAI{on: true, delivers: false}
	e.now = e.now.Add(10 * time.Minute)
	e.o.send(2, "C9", "ana@client-a.com", "Unrelated question.", e.now.Add(-time.Minute))
	e.poll()
	if it := promiseItem(t, e, s); it.Status != model.StatusOpen || it.MailWroteSince == nil {
		t.Fatalf("got %+v", it)
	}
}

// Two emails in one thread make one reply reminder, for the newer email.
func TestOneReminderPerThread(t *testing.T) {
	e := newEnv(t)
	e.warm()
	older := e.o.add(1, "ana@client-a.com", "Call schedule", e.now.Add(-30*time.Hour))
	newer := e.o.add(2, "ana@client-a.com", "Re: Call schedule", e.now.Add(-26*time.Hour))
	e.o.inbox[0].ConversationID, e.o.inbox[1].ConversationID = "T1", "T1"
	older.ConversationID, newer.ConversationID = "T1", "T1"
	e.poll()
	open := e.open()
	if len(open) != 1 || open[0].MailKey != newer.Key() {
		t.Fatalf("want one reminder for the newer email, got %+v", open)
	}
	// A follow-up in the same thread later adds nothing either.
	e.o.add(3, "ana@client-a.com", "Re: Call schedule", e.now.Add(-25*time.Hour))
	e.o.inbox[2].ConversationID = "T1"
	e.poll()
	if n := len(e.open()); n != 1 {
		t.Fatalf("follow-up in the thread: %d open reminders", n)
	}
}

// Reminders made before the rule (two for one thread) collapse to the newer.
func TestDuplicateThreadRemindersCollapse(t *testing.T) {
	e := newEnv(t)
	e.warm()
	a := e.o.add(1, "ana@client-a.com", "Call schedule", e.now.Add(-30*time.Hour))
	b := e.o.add(2, "ana@client-a.com", "Re: Call schedule", e.now.Add(-26*time.Hour))
	for i := range e.o.inbox {
		e.o.inbox[i].ConversationID = "T1"
	}
	a.ConversationID, b.ConversationID = "T1", "T1"
	for _, h := range []mailwatch.Header{a, b} {
		if _, _, err := e.c.CreateMail(mailwatch.Capture{Header: h, Details: e.o.details[h.EntryID]}, true); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(e.open()); n != 2 {
		t.Fatalf("setup: %d open", n)
	}
	e.poll()
	open := e.open()
	if len(open) != 1 || open[0].MailKey != b.Key() {
		t.Fatalf("want only the newer reminder left, got %+v", open)
	}
	if len(e.closedID) != 1 || e.closedID[0] != e.item(a).ID {
		t.Fatalf("closed %v", e.closedID)
	}
}

// A tagged email is a reminder at once, inside the grace period and after
// working hours.
func TestCategoryEmailSkipsGraceInPoll(t *testing.T) {
	e := newEnv(t)
	e.warm()
	h := e.o.add(1, "ana@client-a.com", "Next plan", e.now.Add(-5*time.Minute), "aws-reminder")
	e.poll()
	if e.item(h).Status != model.StatusOpen {
		t.Fatal("a tagged email five minutes old should be waiting on you")
	}
	u := e.o.add(2, "bo@client-b.com", "Untagged", e.now.Add(-5*time.Minute))
	e.poll()
	if _, err := e.c.Item(core.MailItemID(u.Key())); err == nil {
		t.Fatal("an untagged email keeps the grace period")
	}
}
