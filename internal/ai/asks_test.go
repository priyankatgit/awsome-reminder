package ai

import (
	"context"
	"strings"
	"testing"

	"awesome-reminder/internal/promise"
)

func TestConfirmQuestionIsAsk(t *testing.T) {
	r := readyRig(t, func(req ChatRequest) (string, error) {
		if strings.Contains(req.User, "Could you") {
			return `{"kind":"question or request","what":"confirm the date","when_phrase":""}`, nil
		}
		return `{"kind":"my promise","what":"send the quote","when_phrase":"by EOD"}`, nil
	})
	vs, err := r.m.Confirm(context.Background(), "s", []string{"Could you confirm the date?", "I'll send the quote by EOD."})
	if err != nil {
		t.Fatal(err)
	}
	if vs[0] != (promise.Verdict{Ask: true, What: "confirm the date"}) {
		t.Errorf("ask: %+v", vs[0])
	}
	if vs[1] != (promise.Verdict{IsPromise: true, What: "send the quote", WhenPhrase: "by EOD"}) {
		t.Errorf("promise: %+v", vs[1])
	}
}

func TestConfirmPromptAsksWhatLine(t *testing.T) {
	want := `- what: for "my promise", the promised action as a short command of at most 12 words; for "question or request", what the recipient is asked to do, as a short command of at most 12 words, such as "confirm the go-live date"; otherwise empty;`
	if !strings.Contains(confirmSystem, want+"\n- when_phrase") || PromptVersion != 5 {
		t.Errorf("prompt what line or version wrong (version %d)", PromptVersion)
	}
}
