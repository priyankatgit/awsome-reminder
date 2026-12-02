package promise

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// The real-shaped case (names and numbers made up): the "lets me" reply with
// an Outlook signature and the quoted thread under it.
const realShaped = "ok lets me check and provide more detail on that.\r\n\r\n" +
	"Thanks & Regards,\r\nSam Roe\r\nSenior Consultant | Acme Corp\r\nM: +91 98765 43210\r\n<mailto:sam.roe@acme.test>\r\n\r\n" +
	"From: Alex Doe <alex@client-a.test>\r\nSent: Tuesday, December 1, 2026 9:12 AM\r\nTo: Sam Roe\r\nSubject: RE: access\r\n\r\nCan you share more detail?"

func TestOwnSentencesRealShape(t *testing.T) {
	want := []string{"ok lets me check and provide more detail on that."}
	if got := OwnSentences(realShaped); !reflect.DeepEqual(got, want) {
		t.Errorf("OwnSentences = %q, want %q", got, want)
	}
}

func TestOwnSentencesDropsFiller(t *testing.T) {
	cases := []struct {
		name, body string
		want       []string
	}{
		{"greeting and sign-off", "Hi Alex,\n\nThe build is green now. It should be ready soon.\n\nBest regards,\nSam Roe\nAcme Corp",
			[]string{"The build is green now.", "It should be ready soon."}},
		{"long greeting", "Hello Mr. John Smith,\nThe numbers look right.\nCheers\nSam",
			[]string{"The numbers look right."}},
		{"contact lines", "The fix is out.\n\nWrite to sam@acme.test anytime.\n\nSee https://acme.test/status please.\n\nVisit www.acme.test today.\n\n" +
			"Call (555) 123-4567 anytime.\n\nmailto:sam now\n\nThe rest is fine.", []string{"The fix is out.", "The rest is fine."}},
		{"signature without a sign-off", "The fix is out.\nSam Roe\nSenior Consultant | Acme Corp\nM: +91 98765 43210", []string{"The fix is out."}},
		{"one-word sentences", "Sure. Done. The report is attached.\nSam",
			[]string{"The report is attached."}},
		{"sign-off variants", "The deck is attached.\nThanks and regards.\nNot this.", []string{"The deck is attached."}},
		{"thank you", "The deck is attached.\n\nThank you!\nNot this.", []string{"The deck is attached."}},
		{"thx", "The deck is attached.\nthx\nNot this.", []string{"The deck is attached."}},
		{"br", "The deck is attached.\nBR,\nNot this.", []string{"The deck is attached."}},
		{"thanks before any text is not the signature", "Hi Ana,\n\nThanks!\n\nIt will be ready by Friday.\n\nRegards,\nSam",
			[]string{"It will be ready by Friday."}},
		{"a date is not a phone number", "The release is on 12/12/2026 at 10:30.", []string{"The release is on 12/12/2026 at 10:30."}},
		{"duplicates once", "The fix is out.\n\nThe fix is out.", []string{"The fix is out."}},
		{"nothing", "Thanks,\nSam", nil},
		// Dates and ticket numbers are not phone numbers; a phone line is.
		{"dates and tickets kept", "The build will be ready on 15-12-2026.\nThe release is set for 2026-12-15.\n" +
			"Ticket INC0012345 will be closed today.\n(M) 960.1400.227",
			[]string{"The build will be ready on 15-12-2026.", "The release is set for 2026-12-15.", "Ticket INC0012345 will be closed today."}},
		{"name greeting before thanks", "Ana,\n\nThanks!\n\nThe build will be ready soon.", []string{"The build will be ready soon."}},
		{"good morning greeting", "Good morning Ana and team,\nThe build will be ready soon.", []string{"The build will be ready soon."}},
		{"thanks, as an opener", "Hi Ana,\n\nThanks,\nThe logs look clean so far, checking the rest with Raj.",
			[]string{"The logs look clean so far, checking the rest with Raj."}},
		{"thank you, as an opener", "Hi Ana,\n\nThank you,\nThe logs look clean so far, checking the rest with Raj.",
			[]string{"The logs look clean so far, checking the rest with Raj."}},
		{"regards, before any text is the signature", "Regards,\nSam Roe\nSenior Consultant", nil},
		{"many thanks signature alone", "Many thanks,\nSam Roe\nSenior Consultant", nil},
		{"many thanks signature", "The fix is out.\n\nMany thanks,\nSam Roe\nSenior Consultant", []string{"The fix is out."}},
		{"more sign-offs", "The fix is out.\nThanks again!\nSam Roe\nSenior Consultant", []string{"The fix is out."}},
		{"thanks in advance", "The fix is out.\nThanks in advance,\nSam Roe\nSenior Consultant", []string{"The fix is out."}},
		{"best wishes", "The fix is out.\nBest wishes.\nSam Roe\nSenior Consultant", []string{"The fix is out."}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := OwnSentences(c.body); !reflect.DeepEqual(got, c.want) {
				t.Errorf("OwnSentences = %q, want %q", got, c.want)
			}
		})
	}
}

