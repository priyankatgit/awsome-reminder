package ai

import (
	"context"
	"strings"
	"testing"
)

func TestMeetingWindow(t *testing.T) {
	r := readyRig(t, func(req ChatRequest) (string, error) {
		return `{"summary_points":["- The **release** is on track.","  "],` +
			`"my_actions":[{"what":"send the error budget note to the team before the review","due_phrase":"by Thursday"},{"what":"  ","due_phrase":""}],` +
			`"others_actions":[{"who_hint":"","what":"move the retro"}],"decisions":["Retro moves to next week."]}`, nil
	})
	script := "[11:30] Others: Shall we start?\n" + strings.Repeat("[11:31] Me: word word word word word.\n", 600)
	n, err := r.m.MeetingWindow(context.Background(), script)
	if err != nil {
		t.Fatal(err)
	}
	if len(n.SummaryPoints) != 1 || n.SummaryPoints[0] != "The release is on track." {
		t.Fatalf("points %q", n.SummaryPoints)
	}
	if len(n.MyActions) != 1 || n.MyActions[0].DuePhrase != "by Thursday" || len(strings.Fields(n.MyActions[0].What)) > MaxWhatWords {
		t.Fatalf("mine %+v", n.MyActions)
	}
	if len(n.OthersActions) != 1 || len(n.Decisions) != 1 {
		t.Fatalf("%+v", n)
	}
	req := r.eng.requests()[0]
	if got := len(strings.Fields(req.User)); got > MaxMeetingWindowWords {
		t.Fatalf("sent %d words", got)
	}
	if !strings.HasPrefix(req.User, "[11:30] Others: Shall we start?") || req.Schema == nil {
		t.Fatal("window not sent as script lines with a schema")
	}
	_ = r.m.SetSummaries(false)
	if _, err := r.m.MeetingWindow(context.Background(), script); err != ErrUnavailable {
		t.Fatalf("switch off: %v", err)
	}
}

func TestMeetingWindowBadJSON(t *testing.T) {
	r := readyRig(t, func(ChatRequest) (string, error) { return `{"summary_points":`, nil })
	if _, err := r.m.MeetingWindow(context.Background(), "[1:00] Me: hi"); err == nil {
		t.Fatal("bad JSON accepted")
	}
}

func TestMeetingSummary(t *testing.T) {
	r := readyRig(t, func(ChatRequest) (string, error) {
		return `{"bullets":["a","b","c","d","e","f","g","h"]}`, nil
	})
	b, err := r.m.MeetingSummary(context.Background(), []string{"one", "", "two"})
	if err != nil || len(b) != 8 {
		t.Fatalf("%q %v", b, err)
	}
	if u := r.eng.requests()[0].User; u != "- one\n- two\n" {
		t.Fatalf("sent %q", u)
	}
	if _, err := r.m.MeetingSummary(context.Background(), nil); err == nil {
		t.Fatal("no points should fail")
	}
}

func TestMeetingWindowDropsInCallActions(t *testing.T) {
	r := readyRig(t, func(ChatRequest) (string, error) {
		return `{"summary_points":[],"my_actions":[{"what":"let me share my screen","due_phrase":""},{"what":"unmute","due_phrase":""},{"what":"send the screenshots of the screen","due_phrase":"today"}],` +
			`"others_actions":[{"who_hint":"Others","what":"book the room"}],"decisions":[]}`, nil
	})
	n, err := r.m.MeetingWindow(context.Background(), "[1:00] Me: hi")
	if err != nil {
		t.Fatal(err)
	}
	if len(n.MyActions) != 1 || n.MyActions[0].What != "send the screenshots of the screen" || n.OthersActions[0].WhoHint != "" {
		t.Fatalf("%+v", n)
	}
}
