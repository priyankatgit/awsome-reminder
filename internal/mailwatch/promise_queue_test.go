package mailwatch_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"reflect"
	"strings"
	"testing"
	"time"

	"awesome-reminder/internal/core"
	"awesome-reminder/internal/mailwatch"
	"awesome-reminder/internal/model"
	"awesome-reminder/internal/settings"
)

// noTimeReply is the real-shaped reply the rules alone never make a
// promise of: no time phrase (names and numbers made up).
const noTimeReply = "Hi Ana," + nl + nl + "ok lets me check and provide more detail on that." + nl + nl +
	"Thanks & Regards," + nl + "Sam Roe" + nl + "M: +91 98765 43210" + nl + "mailto:sam.roe@mycompany.test"

func (e *env) seen(s mailwatch.SentMail) bool {
	e.t.Helper()
	ok, err := e.c.SentSeen(s.Key())
	if err != nil {
		e.t.Fatal(err)
	}
	return ok
}

func (e *env) hasPromise(s mailwatch.SentMail) bool {
	_, err := e.c.Item(core.MailItemID(s.Key() + "#promise"))
	return err == nil
}

func (e *env) runQueue() {
	e.w.RunPromiseQueue(context.Background())
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(old) })
	return &buf
}

func TestAIQueuesSentMailOutsideThePoll(t *testing.T) {
	e := newEnv(t) // Wednesday 25 Nov 15:00 UTC
	promisesOn(e)
	e.ai = fakeAI{on: true, promise: true, what: "share more detail on the access"}
	s := e.o.send(1, "C1", "ana@client-a.com", noTimeReply, e.now.Add(-time.Hour))
	e.poll()
	if e.ai.confirms != 0 {
		t.Fatalf("the poll asked the model %d times", e.ai.confirms)
	}
	if e.hasPromise(s) || e.seen(s) {
		t.Fatal("a queued email is neither decided nor marked read in the poll")
	}
	if keys := e.w.PromiseQueueKeys(); !reflect.DeepEqual(keys, []string{s.Key()}) {
		t.Fatalf("queue %q", keys)
	}
	opens := e.o.sentOpen
	e.poll()
	if e.o.sentOpen != opens || len(e.w.PromiseQueueKeys()) != 1 {
		t.Fatal("a queued email is not opened or queued again")
	}

	e.runQueue()
	it := promiseItem(t, e, s)
	if it.Text != "Promised Ana Diaz: share more detail on the access" {
		t.Fatalf("text %q", it.Text)
	}
	if want := time.Date(2026, 11, 27, 17, 30, 0, 0, time.UTC); it.DueAt == nil || !it.DueAt.Equal(want) {
		t.Fatalf("due %v, want the default 2 working days %v", it.DueAt, want)
	}
	if !reflect.DeepEqual(e.ai.asked, [][]string{{"ok lets me check and provide more detail on that."}}) {
		t.Fatalf("the model saw %q", e.ai.asked)
	}
	if !e.seen(s) || len(e.w.PromiseQueueKeys()) != 0 {
		t.Fatal("a decided email is marked read and leaves the queue")
	}
	if len(e.promised) != 1 || e.promised[0] != 1 {
		t.Fatalf("the first scan is quiet with one card: %v", e.promised)
	}
}

