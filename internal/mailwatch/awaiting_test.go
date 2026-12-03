package mailwatch_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"awesome-reminder/internal/core"
	"awesome-reminder/internal/mailwatch"
	"awesome-reminder/internal/model"
	"awesome-reminder/internal/promise"
	"awesome-reminder/internal/settings"
)

// askAI is a usable local model that calls chosen sentences asks or
// promises, and everything else neither.
type askAI struct {
	asks     map[string]string // sentence → the ask's what
	promises map[string]string // sentence → the promise's what
	confirms int
}

func (a *askAI) Usable() bool { return true }
func (a *askAI) Confirm(_ context.Context, _ string, sentences []string) ([]promise.Verdict, error) {
	a.confirms++
	out := make([]promise.Verdict, len(sentences))
	for i, s := range sentences {
		if w, ok := a.asks[s]; ok {
			out[i] = promise.Verdict{Ask: true, What: w}
		}
		if w, ok := a.promises[s]; ok {
			out[i] = promise.Verdict{IsPromise: true, What: w}
		}
	}
	return out, nil
}
func (a *askAI) Delivers(context.Context, string, string) (bool, error) { return false, nil }

// useAI gives the env's watcher another model.
func useAI(e *env, a mailwatch.AI) {
	e.deps.AI = a
	e.w = mailwatch.New(e.deps)
}

const askBody = "Hi Ana," + nl + nl + "Could you confirm the go-live date?" + nl + nl + "Thanks"

func goLiveAI() *askAI {
	return &askAI{asks: map[string]string{"Could you confirm the go-live date?": "confirm the go-live date"}}
}

// flagSent marks a sent email flagged for follow-up in Outlook, with subject.
func flagSent(e *env, s mailwatch.SentMail, subject string) {
	e.t.Helper()
	i := slices.IndexFunc(e.o.sentRows, func(o mailwatch.SentMail) bool { return o.EntryID == s.EntryID })
	if i < 0 {
		e.t.Fatalf("no sent row %s", s.EntryID)
	}
	e.o.sentRows[i].Flagged = true
	e.o.sentRows[i].Subject = subject
}

// replyIn puts an email from `from` into the Inbox, in conversation conv.
func replyIn(e *env, n int, conv, from string, at time.Time) mailwatch.Header {
	e.t.Helper()
	h := e.o.add(n, from, "Re: plan", at)
	e.o.inbox[len(e.o.inbox)-1].ConversationID = conv
	h.ConversationID = conv
	return h
}

func awaitingOf(e *env, s mailwatch.SentMail) (model.Item, bool) {
	e.t.Helper()
	it, err := e.c.Item(core.MailItemID(s.Key() + "#awaiting"))
	return it, err == nil
}

func mustAwaiting(e *env, s mailwatch.SentMail) model.Item {
	e.t.Helper()
	it, ok := awaitingOf(e, s)
	if !ok {
		e.t.Fatalf("no awaiting item for %s", s.EntryID)
	}
	return it
}

func countAwaiting(e *env) int {
	e.t.Helper()
	n := 0
	for _, it := range e.open() {
		if it.MailKind == model.MailKindAwaiting {
			n++
		}
	}
	return n
}

func defaultHours() mailwatch.WorkHours {
	return mailwatch.WorkHours{Days: func(d time.Weekday) bool { return d != time.Saturday && d != time.Sunday },
		Start: 9 * 60, End: 17*60 + 30, Loc: time.UTC}
}

func at(day, hour, min int) time.Time { return time.Date(2026, 11, day, hour, min, 0, 0, time.UTC) }

