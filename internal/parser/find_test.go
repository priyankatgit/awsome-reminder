package parser

import (
	"testing"
	"time"
)

func TestFindWhen(t *testing.T) {
	now, cfg := testNow(t) // Wed 2026-11-25 10:00 New York
	cfg.EndOfDay = Clock{18, 0}
	cases := []struct {
		in, phrase, due string
		hasTime         bool
	}{
		{"will send by EOD.", "by EOD", "2026-11-25 18:00", true},
		{"will send it by end of the day", "by end of the day", "2026-11-25 18:00", true},
		{"done by the end of day", "by the end of day", "2026-11-25 18:00", true},
		{"COB tomorrow works", "COB tomorrow", "2026-11-26 18:00", true},
		{"tomorrow close of business", "tomorrow close of business", "2026-11-26 18:00", true},
		{"by tomorrow, promise", "by tomorrow", "2026-11-26 09:00", false},
		{"early next week for sure", "early next week", "2026-12-01 09:00", false},
		{"later this week", "later this week", "2026-11-27 09:00", false},
		{"sometime this week", "this week", "2026-11-27 09:00", false},
		{"by end of the week", "by end of the week", "2026-11-27 09:00", false},
		{"by EOW", "by EOW", "2026-11-27 09:00", false},
		{"in a couple of days", "in a couple of days", "2026-11-27 10:00", false},
		{"in a couple days", "in a couple days", "2026-11-27 10:00", false},
		{"in a few days", "in a few days", "2026-11-28 10:00", false},
		{"in a couple of hours", "in a couple of hours", "2026-11-25 12:00", true},
		{"by Fri", "by Fri", "2026-11-27 09:00", false},
		{"by Friday, if all goes well", "by Friday", "2026-11-27 09:00", false},
		{"(next week)", "next week", "2026-11-30 09:00", false},
		{"in 2 hours", "in 2 hours", "2026-11-25 12:00", true},
		{"send it tonight", "tonight", "2026-11-25 20:00", true},
		{"at 3pm today", "at 3pm today", "2026-11-25 15:00", true},
		{"on Monday's call", "", "", false},
	}
	for _, c := range cases {
		t.Run(c.in, func(t *testing.T) {
			w, ok := FindWhen(c.in, now, cfg)
			if c.phrase == "" {
				if ok {
					t.Fatalf("found %+v, want nothing", w)
				}
				return
			}
			if !ok {
				t.Fatalf("nothing found, want %q", c.phrase)
			}
			if w.Phrase != c.phrase {
				t.Errorf("Phrase = %q, want %q", w.Phrase, c.phrase)
			}
			if want := localDue(t, c.due, cfg.Loc); !w.Due.Equal(want) || w.Due.Location() != time.UTC {
				t.Errorf("Due = %v, want %v (UTC)", w.Due.In(cfg.Loc), want.In(cfg.Loc))
			}
			if w.HasTime != c.hasTime {
				t.Errorf("HasTime = %v, want %v", w.HasTime, c.hasTime)
			}
		})
	}
}

func TestFindWhenNone(t *testing.T) {
	now, cfg := testNow(t)
	for _, in := range []string{"", "no time here", "buy 5 apples", "read john 3:16"} {
		if w, ok := FindWhen(in, now, cfg); ok {
			t.Errorf("FindWhen(%q) = %+v, want none", in, w)
		}
	}
}

// The zero EndOfDay keeps the capture box's 17:00 for "eod", and the prose
// phrases stay plain text in Parse, so quick-capture parses do not change.
func TestParseUnchangedByProsePhrases(t *testing.T) {
	now, cfg := testNow(t)
	r := Parse("eod push branch", now, cfg)
	if r.Text != "push branch" || r.DueAt == nil || !r.DueAt.Equal(localDue(t, "2026-11-25 17:00", cfg.Loc)) {
		t.Errorf("eod: %q %v", r.Text, r.DueAt)
	}
	for _, c := range []struct{ in, text, due string }{
		{"cob push branch", "cob push branch", ""},
		{"write end of day report tomorrow", "write end of day report", "2026-11-26 09:00"},
		{"review this week numbers tomorrow", "review this week numbers", "2026-11-26 09:00"},
		{"later this week sync", "later this week sync", ""},
		{"in a few days check", "in a few days check", ""},
		{"by fri send", "by fri send", ""},
	} {
		r := Parse(c.in, now, cfg)
		if r.Text != c.text {
			t.Errorf("%q: Text = %q, want %q", c.in, r.Text, c.text)
		}
		switch {
		case c.due == "" && r.DueAt != nil:
			t.Errorf("%q: DueAt = %v, want nil", c.in, r.DueAt)
		case c.due != "" && (r.DueAt == nil || !r.DueAt.Equal(localDue(t, c.due, cfg.Loc))):
			t.Errorf("%q: DueAt = %v, want %s", c.in, r.DueAt, c.due)
		}
	}
	cfg.EndOfDay = Clock{18, 30}
	if r := Parse("eod push branch", now, cfg); r.DueAt == nil || !r.DueAt.Equal(localDue(t, "2026-11-25 18:30", cfg.Loc)) {
		t.Errorf("EndOfDay setting ignored: %v", r.DueAt)
	}
}