func TestPromiseQueueModelErrorRetries(t *testing.T) {
	buf := captureLog(t)
	e := newEnv(t)
	promisesOn(e)
	e.ai = fakeAI{on: true, promise: true, err: errors.New("model timed out")}
	s := e.o.send(1, "C1", "ana@client-a.com", noTimeReply, e.now.Add(-time.Hour))
	e.poll()
	e.runQueue()
	if e.hasPromise(s) || e.seen(s) || len(e.w.PromiseQueueKeys()) != 1 {
		t.Fatal("a model error keeps the job queued")
	}
	if !strings.Contains(buf.String(), "mailwatch: promise queue: model check failed (1 left)") {
		t.Fatalf("log: %s", buf.String())
	}
	e.ai.err = nil
	e.runQueue()
	if !e.hasPromise(s) || !e.seen(s) || len(e.w.PromiseQueueKeys()) != 0 {
		t.Fatal("the next run decides it")
	}
	if e.ai.confirms != 2 {
		t.Fatalf("confirms %d", e.ai.confirms)
	}
	out := buf.String()
	if !strings.Contains(out, "mailwatch: promise queue: decided 1, created 1, left 0, ") {
		t.Fatalf("log: %s", out)
	}
	for _, bad := range []string{"ana", "client-a", "access", "lets me", "detail", "sam", "98765"} {
		if strings.Contains(strings.ToLower(out), bad) {
			t.Fatalf("log leaks %q: %s", bad, out)
		}
	}
}

func TestPromiseQueueRulesWhenAIOff(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	e.ai = fakeAI{on: true, promise: true, what: "the model's what"}
	timed := e.o.send(1, "C1", "ana@client-a.com", "I'll get back to you by EOD.", e.now.Add(-2*time.Hour))
	untimed := e.o.send(2, "C2", "ana@client-a.com", noTimeReply, e.now.Add(-time.Hour))
	e.poll()
	e.ai.on = false // AI switched off (or removed) before the worker runs
	e.runQueue()
	if it := promiseItem(t, e, timed); it.Text != "Promised Ana Diaz: get back to them" {
		t.Fatalf("the rules decide: %q", it.Text)
	}
	if e.hasPromise(untimed) {
		t.Fatal("the rules alone need a time phrase")
	}
	if e.ai.confirms != 0 || !e.seen(timed) || !e.seen(untimed) || len(e.w.PromiseQueueKeys()) != 0 {
		t.Fatalf("confirms %d, queue %q", e.ai.confirms, e.w.PromiseQueueKeys())
	}
}

func TestPromiseQueueAISwitchedOffMidCheck(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	e.ai = fakeAI{on: true, offOnConfirm: true}
	s := e.o.send(1, "C1", "ana@client-a.com", "I'll get back to you by EOD.", e.now.Add(-time.Hour))
	e.poll()
	e.runQueue()
	if !e.hasPromise(s) || !e.seen(s) || len(e.w.PromiseQueueKeys()) != 0 {
		t.Fatal("AI gone mid-check: the rules decide the job")
	}
}

func TestPromiseQueueSurvivesRestart(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	e.ai = fakeAI{on: true, promise: true, what: "check and share more detail"}
	s := e.o.send(1, "C1", "ana@client-a.com", noTimeReply, e.now.Add(-time.Hour))
	e.poll()
	w2 := mailwatch.New(e.deps) // the app restarted: same data, new watcher
	if keys := w2.PromiseQueueKeys(); !reflect.DeepEqual(keys, []string{s.Key()}) {
		t.Fatalf("queue after restart %q", keys)
	}
	w2.RunPromiseQueue(context.Background())
	if it := promiseItem(t, e, s); it.Text != "Promised Ana Diaz: check and share more detail" {
		t.Fatalf("text %q", it.Text)
	}
}

func TestPromiseNotToClientNeverQueued(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	e.ai = fakeAI{on: true, promise: true}
	internal := e.o.send(1, "C1", "boss@mycompany.test", noTimeReply, e.now.Add(-3*time.Hour))
	followed := e.o.send(2, "C2", "ana@client-a.com", noTimeReply, e.now.Add(-2*time.Hour))
	later := e.o.send(3, "C2", "ana@client-a.com", "Here it is.", e.now.Add(-time.Hour))
	e.poll()
	if !e.seen(internal) || !e.seen(followed) {
		t.Fatal("not to a client, or followed up in its thread: marked read")
	}
	if keys := e.w.PromiseQueueKeys(); !reflect.DeepEqual(keys, []string{later.Key()}) {
		t.Fatalf("queue %q, want only the latest client email", keys)
	}
	if e.ai.confirms != 0 {
		t.Fatal("no model call in the poll")
	}
}

