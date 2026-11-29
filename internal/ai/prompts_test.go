package ai

import (
	"context"
	"strings"
	"testing"
)

func readyRig(t *testing.T, reply func(ChatRequest) (string, error)) *rig {
	t.Helper()
	r := newRig(t, nil)
	_ = r.m.Install()
	r.waitState(t, "ready")
	r.eng.reply = reply
	return r
}

func TestConfirm(t *testing.T) {
	r := readyRig(t, func(ChatRequest) (string, error) {
		return `{"kind":"my promise","what":"send the revised quote","when_phrase":"by EOD"}`, nil
	})
	cands := []string{"I'll send the revised quote by EOD.", "a", "b", "c", "d", "e", "  "}
	v, err := r.m.Confirm(context.Background(), "Quote for the pilot", cands)
	if err != nil {
		t.Fatal(err)
	}
	if !v.IsPromise || v.What != "send the revised quote" || v.WhenPhrase != "by EOD" {
		t.Fatalf("%+v", v)
	}
	req := r.eng.requests()[0]
	if len(req.Schema) == 0 {
		t.Error("Confirm must use the JSON schema")
	}
	if strings.Contains(req.User, "6. e") || !strings.Contains(req.User, "5. d") || !strings.Contains(req.User, "Subject: Quote for the pilot") {
		t.Errorf("prompt:\n%s", req.User)
	}
}

func TestConfirmRejectsBadJSON(t *testing.T) {
	for _, reply := range []string{`{"kind": "my prom`, `{"kind":"maybe","what":"","when_phrase":""}`} {
		r := readyRig(t, func(ChatRequest) (string, error) { return reply, nil })
		if _, err := r.m.Confirm(context.Background(), "s", []string{"I'll check."}); err == nil {
			t.Fatalf("want an error for %s", reply)
		}
	}
}

func TestConfirmTrimsWhat(t *testing.T) {
	r := readyRig(t, func(ChatRequest) (string, error) {
		return `{"kind":"my promise","what":"send one two three four five six seven eight nine ten eleven twelve thirteen","when_phrase":"  next   week "}`, nil
	})
	v, err := r.m.Confirm(context.Background(), "s", []string{"I'll send it next week."})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(strings.Fields(v.What)); n != MaxWhatWords {
		t.Errorf("what has %d words: %q", n, v.What)
	}
	if v.WhenPhrase != "next week" {
		t.Errorf("when %q", v.WhenPhrase)
	}
}

func TestConfirmNotPromiseClears(t *testing.T) {
	r := readyRig(t, func(ChatRequest) (string, error) {
		return `{"kind":"polite closing","what":"let me know","when_phrase":"x"}`, nil
	})
	v, err := r.m.Confirm(context.Background(), "s", []string{"Let me know."})
	if err != nil || v != (Verdict{}) {
		t.Fatalf("%+v %v", v, err)
	}
	if v, err := r.m.Confirm(context.Background(), "s", nil); err != nil || v.IsPromise {
		t.Fatalf("no candidates: %+v %v", v, err)
	}
	if n := len(r.eng.requests()); n != 1 {
		t.Errorf("no candidates must not run the model (%d requests)", n)
	}
}

func TestSwitchesGate(t *testing.T) {
	r := readyRig(t, func(ChatRequest) (string, error) { return `{"kind":"polite closing","what":"","when_phrase":"","delivers":true,"bullets":["a"]}`, nil })
	_ = r.m.SetCheckPromises(false)
	if _, err := r.m.Confirm(context.Background(), "s", []string{"I'll check."}); err != ErrUnavailable {
		t.Errorf("Confirm with the switch off: %v", err)
	}
	if _, err := r.m.Delivers(context.Background(), "send it", "Here it is."); err != ErrUnavailable {
		t.Errorf("Delivers with the switch off: %v", err)
	}
	if _, err := r.m.SummarizeEmail(context.Background(), "Hello"); err != nil {
		t.Errorf("summaries are still on: %v", err)
	}
	_ = r.m.SetSummaries(false)
	if _, err := r.m.SummarizeDay(context.Background(), []string{"x"}); err != ErrUnavailable {
		t.Errorf("SummarizeDay off: %v", err)
	}
	if _, err := r.m.SummarizeDay(context.Background(), nil); err != ErrUnavailable {
		t.Errorf("SummarizeDay off, empty: %v", err)
	}
	if _, err := r.m.SummarizeEmail(context.Background(), "x"); err != ErrUnavailable {
		t.Errorf("SummarizeEmail off: %v", err)
	}
}

func TestNotInstalledIsUnavailable(t *testing.T) {
	r := newRig(t, nil)
	if _, err := r.m.Confirm(context.Background(), "s", []string{"I'll check."}); err != ErrUnavailable {
		t.Fatalf("%v", err)
	}
}

func TestDelivers(t *testing.T) {
	r := readyRig(t, func(ChatRequest) (string, error) { return `{"delivers":true}`, nil })
	ok, err := r.m.Delivers(context.Background(), "send the access details", "Here are the access details.")
	if err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
}

func TestSummarizeDayCap(t *testing.T) {
	long := strings.Repeat("You have a long meeting with the team today. ", 20) // 180 words
	r := readyRig(t, func(ChatRequest) (string, error) { return "**Brief:** " + long, nil })
	s, err := r.m.SummarizeDay(context.Background(), []string{"09:30-10:00 meeting: Standup", "", "due 17:30: Send the quote"})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(strings.Fields(s)); n > MaxSummaryWords {
		t.Errorf("%d words", n)
	}
	if !strings.HasSuffix(s, ".") || strings.Contains(s, "**") {
		t.Errorf("summary %q", s)
	}
	req := r.eng.requests()[0]
	if len(req.Schema) != 0 {
		t.Error("the day summary is plain text")
	}
	if !strings.Contains(req.User, "- 09:30-10:00 meeting: Standup\n- due 17:30: Send the quote\n") {
		t.Errorf("prompt:\n%s", req.User)
	}
}

func TestSummarizeDayNoSentenceEnd(t *testing.T) {
	r := readyRig(t, func(ChatRequest) (string, error) { return strings.Repeat("word ", 200), nil })
	s, err := r.m.SummarizeDay(context.Background(), []string{"x"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(s, "…") || len(strings.Fields(s)) != MaxSummaryWords {
		t.Errorf("%q", s)
	}
}

func TestSummarizeDayEmpty(t *testing.T) {
	r := readyRig(t, nil)
	s, err := r.m.SummarizeDay(context.Background(), []string{" ", ""})
	if err != nil || s != EmptyDay {
		t.Fatalf("%q %v", s, err)
	}
	if len(r.eng.requests()) != 0 {
		t.Error("an empty day must not run the model")
	}
}

func TestSummarizeEmail(t *testing.T) {
	r := readyRig(t, func(ChatRequest) (string, error) {
		return `{"bullets":["- They want the revised quote.","  ","**You promised** it by Friday.","c","d","e"]}`, nil
	})
	text := strings.Repeat("x", 10000)
	b, err := r.m.SummarizeEmail(context.Background(), text)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) != 4 || b[0] != "They want the revised quote." || b[1] != "You promised it by Friday." {
		t.Fatalf("%q", b)
	}
	if n := len(r.eng.requests()[0].User); n != maxEmailChars {
		t.Errorf("email sent with %d chars, want %d", n, maxEmailChars)
	}
	if _, err := r.m.SummarizeEmail(context.Background(), "   "); err == nil {
		t.Error("empty email should fail")
	}
}
