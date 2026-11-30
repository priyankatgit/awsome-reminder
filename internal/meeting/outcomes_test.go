package meeting

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"awesome-reminder/internal/ai"
	"awesome-reminder/internal/parser"
)

// fakeAI answers each window with notes from notes(window index).
type fakeAI struct {
	notes   func(i int, script string) (ai.MeetingNotes, error)
	merged  []string
	mergeIn []string
	windows []string
}

func (f *fakeAI) MeetingWindow(_ context.Context, script string) (ai.MeetingNotes, error) {
	f.windows = append(f.windows, script)
	return f.notes(len(f.windows)-1, script)
}

func (f *fakeAI) MeetingSummary(_ context.Context, points []string) ([]string, error) {
	f.mergeIn = points
	return f.merged, nil
}

// A Tuesday-morning meeting in UTC, so due dates are exact.
var mStart = time.Date(2026, 12, 1, 11, 30, 0, 0, time.UTC)

func utcTimes() parser.Config {
	return parser.Config{Loc: time.UTC, EndOfDay: parser.Clock{Hour: 18}, NextWeekDay: time.Monday}
}

func script(n int) []Line {
	var out []Line
	for i := 0; i < n; i++ {
		who := WhoOthers
		if i%2 == 0 {
			who = WhoMe
		}
		out = append(out, Line{At: mStart.Add(time.Duration(i) * time.Minute), Who: who, Text: strings.Repeat("word ", 48) + "end."})
	}
	return out
}

func TestWindowsRespectBudget(t *testing.T) {
	lines := script(500) // about 25,000 words: a 3-hour meeting
	wins := Windows(lines, ai.MaxMeetingWindowWords)
	total := 0
	for i, w := range wins {
		n := 0
		for _, l := range w {
			n += ai.LineWords(l.Text)
		}
		if n > ai.MaxMeetingWindowWords {
			t.Fatalf("window %d counts %d", i, n)
		}
		total += len(w)
	}
	if total != len(lines) || len(wins) < 20 || len(wins) > 24 {
		t.Fatalf("%d windows covering %d lines", len(wins), total)
	}
	if got := Windows([]Line{{Text: strings.Repeat("w ", 5000)}}, 100); len(got) != 1 {
		t.Fatal("an over-long line must still be a window")
	}
}

func TestExtractorMergesWindows(t *testing.T) {
	f := &fakeAI{merged: []string{"Release is on track.", "Retro moves."}}
	f.notes = func(i int, _ string) (ai.MeetingNotes, error) {
		return ai.MeetingNotes{
			SummaryPoints: []string{fmt.Sprintf("point %d", i)},
			MyActions:     []ai.MeetingAction{{What: "send the deck", DuePhrase: "by Friday"}, {What: "check the error budget", DuePhrase: ""}},
			OthersActions: []ai.OthersAction{{WhoHint: "Priya", What: "book the room"}},
			Decisions:     []string{"Retro moves to next week."},
		}, nil
	}
	var progress []int
	x := &Extractor{AI: f, Times: utcTimes, Words: 300, OnWindow: func(d, _ int) { progress = append(progress, d) }}
	o, err := x.Extract(context.Background(), mStart, script(20))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.windows) < 3 || len(progress) != len(f.windows) {
		t.Fatalf("%d windows, progress %v", len(f.windows), progress)
	}
	if len(f.mergeIn) != len(f.windows) || strings.Join(o.Summary, "|") != "Release is on track.|Retro moves." {
		t.Fatalf("merge in %q, summary %q", f.mergeIn, o.Summary)
	}
	if len(o.Mine) != 2 || o.Mine[0].What != "Send the deck" || len(o.Others) != 1 || len(o.Decisions) != 1 || o.FromRules {
		t.Fatalf("de-duplication: %+v", o)
	}
	want := time.Date(2026, 12, 4, 18, 0, 0, 0, time.UTC) // Friday, end of day
	if o.Mine[0].Due == nil || !o.Mine[0].Due.Equal(want) || o.Mine[1].Due != nil {
		t.Fatalf("due %v / %v", o.Mine[0].Due, o.Mine[1].Due)
	}
}