func TestQueuedMailFollowedUpLeavesTheQueue(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	e.ai = fakeAI{on: true, promise: true}
	s := e.o.send(1, "C1", "ana@client-a.com", noTimeReply, e.now.Add(-2*time.Hour))
	e.poll()
	e.now = e.now.Add(10 * time.Minute)
	e.o.send(2, "C1", "ana@client-a.com", "Here are the details.", e.now.Add(-time.Minute))
	e.poll()
	if !e.seen(s) || slicesContains(e.w.PromiseQueueKeys(), s.Key()) {
		t.Fatal("a queued email followed up in its thread is marked read and leaves the queue")
	}
	e.runQueue()
	if e.hasPromise(s) {
		t.Fatal("no promise for an email already followed up")
	}
}

func slicesContains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func TestPromiseQueueCap50(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	e.ai = fakeAI{on: true, promise: true}
	var sent []mailwatch.SentMail
	for i := range 60 {
		sent = append(sent, e.o.send(i, fmt.Sprintf("C%d", i), "ana@client-a.com", "I'll get back to you by EOD.", e.now.Add(-time.Duration(120-i)*time.Minute)))
	}
	for range 3 { // 25 sent emails opened per poll
		e.poll()
	}
	keys := e.w.PromiseQueueKeys()
	if len(keys) != 50 || keys[0] != sent[10].Key() || keys[49] != sent[59].Key() {
		t.Fatalf("queue has %d jobs: %q", len(keys), keys)
	}
	for _, s := range sent[:10] {
		if !e.hasPromise(s) || !e.seen(s) {
			t.Fatalf("%s: the oldest over the cap are decided by the rules", s.EntryID)
		}
	}
	if e.hasPromise(sent[10]) || e.ai.confirms != 0 {
		t.Fatal("the rest wait for the model")
	}
}

func TestPromiseQueueClearedWhenSwitchedOff(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	e.ai = fakeAI{on: true, promise: true}
	s := e.o.send(1, "C1", "ana@client-a.com", noTimeReply, e.now.Add(-time.Hour))
	e.poll()
	e.setMail(func(m *settings.Mail) { m.PromisesOn = false })
	e.runQueue() // switched off: the worker decides nothing
	if e.hasPromise(s) || e.ai.confirms != 0 {
		t.Fatal("promises off: nothing is decided")
	}
	e.poll()
	if keys := e.w.PromiseQueueKeys(); len(keys) != 0 {
		t.Fatalf("switching promises off clears the queue: %q", keys)
	}
}

// Run decides the queue on its own goroutine after a poll, and stops with
// the watcher, leaving an unfinished job queued.
func TestRunWorkerInBackgroundAndStop(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	e.ai = fakeAI{on: true, promise: true, started: make(chan struct{}, 1)}
	s := e.o.send(1, "C1", "ana@client-a.com", noTimeReply, e.now.Add(-time.Hour))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.w.Run(ctx)
	}()
	select {
	case <-e.ai.started:
	case <-time.After(10 * time.Second):
		cancel()
		t.Fatal("the worker did not start after the poll")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after the watcher stopped")
	}
	if e.hasPromise(s) || e.seen(s) || len(e.w.PromiseQueueKeys()) != 1 {
		t.Fatal("a job cut short by the stop stays queued")
	}

	// On the next start the queue is decided without a new sent email.
	e.ai = fakeAI{on: true, promise: true, what: "share more detail"}
	e.o.running = false // Outlook closed: the worker needs no Outlook
	ctx, cancel = context.WithCancel(context.Background())
	done = make(chan struct{})
	go func() {
		defer close(done)
		e.w.Run(ctx)
	}()
	defer func() { cancel(); <-done }() // before the store closes
	deadline := time.Now().Add(10 * time.Second)
	for !e.hasPromise(s) {
		if time.Now().After(deadline) {
			t.Fatal("the queue was not decided at start-up")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if it := promiseItem(t, e, s); it.Status != model.StatusOpen {
		t.Fatalf("got %+v", it)
	}
}
