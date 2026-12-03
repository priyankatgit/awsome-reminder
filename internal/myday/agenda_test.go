package myday

import (
	"reflect"
	"strings"
	"testing"
)

func TestAgendaTeamsInvite(t *testing.T) {
	body := "Hi all,\r\n\r\nReview Q3 numbers\r\nAgree the   January rollout plan\r\n\r\n" +
		strings.Repeat("_", 80) + "\r\nMicrosoft Teams meeting\r\nJoin on your computer, mobile app or room device\r\n" +
		"Click here to join the meeting\r\nMeeting ID: 123 456\r\nPasscode: abc\r\nNotes after footer"
	want := []string{"Review Q3 numbers", "Agree the January rollout plan"}
	if got := AgendaLines(body); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestAgendaOnlyBoilerplate(t *testing.T) {
	for _, body := range []string{"Microsoft Teams meeting\nJoin on your computer\nMeeting ID: 1", ""} {
		got := AgendaLines(body)
		if got == nil || len(got) != 0 {
			t.Fatalf("body %q: got %#v, want empty non-nil", body, got)
		}
	}
}

func TestAgendaCaps(t *testing.T) {
	got := AgendaLines("one\ntwo\nthree\nfour\nfive")
	if !reflect.DeepEqual(got, []string{"one", "two", "three"}) {
		t.Fatalf("got %q", got)
	}
	long := AgendaLines(strings.Repeat("x", 200))
	if len(long) != 1 {
		t.Fatalf("got %q", long)
	}
	r := []rune(long[0])
	if len(r) != 120 || r[119] != '…' {
		t.Fatalf("got %d runes, last %q", len(r), string(r[len(r)-1]))
	}
}

func TestAgendaDropsUrlsAndGreetings(t *testing.T) {
	long := "Hi Sam, please bring the Q3 deck and the numbers from finance for review"
	body := strings.Join([]string{"https://acme.com/doc", "<https://x.y/z>", "www.acme.com",
		"Hello team", "Dear Priya,", long, "Bring the deck"}, "\n")
	want := []string{long, "Bring the deck"}
	if got := AgendaLines(body); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestAgendaStopsAtRule(t *testing.T) {
	for _, rule := range []string{"-----", "=====", "_____"} {
		got := AgendaLines("Topic one\n" + rule + "\nTopic two")
		if !reflect.DeepEqual(got, []string{"Topic one"}) {
			t.Fatalf("rule %q: got %q", rule, got)
		}
	}
	got := AgendaLines("a - b")
	if !reflect.DeepEqual(got, []string{"a - b"}) {
		t.Fatalf("got %q", got)
	}
}

func TestAgendaZoom(t *testing.T) {
	got := AgendaLines("Sync on launch\nJoin Zoom Meeting\nhttps://zoom.us/j/1\nDial in: +1")
	if !reflect.DeepEqual(got, []string{"Sync on launch"}) {
		t.Fatalf("got %q", got)
	}
}

func TestAgendaPolish(t *testing.T) {
	if got := AgendaLines("Topic\nMEETING ID: 1\nafter"); !reflect.DeepEqual(got, []string{"Topic"}) {
		t.Fatalf("upper-case marker: %q", got)
	}
	if got := AgendaLines("Good morning team,\nPlan"); !reflect.DeepEqual(got, []string{"Plan"}) {
		t.Fatalf("good morning: %q", got)
	}
	if got := AgendaLines("One\rTwo\r\rThree"); !reflect.DeepEqual(got, []string{"One", "Two", "Three"}) {
		t.Fatalf("lone CR: %q", got)
	}
	got := AgendaLines(strings.Repeat("a", 118) + " " + strings.Repeat("b", 20))
	if len(got) != 1 || got[0] != strings.Repeat("a", 118)+"…" {
		t.Fatalf("clip with space: %q", got)
	}
}