func TestExtractorOneWindowSkipsMerge(t *testing.T) {
	f := &fakeAI{notes: func(int, string) (ai.MeetingNotes, error) {
		return ai.MeetingNotes{SummaryPoints: []string{"a", "b"}}, nil
	}}
	o, err := (&Extractor{AI: f, Times: utcTimes}).Extract(context.Background(), mStart, script(4))
	if err != nil || f.mergeIn != nil || strings.Join(o.Summary, "") != "ab" {
		t.Fatalf("%+v %v merged=%v", o, err, f.mergeIn)
	}
}

func TestExtractorFallsBackWhenUnavailable(t *testing.T) {
	f := &fakeAI{notes: func(int, string) (ai.MeetingNotes, error) { return ai.MeetingNotes{}, ai.ErrUnavailable }}
	lines := []Line{
		{At: mStart, Who: WhoOthers, Text: "Can you send the deck by Friday?"},
		{At: mStart.Add(time.Minute), Who: WhoMe, Text: "Sure, I'll send the deck by Friday."},
		{At: mStart.Add(2 * time.Minute), Who: WhoMe, Text: "I'll share my screen."},
	}
	o, err := (&Extractor{AI: f, Times: utcTimes}).Extract(context.Background(), mStart, lines)
	if err != nil {
		t.Fatal(err)
	}
	if !o.FromRules || len(o.Mine) != 1 || o.Mine[0].WhenPhrase == "" || o.Mine[0].Due == nil || len(o.Summary) != 0 {
		t.Fatalf("%+v", o)
	}
}

func TestRulesFallbackUsesOnlyMe(t *testing.T) {
	lines := []Line{{At: mStart, Who: WhoOthers, Text: "I'll send the contract tomorrow."}}
	o, _ := (&Extractor{Times: utcTimes}).Extract(context.Background(), mStart, lines)
	if len(o.Mine) != 0 {
		t.Fatalf("took another speaker's promise: %+v", o.Mine)
	}
}

func TestExtractorBadWindowsAndCancel(t *testing.T) {
	// One bad window of three: the others still count.
	f := &fakeAI{merged: []string{"x"}}
	f.notes = func(i int, _ string) (ai.MeetingNotes, error) {
		if i == 1 {
			return ai.MeetingNotes{}, errors.New("ai: not valid JSON")
		}
		return ai.MeetingNotes{Decisions: []string{fmt.Sprint("d", i)}}, nil
	}
	o, err := (&Extractor{AI: f, Times: utcTimes, Words: 300}).Extract(context.Background(), mStart, script(15))
	if err != nil || o.FromRules || len(o.Decisions) < 2 {
		t.Fatalf("%+v %v", o, err)
	}
	// Every window bad (the engine failing): a retryable error; the queue
	// takes the rules only after several tries.
	f.notes = func(int, string) (ai.MeetingNotes, error) { return ai.MeetingNotes{}, errors.New("bad") }
	x := &Extractor{AI: f, Times: utcTimes}
	if _, err := x.Extract(context.Background(), mStart, script(3)); !errors.Is(err, ErrOutcomesFailed) {
		t.Fatalf("every window failed: %v", err)
	}
	if o := x.Rules(script(3)); !o.FromRules {
		t.Fatal("Rules is not the rules")
	}
	// Cancelled: the error, so the job retries.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f.notes = func(int, string) (ai.MeetingNotes, error) { return ai.MeetingNotes{}, context.Canceled }
	if _, err := (&Extractor{AI: f}).Extract(ctx, mStart, script(3)); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}