func TestChaseAtWorkingDays(t *testing.T) {
	h := defaultHours()
	cases := []struct {
		name      string
		sent      time.Time
		days      int
		want      time.Time
		hoursKind string
	}{
		{"Wed 15:00 +2", at(25, 15, 0), 2, at(27, 15, 0), ""},
		{"Fri 15:00 +2 skips the weekend", at(27, 15, 0), 2, time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC), ""},
		{"Wed 20:00 +2 after hours", at(25, 20, 0), 2, at(30, 9, 0), ""},
		{"Wed 07:00 +2 before hours", at(25, 7, 0), 2, at(27, 9, 0), ""},
		{"Sat 11:00 +1", at(28, 11, 0), 1, at(30, 11, 0), ""},
		{"Wed 15:00 +1", at(25, 15, 0), 1, at(26, 15, 0), ""},
		{"calendar hours", at(27, 20, 0), 2, at(29, 20, 0), "calendar"},
	}
	for _, c := range cases {
		hours := h
		if c.hoursKind == "calendar" {
			hours.Days = nil
		}
		if got := mailwatch.ChaseAt(c.sent, c.days, hours); !got.Equal(c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestAskCreatesAwaiting(t *testing.T) {
	buf := captureLog(t)
	e := newEnv(t) // Wednesday 25 Nov 15:00 UTC
	promisesOn(e)
	useAI(e, goLiveAI())
	s := e.o.send(1, "C1", "ana@client-a.com", askBody, at(25, 14, 0))
	e.poll()
	if _, ok := awaitingOf(e, s); ok {
		t.Fatal("the poll does not decide a queued email")
	}
	e.runQueue()
	it := mustAwaiting(e, s)
	if it.Text != "Waiting on Ana: confirm the go-live date" || it.MailKind != model.MailKindAwaiting || it.Reply ||
		it.Status != model.StatusOpen || it.MailConversation != "C1" || !slices.Equal(it.MailTo, []string{"ana@client-a.com"}) {
		t.Fatalf("item %+v", it)
	}
	if it.DueAt == nil || !it.DueAt.Equal(at(27, 14, 0)) {
		t.Fatalf("due %v, want Fri 14:00", it.DueAt)
	}
	if !it.CreatedAt.Equal(at(25, 14, 0)) {
		t.Fatalf("created %v, want the sent time", it.CreatedAt)
	}
	if e.hasPromise(s) || !e.seen(s) {
		t.Fatal("an ask alone is no promise, and the email is marked read")
	}
	if countAwaiting(e) != 1 {
		t.Fatalf("awaiting %d", countAwaiting(e))
	}
	if len(e.promised) != 0 {
		t.Fatalf("an awaiting item has no creation card: %v", e.promised)
	}
	out := buf.String()
	if !strings.Contains(out, "mailwatch: promise queue: decided 1, created 0, left 0, asks 1, ") {
		t.Fatalf("log: %s", out)
	}
	for _, bad := range []string{"ana", "client-a", "go-live", "confirm"} {
		if strings.Contains(strings.ToLower(out), bad) {
			t.Fatalf("log leaks %q: %s", bad, out)
		}
	}
	// Deciding the same email again (a crash before the job left) makes no
	// second item.
	e.runQueue()
	if countAwaiting(e) != 1 {
		t.Fatal("one awaiting item per email")
	}
}

func TestFlaggedSentAIOff(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	s := e.o.send(1, "C1", "ana@client-a.com", "Please see the attached plan.", at(25, 14, 0))
	flagSent(e, s, "RE: Go-live date")
	f := e.o.send(2, "C2", "ana@client-a.com", "Here is the budget.", at(25, 14, 10))
	flagSent(e, f, "Fw: re:  FWD: Budget")
	u := e.o.send(3, "C3", "ana@client-a.com", "Please see the attached plan.", at(25, 14, 20))
	e.poll()
	it := mustAwaiting(e, s)
	if it.Text != "Waiting on Ana: Go-live date" || it.DueAt == nil || !it.DueAt.Equal(at(27, 14, 0)) {
		t.Fatalf("item %q due %v", it.Text, it.DueAt)
	}
	if got := mustAwaiting(e, f).Text; got != "Waiting on Ana: Budget" {
		t.Fatalf("prefixes: %q", got)
	}
	if _, ok := awaitingOf(e, u); ok {
		t.Fatal("an unflagged email with AI off is no ask")
	}
	if !e.seen(s) || !e.seen(u) {
		t.Fatal("read emails are marked read")
	}
	if len(e.promised) != 0 {
		t.Fatalf("no card for awaiting items: %v", e.promised)
	}
}

func TestFlaggedSentAIOnNoAsk(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	useAI(e, &askAI{})
	s := e.o.send(1, "C1", "ana@client-a.com", "Please see the attached plan.", at(25, 14, 0))
	flagSent(e, s, "RE: Go-live date")
	u := e.o.send(2, "C2", "ana@client-a.com", "Please see the attached plan.", at(25, 14, 10))
	e.poll()
	e.runQueue()
	if it := mustAwaiting(e, s); it.Text != "Waiting on Ana: Go-live date" {
		t.Fatalf("text %q", it.Text)
	}
	if _, ok := awaitingOf(e, u); ok {
		t.Fatal("no ask and no flag: no item")
	}
}

// The model's ask wins over the flag's subject.
func TestFlaggedSentAIOnAskWins(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	useAI(e, goLiveAI())
	s := e.o.send(1, "C1", "ana@client-a.com", askBody, at(25, 14, 0))
	flagSent(e, s, "RE: Something else")
	e.poll()
	e.runQueue()
	if it := mustAwaiting(e, s); it.Text != "Waiting on Ana: confirm the go-live date" {
		t.Fatalf("text %q", it.Text)
	}
}

func TestChaseOffCreatesNone(t *testing.T) {
	t.Run("AI on", func(t *testing.T) {
		e := newEnv(t)
		promisesOn(e)
		e.setMail(func(m *settings.Mail) { m.ChaseOn = false })
		useAI(e, goLiveAI())
		s := e.o.send(1, "C1", "ana@client-a.com", askBody, at(25, 14, 0))
		flagSent(e, s, "RE: Go-live date")
		e.poll()
		e.runQueue()
		if _, ok := awaitingOf(e, s); ok || !e.seen(s) {
			t.Fatal("chasing off: no awaiting item, the email still decided")
		}
	})
	t.Run("AI off", func(t *testing.T) {
		e := newEnv(t)
		promisesOn(e)
		e.setMail(func(m *settings.Mail) { m.ChaseOn = false })
		s := e.o.send(1, "C1", "ana@client-a.com", "Please see the attached plan.", at(25, 14, 0))
		flagSent(e, s, "RE: Go-live date")
		e.poll()
		if _, ok := awaitingOf(e, s); ok || !e.seen(s) {
			t.Fatal("chasing off: no awaiting item, the email still read")
		}
	})
}

// A catch-up drops an ask whose chase time is more than a working day past.
func TestCatchUpDropsOldAsk(t *testing.T) {
	e := newEnv(t) // Wed 15:00; the first scan reaches back to Mon
	promisesOn(e)
	e.setMail(func(m *settings.Mail) { m.ChaseDays = 1 })
	useAI(e, goLiveAI())
	old := e.o.send(1, "C1", "ana@client-a.com", askBody, at(23, 10, 0))   // chase Tue 10:00: 13.5 working hours past
	fresh := e.o.send(2, "C2", "ana@client-a.com", askBody, at(24, 10, 0)) // chase Wed 10:00: 5 hours past
	e.poll()
	e.runQueue()
	if _, ok := awaitingOf(e, old); ok {
		t.Fatal("a catch-up drops an ask over a working day past its chase")
	}
	if it := mustAwaiting(e, fresh); !it.DueAt.Equal(at(25, 10, 0)) {
		t.Fatalf("due %v", it.DueAt)
	}
}

func TestClientReplyClosesAwaiting(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	useAI(e, goLiveAI())
	s := e.o.send(1, "C1", "ana@client-a.com", askBody, at(25, 14, 0))
	e.poll()
	e.runQueue()
	id := mustAwaiting(e, s).ID

	replyIn(e, 2, "C1", "bo@mycompany.test", at(25, 14, 30)) // a colleague
	replyIn(e, 3, "C1", "carl@client-b.com", at(25, 14, 35)) // not asked
	replyIn(e, 4, "C1", "ana@client-a.com", at(25, 13, 0))   // before the ask
	replyIn(e, 5, "C9", "ana@client-a.com", at(25, 14, 40))  // another conversation
	e.poll()
	if it := mustAwaiting(e, s); it.Status != model.StatusOpen || len(e.closedID) != 0 {
		t.Fatalf("closed by the wrong email: %s %v", it.Status, e.closedID)
	}

	replyIn(e, 6, "C1", "Ana@Client-A.com", at(25, 14, 50))
	e.poll()
	it := mustAwaiting(e, s)
	if it.Status != model.StatusDone || it.ReplyOutcome != model.ReplyReplied {
		t.Fatalf("got %s/%s", it.Status, it.ReplyOutcome)
	}
	if !slices.Equal(e.closedID, []string{id}) {
		t.Fatalf("OnClosed %v", e.closedID)
	}

	// With no To address known, any sender outside the company closes it.
	e.closedID = nil
	m := mailwatch.SentMail{EntryID: "SENT7", MessageID: "<s7@mycompany.test>", ConversationID: "C7", SentOn: at(25, 12, 0)}
	aw, _, err := e.c.CreateAwaiting(mailwatch.AwaitingCapture{Mail: m, To: mailwatch.Recipient{Name: "Dan", Addr: "dan@client-c.com", To: true},
		What: "send the logs", Due: at(27, 12, 0)})
	if err != nil || len(aw.MailTo) != 0 {
		t.Fatalf("setup: %v %+v", err, aw)
	}
	replyIn(e, 8, "C7", "bo@mycompany.test", at(25, 12, 30))
	replyIn(e, 9, "C7", me, at(25, 12, 40))
	e.poll()
	if got, _ := e.c.Item(aw.ID); got.Status != model.StatusOpen {
		t.Fatal("the company and the user never close it")
	}
	replyIn(e, 10, "C7", "erin@client-d.com", at(25, 12, 50))
	e.poll()
	if got, _ := e.c.Item(aw.ID); got.Status != model.StatusDone || got.ReplyOutcome != model.ReplyReplied || !slices.Equal(e.closedID, []string{aw.ID}) {
		t.Fatalf("got %s/%s closed %v", got.Status, got.ReplyOutcome, e.closedID)
	}
}

// Closing works whatever the switches, as long as a poll runs.
func TestAwaitingClosesWithPromisesOff(t *testing.T) {
	e := newEnv(t) // category and outside on, promises off
	m := mailwatch.SentMail{EntryID: "SENT1", MessageID: "<s1@mycompany.test>", ConversationID: "C1", SentOn: at(25, 10, 0)}
	aw, _, err := e.c.CreateAwaiting(mailwatch.AwaitingCapture{Mail: m, To: mailwatch.Recipient{Name: "Ana Diaz", Addr: "ana@client-a.com", To: true},
		ToAddrs: []string{"ana@client-a.com"}, What: "confirm", Due: at(27, 10, 0)})
	if err != nil {
		t.Fatal(err)
	}
	replyIn(e, 2, "C1", "ana@client-a.com", at(25, 11, 0))
	e.poll()
	if got, _ := e.c.Item(aw.ID); got.Status != model.StatusDone || got.ReplyOutcome != model.ReplyReplied {
		t.Fatalf("got %s/%s", got.Status, got.ReplyOutcome)
	}
}

func TestOwnEmailRestartsClock(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	useAI(e, goLiveAI())
	s := e.o.send(1, "C1", "ana@client-a.com", askBody, at(25, 14, 0))
	e.poll()
	e.runQueue()
	e.now = at(25, 17, 0)
	e.o.sent["C1"] = at(25, 16, 30)
	e.poll()
	it := mustAwaiting(e, s)
	if it.Status != model.StatusOpen || it.DueAt == nil || !it.DueAt.Equal(at(27, 16, 30)) {
		t.Fatalf("got %s due %v, want Fri 16:30", it.Status, it.DueAt)
	}
	if it.MailWroteSince == nil || !it.MailWroteSince.Equal(at(25, 16, 30)) {
		t.Fatalf("wrote since %v", it.MailWroteSince)
	}
	if len(e.closedID) != 0 {
		t.Fatalf("closed %v", e.closedID)
	}
	e.now = at(25, 17, 10)
	e.poll()
	if again := mustAwaiting(e, s); !again.DueAt.Equal(*it.DueAt) || again.Status != model.StatusOpen {
		t.Fatalf("no new email: due moved to %v", again.DueAt)
	}
}

// Review focus 1: one email with a promise and an ask makes both items;
// the user's next email closes the promise and restarts the ask.
func TestPromiseAndAskFromOneEmail(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	useAI(e, &askAI{
		promises: map[string]string{"I will send the deck tomorrow.": "send the deck"},
		asks:     map[string]string{"Could you confirm the venue?": "confirm the venue"},
	})
	s := e.o.send(1, "C1", "ana@client-a.com", "Hi Ana,"+nl+nl+"I will send the deck tomorrow. Could you confirm the venue?"+nl+nl+"Thanks", at(25, 14, 0))
	e.poll()
	e.runQueue()
	p := promiseItem(t, e, s)
	a := mustAwaiting(e, s)
	if p.MailKey != s.Key()+"#promise" || a.MailKey != s.Key()+"#awaiting" || a.Text != "Waiting on Ana: confirm the venue" {
		t.Fatalf("promise %q / awaiting %q %q", p.MailKey, a.MailKey, a.Text)
	}
	e.now = at(25, 17, 0)
	e.o.sent["C1"] = at(25, 16, 30)
	e.poll()
	if p = promiseItem(t, e, s); p.Status != model.StatusDone {
		t.Fatalf("the promise closes on the user's next email: %s", p.Status)
	}
	if a = mustAwaiting(e, s); a.Status != model.StatusOpen || !a.DueAt.Equal(at(27, 16, 30)) {
		t.Fatalf("the ask stays open and restarts: %s due %v", a.Status, a.DueAt)
	}
	if !slices.Equal(e.closedID, []string{p.ID}) {
		t.Fatalf("closed %v", e.closedID)
	}
}

// Review focus 2: the client replied before the worker made the item; the
// next poll closes it.
func TestReplyBeforeWorkerClosesOnNextPoll(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	useAI(e, goLiveAI())
	s := e.o.send(1, "C1", "ana@client-a.com", askBody, at(25, 14, 0))
	replyIn(e, 2, "C1", "ana@client-a.com", at(25, 14, 30))
	e.poll()
	e.runQueue()
	if it := mustAwaiting(e, s); it.Status != model.StatusOpen {
		t.Fatalf("setup: %s", it.Status)
	}
	e.poll()
	if it := mustAwaiting(e, s); it.Status != model.StatusDone || it.ReplyOutcome != model.ReplyReplied {
		t.Fatalf("got %s/%s", it.Status, it.ReplyOutcome)
	}
}

// Review focus 3: an awaiting item and a reply owed in one conversation are
// neither duplicates nor does the awaiting item hide the owed reply.
func TestAwaitingNotADuplicateThread(t *testing.T) {
	e := newEnv(t) // category and outside on
	e.warm()
	m := mailwatch.SentMail{EntryID: "SENT1", MessageID: "<s1@mycompany.test>", ConversationID: "T1", SentOn: e.now.Add(-30 * time.Hour)}
	e.o.sent["T1"] = m.SentOn
	aw, _, err := e.c.CreateAwaiting(mailwatch.AwaitingCapture{Mail: m, To: mailwatch.Recipient{Name: "Ana Diaz", Addr: "ana@client-a.com", To: true},
		ToAddrs: []string{"ana@client-a.com"}, What: "confirm the venue", Due: e.now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	// Bo (not asked) writes in the thread: a reply owed to Bo.
	h := replyIn(e, 2, "T1", "bo@client-a.com", e.now.Add(-26*time.Hour))
	e.poll()
	owed := e.item(h)
	if owed.Status != model.StatusOpen || !owed.Reply {
		t.Fatalf("the awaiting item hid the owed reply: %+v", owed)
	}
	e.poll()
	if got, _ := e.c.Item(aw.ID); got.Status != model.StatusOpen {
		t.Fatalf("awaiting closed as a duplicate: %s/%s", got.Status, got.ReplyOutcome)
	}
	if got := e.item(h); got.Status != model.StatusOpen {
		t.Fatalf("owed reply closed: %s", got.Status)
	}
	if len(e.closedID) != 0 {
		t.Fatalf("closed %v", e.closedID)
	}
	if st := e.w.Status(); st.Waiting != 1 {
		t.Fatalf("Status.Waiting counts replies owed only: %d", st.Waiting)
	}
}

// Review focus 4: "Chase tomorrow" keeps its DueAt across polls, also after
// a clock restart.
func TestChaseTomorrowSurvivesPoll(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	useAI(e, goLiveAI())
	s := e.o.send(1, "C1", "ana@client-a.com", askBody, at(25, 14, 0))
	e.poll()
	e.runQueue()
	it := mustAwaiting(e, s)
	moved, err := e.c.ChaseTomorrow(it.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.poll()
	if got := mustAwaiting(e, s); !got.DueAt.Equal(*moved.DueAt) {
		t.Fatalf("poll moved the chase to %v, want %v", got.DueAt, moved.DueAt)
	}
	// After a restart, Chase tomorrow again holds.
	e.now = at(25, 17, 0)
	e.o.sent["C1"] = at(25, 16, 30)
	e.poll()
	if got := mustAwaiting(e, s); !got.DueAt.Equal(at(27, 16, 30)) {
		t.Fatalf("restart: due %v", got.DueAt)
	}
	moved, err = e.c.ChaseTomorrow(it.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		e.now = e.now.Add(5 * time.Minute)
		e.poll()
		if got := mustAwaiting(e, s); !got.DueAt.Equal(*moved.DueAt) {
			t.Fatalf("poll %d moved the chase to %v, want %v", i, got.DueAt, moved.DueAt)
		}
	}
}

// A flag on an email whose subject leaves no what is no ask.
func TestFlaggedEmptySubjectNoAwaiting(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	a := e.o.send(1, "C1", "ana@client-a.com", "Please see the attached plan.", at(25, 14, 0))
	flagSent(e, a, "RE:")
	b := e.o.send(2, "C2", "ana@client-a.com", "Please see the attached plan.", at(25, 14, 10))
	flagSent(e, b, "  ")
	e.poll()
	for _, s := range []mailwatch.SentMail{a, b} {
		if it, ok := awaitingOf(e, s); ok {
			t.Fatalf("%s: an empty subject makes no ask, got %q", s.EntryID, it.Text)
		}
	}
}

// Asks cut over MaxCreate count as over, as promises do.
func TestNewestCreatesCountsAsksOver(t *testing.T) {
	for _, c := range []struct{ caps, asks, wantCaps, wantAsks, over int }{
		{3, 4, 3, 4, 0},
		{52, 0, mailwatch.MaxCreate, 0, 2},
		{0, 53, 0, mailwatch.MaxCreate, 3},
		{51, 51, mailwatch.MaxCreate, mailwatch.MaxCreate, 2},
	} {
		caps, asks, over := mailwatch.NewestCreates(c.caps, c.asks)
		if caps != c.wantCaps || asks != c.wantAsks || over != c.over {
			t.Errorf("%d/%d: kept %d/%d over %d, want %d/%d over %d", c.caps, c.asks, caps, asks, over, c.wantCaps, c.wantAsks, c.over)
		}
	}
}

// restartCounter counts the watcher's RestartAwaiting calls.
type restartCounter struct {
	mailwatch.Items
	restarts int
}

func (r *restartCounter) RestartAwaiting(id string, wrote, due time.Time) error {
	r.restarts++
	return r.Items.RestartAwaiting(id, wrote, due)
}

// A sent time with sub-millisecond noise restarts the clock once, not on
// every poll (core keeps MailWroteSince to the millisecond).
func TestRestartIgnoresSubMillisecond(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	useAI(e, goLiveAI())
	s := e.o.send(1, "C1", "ana@client-a.com", askBody, at(25, 14, 0))
	e.poll()
	e.runQueue()
	rc := &restartCounter{Items: e.c}
	e.deps.Items = rc
	e.w = mailwatch.New(e.deps)
	e.now = at(25, 17, 0)
	e.o.sent["C1"] = at(25, 16, 30).Add(500 * time.Microsecond)
	e.poll()
	if it := mustAwaiting(e, s); !it.DueAt.Equal(at(27, 16, 30)) {
		t.Fatalf("due %v", it.DueAt)
	}
	e.now = at(25, 17, 5)
	e.poll()
	e.now = at(25, 17, 10)
	e.poll()
	if rc.restarts != 1 {
		t.Fatalf("RestartAwaiting called %d times, want once", rc.restarts)
	}
}

// A follow-up ask in the same conversation restarts the open item's clock
// and makes no second item.
func TestFollowUpAskRestartsNotDuplicates(t *testing.T) {
	buf := captureLog(t)
	e := newEnv(t)
	promisesOn(e)
	useAI(e, goLiveAI())
	s := e.o.send(1, "C1", "ana@client-a.com", askBody, at(25, 14, 0))
	e.poll()
	e.runQueue()
	first := mustAwaiting(e, s)

	e.now = at(25, 17, 0)
	follow := "Hi Ana," + nl + nl + "Just following up." + nl + nl + "Could you confirm the go-live date?" + nl + nl + "Thanks"
	s2 := e.o.send(2, "C1", "ana@client-a.com", follow, at(25, 16, 30))
	buf.Reset()
	e.poll()
	e.runQueue()
	if _, ok := awaitingOf(e, s2); ok {
		t.Fatal("a second awaiting item for the follow-up ask")
	}
	n := 0
	for _, it := range e.open() {
		if it.MailKind == model.MailKindAwaiting && it.MailConversation == "C1" {
			n++
		}
	}
	if n != 1 || countAwaiting(e) != 1 {
		t.Fatalf("open awaiting in C1: %d, in all: %d", n, countAwaiting(e))
	}
	it := mustAwaiting(e, s)
	if it.ID != first.ID || it.Status != model.StatusOpen || it.DueAt == nil || !it.DueAt.Equal(at(27, 16, 30)) {
		t.Fatalf("got %s due %v, want restarted to Fri 16:30", it.Status, it.DueAt)
	}
	if !e.seen(s2) {
		t.Fatal("the follow-up is still decided")
	}
	if out := buf.String(); !strings.Contains(out, "decided 1, created 0, left 0, asks 0, ") {
		t.Fatalf("the follow-up is no ask made: %s", out)
	}
}

// A colleague on the To line replying does not close the client's item;
// the client's reply does.
func TestColleagueReplyKeepsAwaitingOpen(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	useAI(e, goLiveAI())
	s := e.o.send(1, "C1", "ana@client-a.com", askBody, at(25, 14, 0))
	d := e.o.sentDet[s.EntryID]
	d.Recipients = append(d.Recipients, mailwatch.Recipient{Name: "Bo Lin", Addr: "bo@mycompany.test", To: true})
	e.o.sentDet[s.EntryID] = d
	e.poll()
	e.runQueue()
	it := mustAwaiting(e, s)
	if it.MailFrom != "ana@client-a.com" || !slices.Contains(it.MailTo, "bo@mycompany.test") {
		t.Fatalf("setup: from %q to %v", it.MailFrom, it.MailTo)
	}

	replyIn(e, 2, "C1", "Bo@MyCompany.test", at(25, 14, 30))
	e.poll()
	if got := mustAwaiting(e, s); got.Status != model.StatusOpen || len(e.closedID) != 0 {
		t.Fatalf("a colleague's reply closed it: %s/%s", got.Status, got.ReplyOutcome)
	}

	replyIn(e, 3, "C1", "ana@client-a.com", at(25, 14, 40))
	e.poll()
	if got := mustAwaiting(e, s); got.Status != model.StatusDone || got.ReplyOutcome != model.ReplyReplied {
		t.Fatalf("the client's reply: %s/%s", got.Status, got.ReplyOutcome)
	}
}
