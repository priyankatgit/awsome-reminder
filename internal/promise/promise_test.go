package promise

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"awesome-reminder/internal/parser"
)

var testZone = time.FixedZone("Test", -5*3600)

// testSent is Wednesday 25 Nov 2026, 10:00, with an 18:00 end of day.
func testSent(t *testing.T) (time.Time, Options) {
	t.Helper()
	return time.Date(2026, 11, 25, 10, 0, 0, 0, testZone), Options{Loc: testZone, EndOfDay: parser.Clock{Hour: 18}}
}

func local(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := time.ParseInLocation("2006-01-02 15:04", s, testZone)
	if err != nil {
		t.Fatal(err)
	}
	return d.UTC()
}

func one(t *testing.T, body string, sentOn time.Time, opt Options) Candidate {
	t.Helper()
	cands := Find(body, sentOn, opt)
	if len(cands) != 1 {
		t.Fatalf("Find(%q) = %d candidates %+v, want 1", body, len(cands), cands)
	}
	return cands[0]
}

func TestDue(t *testing.T) {
	wed, opt := testSent(t)
	fri := time.Date(2026, 11, 27, 10, 0, 0, 0, testZone)
	evening := time.Date(2026, 11, 25, 19, 0, 0, 0, testZone)
	thu := time.Date(2026, 11, 26, 10, 0, 0, 0, testZone)
	three := opt
	three.DefaultWorkingDays = 3
	sunThu := opt
	sunThu.WorkDays = []time.Weekday{time.Sunday, time.Monday, time.Tuesday, time.Wednesday, time.Thursday}
	noLoc := Options{EndOfDay: parser.Clock{Hour: 18}}
	cases := []struct {
		name, body string
		sentOn     time.Time
		opt        Options
		due        string
		hasTime    bool
	}{
		{"EOD is end of day setting", "I'll send it by EOD.", wed, opt, "2026-11-25 18:00", true},
		{"tomorrow at end of day", "Will send the details tomorrow.", wed, opt, "2026-11-26 18:00", false},
		{"next week at end of day", "I'll share it next week.", wed, opt, "2026-11-30 18:00", false},
		{"early next week", "I'll share it early next week.", wed, opt, "2026-12-01 18:00", false},
		{"clock kept", "I'll send it by 3pm.", wed, opt, "2026-11-25 15:00", true},
		{"in N days at end of day", "I'll send it in 3 days.", wed, opt, "2026-11-28 18:00", false},
		{"no phrase: 2 working days", "I'll get back to you.", wed, opt, "2026-11-27 18:00", false},
		{"no phrase over a weekend", "I'll get back to you.", fri, opt, "2026-12-01 18:00", false},
		{"no phrase, N = 3", "I'll get back to you.", wed, three, "2026-11-30 18:00", false},
		{"no phrase, custom work days", "I'll get back to you.", thu, sunThu, "2026-11-30 18:00", false},
		{"tonight keeps the evening", "I'll send the minutes tonight.", wed, opt, "2026-11-25 20:00", true},
		{"today said after end of day", "I'll send it today.", evening, opt, "2026-11-25 20:00", false},
		{"location from SentOn", "Will send it tomorrow.", wed, noLoc, "2026-11-26 18:00", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := one(t, c.body, c.sentOn, c.opt)
			if want := local(t, c.due); !got.Due.Equal(want) || got.Due.Location() != time.UTC {
				t.Errorf("Due = %v, want %v (UTC)", got.Due.In(testZone), want.In(testZone))
			}
			if got.HasTime != c.hasTime {
				t.Errorf("HasTime = %v, want %v", got.HasTime, c.hasTime)
			}
		})
	}
}

func TestDefaultEndOfDay(t *testing.T) {
	wed, _ := testSent(t)
	got := one(t, "Will send it tomorrow.", wed, Options{})
	if want := local(t, "2026-11-26 17:00"); !got.Due.Equal(want) {
		t.Errorf("Due = %v, want %v", got.Due.In(testZone), want.In(testZone))
	}
}