func TestOwnSentencesRuleCandidatesFirst(t *testing.T) {
	body := "The build is green. It will be ready by Friday. I'll send the deck tomorrow. Our team will review it. " +
		"Can you check the logs? I will call you at +1 555 123 4567 on Monday. The notes are attached. The plan is fine."
	want := []string{
		"I'll send the deck tomorrow.",
		"I will call you at +1 555 123 4567 on Monday.", // a rule candidate is kept whatever it holds
		"The build is green.",
		"It will be ready by Friday.",
		"Our team will review it.",
	}
	got := OwnSentences(body)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("OwnSentences =\n%q\nwant\n%q", got, want)
	}
	if len(got) != MaxConfirm {
		t.Errorf("len %d, want the cap %d", len(got), MaxConfirm)
	}
}

func TestDetectAllConfirmsAnySentence(t *testing.T) {
	wed, opt := testSent(t)
	f := &fakeConfirmer{verdicts: []Verdict{{IsPromise: true}}}
	got, err := DetectAll(context.Background(), f, "Access", realShaped, wed, opt)
	if err != nil {
		t.Fatal(err)
	}
	if f.subject != "Access" || !reflect.DeepEqual(f.got, []string{"ok lets me check and provide more detail on that."}) {
		t.Errorf("confirmer saw %q %q", f.subject, f.got)
	}
	if len(got) != 1 {
		t.Fatalf("DetectAll = %+v, want 1", got)
	}
	if c := got[0]; c.Sentence != "ok lets me check and provide more detail on that." || c.What != "check and provide more detail on that" ||
		!c.Due.Equal(local(t, "2026-11-27 18:00")) || c.WhenPhrase != "" || c.HasTime {
		t.Errorf("got %+v", c)
	}
}

func TestDetectAllNonRuleSentence(t *testing.T) {
	wed, opt := testSent(t)
	body := "Hi Ana,\nThe report will reach you by courier along with the signed copies of the contract.\nThanks,\nSam"
	f := &fakeConfirmer{verdicts: []Verdict{{IsPromise: true}}}
	got, err := DetectAll(context.Background(), f, "", body, wed, opt)
	if err != nil || len(got) != 1 {
		t.Fatalf("DetectAll = %+v, %v", got, err)
	}
	c := got[0]
	if want := "The report will reach you by courier along with the signed copies"; c.What != want {
		t.Errorf("What = %q, want the sentence clipped to 12 words %q", c.What, want)
	}
	if !c.Due.Equal(local(t, "2026-11-27 18:00")) {
		t.Errorf("Due = %v, want the default", c.Due.In(testZone))
	}

	f = &fakeConfirmer{verdicts: []Verdict{{IsPromise: true, What: "send the report", WhenPhrase: "by Friday"}}}
	got, err = DetectAll(context.Background(), f, "", body, wed, opt)
	if err != nil || len(got) != 1 {
		t.Fatalf("DetectAll = %+v, %v", got, err)
	}
	if c := got[0]; c.What != "send the report" || c.WhenPhrase != "by Friday" || !c.Due.Equal(local(t, "2026-11-27 18:00")) {
		t.Errorf("got %+v", c)
	}
	f = &fakeConfirmer{verdicts: []Verdict{{IsPromise: true, WhenPhrase: "tomorrow"}}}
	if got, _ = DetectAll(context.Background(), f, "", body, wed, opt); len(got) != 1 || !got[0].Due.Equal(local(t, "2026-11-26 18:00")) {
		t.Errorf("a when-phrase resolves: %+v", got)
	}
}

func TestDetectAllKeepsRuleDue(t *testing.T) {
	wed, opt := testSent(t)
	f := &fakeConfirmer{verdicts: []Verdict{{IsPromise: true}, {IsPromise: false}}}
	got, err := DetectAll(context.Background(), f, "", "I'll send the deck tomorrow. The build is green.", wed, opt)
	if err != nil || len(got) != 1 {
		t.Fatalf("DetectAll = %+v, %v", got, err)
	}
	if c := got[0]; c.WhenPhrase != "tomorrow" || c.What != "send the deck" || !c.Due.Equal(local(t, "2026-11-26 18:00")) {
		t.Errorf("got %+v, want the rule's due and what", c)
	}
}

func TestDetectAllErrorGivesNothing(t *testing.T) {
	wed, opt := testSent(t)
	boom := errors.New("model down")
	for name, f := range map[string]*fakeConfirmer{
		"error":       {err: boom},
		"wrong count": {verdicts: []Verdict{{IsPromise: true}, {IsPromise: true}}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := DetectAll(context.Background(), f, "", detectBody, wed, opt)
			if err == nil || len(got) != 0 {
				t.Fatalf("DetectAll = %+v, %v; want no candidates and an error", got, err)
			}
			if f.err != nil && !errors.Is(err, boom) {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestDetectAllNothingToAsk(t *testing.T) {
	wed, opt := testSent(t)
	f := &fakeConfirmer{err: errors.New("not called")}
	if got, err := DetectAll(context.Background(), f, "", "Thanks,\nSam", wed, opt); err != nil || len(got) != 0 || f.got != nil {
		t.Fatalf("DetectAll = %+v, %v (asked %q)", got, err, f.got)
	}
	if got, err := DetectAll(context.Background(), nil, "", detectBody, wed, opt); err != nil || len(got) != 1 || !strings.Contains(got[0].Sentence, "tomorrow") {
		t.Fatalf("without a Confirmer the rules decide: %+v, %v", got, err)
	}
}
