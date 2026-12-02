package mailwatch_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"awesome-reminder/internal/mailwatch"
	"awesome-reminder/internal/model"
)

// I1: "You wrote to <Name> since" ends up the same with AI off (decided in
// the poll) and on (decided later by the worker).
func TestWroteSinceSameWithAndWithoutAI(t *testing.T) {
	type sends struct{ promise, later mailwatch.SentMail }
	scenarios := map[string]func(e *env) sends{
		"later email queued too": func(e *env) sends {
			p := e.o.send(1, "C1", "ana@client-a.com", "I'll get back to you by EOD.", e.now.Add(-2*time.Hour))
			l := e.o.send(2, "C9", "ana@client-a.com", "Another topic.", e.now.Add(-time.Hour))
			return sends{p, l}
		},
		"later email followed up in its own thread": func(e *env) sends {
			p := e.o.send(1, "C1", "ana@client-a.com", "I'll get back to you by EOD.", e.now.Add(-3*time.Hour))
			l := e.o.send(2, "C9", "ana@client-a.com", "Another topic.", e.now.Add(-2*time.Hour))
			e.o.send(3, "C9", "bo@client-b.com", "Looping in Bo.", e.now.Add(-time.Hour))
			return sends{p, l}
		},
	}
	for name, setup := range scenarios {
		t.Run(name, func(t *testing.T) {
			var got [2]*time.Time
			for i, on := range []bool{false, true} {
				e := newEnv(t)
				promisesOn(e)
				e.ai = fakeAI{on: on, promise: true}
				s := setup(e)
				e.poll()
				e.runQueue()
				it := promiseItem(t, e, s.promise)
				if it.MailWroteSince == nil || !it.MailWroteSince.Equal(s.later.SentOn.Truncate(time.Millisecond)) {
					t.Fatalf("AI %v: wrote since %v, want %v", on, it.MailWroteSince, s.later.SentOn)
				}
				got[i] = it.MailWroteSince
			}
			if !got[0].Equal(*got[1]) {
				t.Fatalf("AI off %v, AI on %v", got[0], got[1])
			}
		})
	}
}

// I1: the worker runs the delivery check for a later queued email and closes
// the promise when it delivers.
func TestWorkerDeliveryClosesPromise(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	e.ai = fakeAI{on: true, promise: true, delivers: true}
	p := e.o.send(1, "C1", "ana@client-a.com", "I'll get back to you by EOD.", e.now.Add(-2*time.Hour))
	e.o.send(2, "C9", "ana@client-a.com", "Here are the access details you asked for.", e.now.Add(-time.Hour))
	e.poll()
	e.ai.checks = 0 // the poll's own check happened before the promise existed
	e.runQueue()
	it := promiseItem(t, e, p)
	if it.Status != model.StatusDone || it.ReplyOutcome != model.ReplyReplied || e.ai.checks != 1 {
		t.Fatalf("got %s/%s checks %d", it.Status, it.ReplyOutcome, e.ai.checks)
	}
	if len(e.closedID) != 1 || e.closedID[0] != it.ID {
		t.Fatalf("closed %v", e.closedID)
	}
}

// I2: while the worker is on the model, the poll does no delivery check and
// notes "You wrote to <Name> since" instead.
func TestPollSkipsDeliveryWhileWorkerBusy(t *testing.T) {
	e := newEnv(t)
	promisesOn(e)
	p := e.o.send(1, "C1", "ana@client-a.com", "I'll get back to you by EOD.", e.now.Add(-time.Hour))
	e.poll() // rules alone
	e.ai = fakeAI{on: true, delivers: true}
	e.w.SetModelBusy(true)
	e.now = e.now.Add(10 * time.Minute)
	e.o.send(2, "C9", "ana@client-a.com", "Here are the access details you asked for.", e.now.Add(-time.Minute))
	e.poll()
	it := promiseItem(t, e, p)
	if e.ai.checks != 0 || it.Status != model.StatusOpen || it.MailWroteSince == nil {
		t.Fatalf("checks %d, got %+v", e.ai.checks, it)
	}
}