func TestWhat(t *testing.T) {
	wed, opt := testSent(t)
	cases := []struct{ in, want string }{
		{"I'll send you the access details by tomorrow EOD.", "send them the access details"},
		{"I will be sharing the deck by Thursday.", "share the deck"},
		{"I'll try to fix it asap.", "fix it"},
		{"Let me dig into the logs and revert tomorrow morning.", "dig into the logs and revert"},
		{"I'll call you first thing tomorrow about the outage.", "call them about the outage"},
		{"Let me check with the team and get back to you by Friday.", "check with the team and get back to them"},
		{"Thanks, I'll review the PR and will merge it today.", "review the PR and merge it"},
		{"I'll send the SOW tomorrow, as discussed.", "send the SOW"},
		{"I will be able to share the numbers on Monday.", "share the numbers"},
		{"Will send your team the updated build as well.", "send their team the updated build"},
		{"Ok, I'll get back to you on the pricing by next week, thanks!", "get back to them on the pricing"},
		{"I will definitely send the minutes, the action items and the recording link to everyone on the call tomorrow.", "send the minutes, the action items and the recording link to everyone"},
	}
	for _, c := range cases {
		if got := one(t, c.in, wed, opt).What; got != c.want {
			t.Errorf("What(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestQuotedThreadIgnored(t *testing.T) {
	wed, opt := testSent(t)
	bodies := map[string]string{
		"on wrote two lines": "Hi Alex,\n\nI'll send the deck tomorrow.\n\nThanks\n\nOn Tue, 24 Nov 2026 at 09:12, Alex Doe <alex@example.com>\nwrote:\n> I will send the contract by Friday.\n> Will you confirm?",
		"from block":         "I'll send the deck tomorrow.\r\n\r\nFrom: Alex Doe <alex@example.com>\r\nSent: Tuesday, November 24, 2026 9:12 AM\r\nTo: Sam Roe\r\nSubject: RE: access\r\n\r\nI'll share the access details by Friday.",
		"original message":   "I'll send the deck tomorrow.\n-----Original Message-----\nI will send the contract by Friday.",
		"underscore line":    "I'll send the deck tomorrow.\n________________________________\nFrom: Alex Doe\nI will send the contract by Friday.",
		"quoted lines only":  "I'll send the deck tomorrow.\n> I will send the contract by Friday.",
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			if got := one(t, body, wed, opt); got.Sentence != "I'll send the deck tomorrow." {
				t.Errorf("Sentence = %q", got.Sentence)
			}
		})
	}
}

func TestHardWrapKeepsPhrase(t *testing.T) {
	wed, opt := testSent(t)
	got := one(t, "Hi Alex,\nI will send the details\nby tomorrow.\nThanks,\nSam", wed, opt)
	if got.WhenPhrase != "by tomorrow" || got.What != "send the details" {
		t.Errorf("got %+v", got)
	}
}

func TestStripQuoted(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"nothing to strip", "Hello\nI'll check.", "Hello\nI'll check."},
		{"on wrote one line", "Mine.\nOn Mon, Alex wrote:\nTheirs.", "Mine."},
		{"original", "Mine.\n----- Original Message -----\nTheirs.", "Mine."},
		{"forwarded", "Mine.\n---------- Forwarded message ---------\nTheirs.", "Mine."},
		{"begin forwarded", "Mine.\nBegin forwarded message:\nTheirs.", "Mine."},
		{"signature", "Mine.\n-- \nSam\nTheirs.", "Mine."},
		{"from inline header", "Mine.\nFrom: Alex Sent: Monday To: Sam\nTheirs.", "Mine."},
		{"from without header is text", "From: my side all good.\nI'll check.", "From: my side all good.\nI'll check."},
		{"on without wrote is text", "On Monday I'll check.\nThanks.", "On Monday I'll check.\nThanks."},
		{"quoted lines dropped", "Mine.\n> theirs\nMore mine.", "Mine.\nMore mine."},
	}
	for _, c := range cases {
		if got := StripQuoted(c.in); got != c.want {
			t.Errorf("%s: StripQuoted = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestSentences(t *testing.T) {
	in := "Hi Alex,\nThanks for the update. I'll send the logs, e.g. the app and db ones, by 5 p.m. today.\n- I will fix the bug\n- We'll deploy on Friday\n\nVisit example.com. Then reply! Sure? ok\nRegards"
	want := []string{
		"Hi Alex,",
		"Thanks for the update.",
		"I'll send the logs, e.g. the app and db ones, by 5 p.m. today.",
		"I will fix the bug",
		"We'll deploy on Friday",
		"Visit example.com.",
		"Then reply!",
		"Sure?",
		"ok Regards",
	}
	if got := Sentences(in); !reflect.DeepEqual(got, want) {
		t.Errorf("Sentences =\n%q\nwant\n%q", got, want)
	}
	if got := Sentences("  \n\n "); len(got) != 0 {
		t.Errorf("blank text gave %q", got)
	}
}

func TestPick(t *testing.T) {
	if _, ok := Pick(nil); ok {
		t.Error("Pick(nil) ok")
	}
	a := Candidate{Sentence: "a", Due: local(t, "2026-11-27 18:00")}
	b := Candidate{Sentence: "b", Due: local(t, "2026-11-26 18:00")}
	c := Candidate{Sentence: "c", Due: local(t, "2026-11-26 18:00")}
	if got, _ := Pick([]Candidate{a, b, c}); got.Sentence != "b" {
		t.Errorf("Pick = %q, want b (earliest, first on a tie)", got.Sentence)
	}
}

type fakeConfirmer struct {
	verdicts []Verdict
	err      error
	got      []string
	subject  string
}

func (f *fakeConfirmer) Confirm(_ context.Context, subject string, sentences []string) ([]Verdict, error) {
	f.subject, f.got = subject, sentences
	return f.verdicts, f.err
}

const detectBody = "Hi Sam,\nI'll send the deck tomorrow. I'll get back to you on pricing. Will do.\nThanks"

func TestDetectWithoutConfirmer(t *testing.T) {
	wed, opt := testSent(t)
	got, err := Detect(context.Background(), nil, "Deck", detectBody, wed, opt)
	if err != nil || len(got) != 1 || got[0].WhenPhrase != "tomorrow" {
		t.Fatalf("Detect = %+v, %v; want only the timed promise", got, err)
	}
}

func TestDetectWithConfirmer(t *testing.T) {
	wed, opt := testSent(t)
	f := &fakeConfirmer{verdicts: []Verdict{
		{IsPromise: false},
		{IsPromise: true, What: "send Sam the pricing sheet", WhenPhrase: "next week"},
	}}
	got, err := Detect(context.Background(), f, "Deck", detectBody, wed, opt)
	if err != nil {
		t.Fatal(err)
	}
	if f.subject != "Deck" || !reflect.DeepEqual(f.got, []string{"I'll send the deck tomorrow.", "I'll get back to you on pricing."}) {
		t.Errorf("confirmer saw %q %q", f.subject, f.got)
	}
	if len(got) != 1 {
		t.Fatalf("Detect = %+v, want 1", got)
	}
	c := got[0]
	if c.What != "send Sam the pricing sheet" || c.WhenPhrase != "next week" || !c.Due.Equal(local(t, "2026-11-30 18:00")) || c.HasTime {
		t.Errorf("got %+v", c)
	}
}

func TestDetectConfirmerKeepsRulePhraseWhenUnparsed(t *testing.T) {
	wed, opt := testSent(t)
	f := &fakeConfirmer{verdicts: []Verdict{{IsPromise: true, WhenPhrase: "whenever"}, {IsPromise: true}}}
	got, err := Detect(context.Background(), f, "", detectBody, wed, opt)
	if err != nil || len(got) != 2 {
		t.Fatalf("Detect = %+v, %v", got, err)
	}
	if got[0].WhenPhrase != "tomorrow" || got[0].What != "send the deck" {
		t.Errorf("first = %+v", got[0])
	}
	if got[1].WhenPhrase != "" || !got[1].Due.Equal(local(t, "2026-11-27 18:00")) {
		t.Errorf("untimed confirmed promise = %+v, want default due", got[1])
	}
}

func TestDetectConfirmerFailureFallsBack(t *testing.T) {
	wed, opt := testSent(t)
	boom := errors.New("model down")
	for name, f := range map[string]*fakeConfirmer{
		"error":       {err: boom},
		"wrong count": {verdicts: []Verdict{{IsPromise: true}}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := Detect(context.Background(), f, "", detectBody, wed, opt)
			if err == nil {
				t.Fatal("no error")
			}
			if f.err != nil && !errors.Is(err, boom) {
				t.Errorf("err = %v", err)
			}
			if len(got) != 1 || got[0].WhenPhrase != "tomorrow" {
				t.Errorf("fallback = %+v, want the rules-only result", got)
			}
		})
	}
}

func TestDetectSendsAtMostFive(t *testing.T) {
	wed, opt := testSent(t)
	var b strings.Builder
	for _, w := range []string{"deck", "logs", "notes", "quote", "plan", "invoice", "report"} {
		b.WriteString("I'll send the " + w + " tomorrow. ")
	}
	f := &fakeConfirmer{verdicts: make([]Verdict, MaxConfirm)}
	if _, err := Detect(context.Background(), f, "", b.String(), wed, opt); err != nil {
		t.Fatal(err)
	}
	if len(f.got) != MaxConfirm {
		t.Errorf("confirmer got %d sentences, want %d", len(f.got), MaxConfirm)
	}
}

func TestFindDeduplicates(t *testing.T) {
	wed, opt := testSent(t)
	if got := Find("I'll send it tomorrow.\n\nI'll send it tomorrow.", wed, opt); len(got) != 1 {
		t.Errorf("Find = %d candidates, want 1", len(got))
	}
}