func TestOutcomesMarkdown(t *testing.T) {
	due := time.Date(2026, 12, 4, 18, 0, 0, 0, time.UTC)
	o := Outcomes{
		Summary: []string{"Release is on track."},
		Mine: []Action{
			{What: "Send the deck", WhenPhrase: "by Friday", Due: &due, TaskID: "01JD00000000000000000000T1"},
			{What: "Check the error budget"},
		},
		Others:    []OtherAction{{Who: "Priya", What: "Book the room"}, {What: "Move the retro"}},
		Decisions: []string{"Retro moves to next week."},
	}
	want := "**Summary**\n\n- Release is on track.\n\n" +
		"**My action items**\n\n- [ ] Send the deck — by Friday (Fri 4 Dec) ([task](item:01JD00000000000000000000T1))\n- [ ] Check the error budget\n\n" +
		"**Others' action items**\n\n- Priya: Book the room\n- Move the retro\n\n" +
		"**Decisions**\n\n- Retro moves to next week."
	if got := OutcomesMarkdown(o, time.UTC); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if got := OutcomesMarkdown(Outcomes{FromRules: true, Mine: []Action{{What: "Send it"}}}, time.UTC); !strings.HasPrefix(got, "**My action items (from what you said)**") {
		t.Fatal(got)
	}
	if OutcomesMarkdown(Outcomes{}, nil) != "" || !(Outcomes{}).Empty() {
		t.Fatal("empty outcomes")
	}
}

func TestOutcomesMarkdownEscapesModelText(t *testing.T) {
	o := Outcomes{
		Summary:   []string{"[ ] not a box", "# not a heading\nor two lines"},
		Mine:      []Action{{What: "Open [deck](https://example.com)", WhenPhrase: "by *Friday*"}},
		Others:    []OtherAction{{Who: "# Bob", What: "see [x](item:01JD00000000000000000000T1)"}},
		Decisions: []string{"<b>bold</b> and _this_"},
	}
	md := OutcomesMarkdown(o, time.UTC)
	for _, bad := range []string{"[deck](https", "[x](item", "\n# ", "- [ ] not", "<b>", "*Friday*", "_this_"} {
		if strings.Contains(md, bad) {
			t.Fatalf("unescaped %q in\n%s", bad, md)
		}
	}
	if !strings.Contains(md, `- \[ \] not a box`) || !strings.Contains(md, `- \# not a heading or two lines`) || !strings.Contains(md, `- \# Bob: see \[x\]`) {
		t.Fatalf("%s", md)
	}
}

func TestDueFromWhereItWasSaid(t *testing.T) {
	// "tomorrow" said in the second part of a meeting that ran past midnight.
	f := &fakeAI{notes: func(i int, _ string) (ai.MeetingNotes, error) {
		if i == 1 {
			return ai.MeetingNotes{MyActions: []ai.MeetingAction{{What: "send it", DuePhrase: "tomorrow"}}}, nil
		}
		return ai.MeetingNotes{}, nil
	}}
	late := time.Date(2026, 12, 1, 23, 40, 0, 0, time.UTC)
	lines := []Line{{At: late, Who: WhoMe, Text: strings.Repeat("w ", 280)}, {At: late.Add(30 * time.Minute), Who: WhoMe, Text: "I'll send it tomorrow."}}
	o, err := (&Extractor{AI: f, Times: func() parser.Config { return parser.Config{Loc: time.UTC} }, Words: 290}).Extract(context.Background(), late, lines)
	if err != nil || len(o.Mine) != 1 || o.Mine[0].Due == nil {
		t.Fatalf("%+v %v", o, err)
	}
	if want := time.Date(2026, 12, 3, 17, 0, 0, 0, time.UTC); !o.Mine[0].Due.Equal(want) {
		t.Fatalf("due %v, want %v (tomorrow from 00:10 on the 2nd)", o.Mine[0].Due, want)
	}
	if (&Extractor{}).times().NextWeekDay != time.Monday {
		t.Fatal(`"next week" defaults to Sunday`)
	}
}