// I2: a slow delivery check ends before the poll's deadline: the poll
// succeeds and notes the later email.
func TestPollDeliveryEndsBeforeDeadline(t *testing.T) {
	defer mailwatch.SetAITimeLeft(time.Second)()
	e := newEnv(t)
	promisesOn(e)
	p := e.o.send(1, "C1", "ana@client-a.com", "I'll get back to you by EOD.", e.now.Add(-time.Hour))
	e.poll()
	e.ai = fakeAI{on: true, deliverBlock: true}
	e.now = e.now.Add(10 * time.Minute)
	e.o.send(2, "C9", "ana@client-a.com", "Here are the access details you asked for.", e.now.Add(-time.Minute))
	ctx, cancel := context.WithTimeout(context.Background(), 4500*time.Millisecond)
	defer cancel()
	if err := e.w.PollOnce(ctx); err != nil {
		t.Fatalf("poll failed: %v", err)
	}
	if it := promiseItem(t, e, p); e.ai.checks != 1 || it.MailWroteSince == nil {
		t.Fatalf("checks %d, got %+v", e.ai.checks, it)
	}
}

// I3: model failures are counted in the job, across a restart; the third
// decides it by the rules and the run goes on to the next job.
func TestPromiseQueueTriesThenRules(t *testing.T) {
	buf := captureLog(t)
	e := newEnv(t)
	promisesOn(e)
	e.ai = fakeAI{on: true, promise: true, what: "check and share more detail", failN: 3}
	a := e.o.send(1, "C1", "ana@client-a.com", "I'll get back to you by EOD.", e.now.Add(-2*time.Hour))
	b := e.o.send(2, "C2", "ana@client-a.com", noTimeReply, e.now.Add(-time.Hour))
	e.poll()
	e.runQueue() // try 1
	w2 := mailwatch.New(e.deps)
	w2.RunPromiseQueue(context.Background()) // try 2, after a restart
	if e.hasPromise(a) || len(w2.PromiseQueueKeys()) != 2 {
		t.Fatal("two failures keep the job")
	}
	w2.RunPromiseQueue(context.Background()) // try 3: rules, then b
	if it := promiseItem(t, e, a); it.Text != "Promised Ana Diaz: get back to them" {
		t.Fatalf("the rules decide after 3 failures: %q", it.Text)
	}
	if it := promiseItem(t, e, b); it.Text != "Promised Ana Diaz: check and share more detail" {
		t.Fatalf("the next job goes on with the model: %q", it.Text)
	}
	if e.ai.confirms != 4 || len(w2.PromiseQueueKeys()) != 0 {
		t.Fatalf("confirms %d, queue %q", e.ai.confirms, w2.PromiseQueueKeys())
	}
	if !strings.Contains(buf.String(), "mailwatch: promise queue: model failed 3 times, decided by rules") {
		t.Fatalf("log: %s", buf.String())
	}
}

// I3: a job over a working day old goes to the rules on its first failure.
func TestPromiseQueueOldJobRulesOnFailure(t *testing.T) {
	e := newEnv(t) // Wednesday 15:00
	promisesOn(e)
	e.ai = fakeAI{on: true, promise: true, failN: 100}
	s := e.o.send(1, "C1", "ana@client-a.com", "I will send the draft contract next week.", time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC))
	e.poll()
	e.runQueue()
	if !e.hasPromise(s) || e.ai.confirms != 1 || len(e.w.PromiseQueueKeys()) != 0 {
		t.Fatalf("confirms %d, queue %q", e.ai.confirms, e.w.PromiseQueueKeys())
	}
}

// M2: a worker run with more than 3 regular jobs is a burst: quiet, one card.
func TestWorkerBurstIsQuietWithOneCard(t *testing.T) {
	for _, n := range []int{2, 4} {
		e := newEnv(t)
		promisesOn(e)
		e.poll() // the first scan, with nothing to read
		e.now = e.now.Add(10 * time.Minute)
		e.ai = fakeAI{on: true, promise: true, what: "send it"}
		for i := range n {
			e.o.send(i, "C"+string(rune('a'+i)), "ana@client-a.com", "I'll get back to you by EOD.", e.now.Add(-time.Minute))
		}
		e.poll()
		e.promised = nil
		e.runQueue()
		if n == 2 && len(e.promised) != 0 {
			t.Fatalf("2 regular promises: cards %v", e.promised)
		}
		if n == 4 && (len(e.promised) != 1 || e.promised[0] != 4) {
			t.Fatalf("4 regular promises: cards %v, want one card for 4", e.promised)
		}
	}
}
