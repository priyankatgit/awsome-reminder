package meeting

import (
	"context"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"awesome-reminder/internal/voice"
)

func liveTone(sec float64) []int16 {
	out := make([]int16, int(sec*Rate))
	for i := range out {
		out[i] = int16(0.3 * 32767 * math.Sin(2*math.Pi*300*float64(i)/Rate))
	}
	return out
}

func liveQuiet(sec float64) []int16 { return make([]int16, int(sec*Rate)) }

// fakeLive answers each chunk with text(stream-ish length) and records calls.
type fakeLive struct {
	mu    sync.Mutex
	calls []int // samples per call
	text  func(n int) string
}

func (f *fakeLive) TranscribeLive(_ context.Context, pcm []int16, _ string, _ int, _ bool) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, len(pcm))
	return f.text(len(pcm)), nil
}

func TestLiveBufferKeepsTheNewest(t *testing.T) {
	b := NewLiveBuffer()
	b.max = 10
	b.Append([]int16{1, 2, 3, 4, 5, 6, 7, 8})
	b.Append([]int16{9, 10, 11, 12})
	if start, pcm := b.From(0); start != 0 || len(pcm) != 12 {
		t.Fatalf("under twice the size: %d %v", start, pcm) // kept until 2 x max
	}
	b.Append([]int16{13, 14, 15, 16, 17, 18, 19, 20, 21})
	start, pcm := b.From(0)
	if start != 11 || len(pcm) != 10 || pcm[0] != 12 {
		t.Fatalf("%d %v", start, pcm)
	}
	if start, pcm := b.From(20); start != 20 || len(pcm) != 1 || pcm[0] != 21 {
		t.Fatalf("%d %v", start, pcm)
	}
	if start, pcm := b.From(99); start != 21 || pcm != nil {
		t.Fatalf("%d %v", start, pcm)
	}
}

func TestLiveWaitsForAPause(t *testing.T) {
	me, others := NewLiveBuffer(), NewLiveBuffer()
	f := &fakeLive{text: func(n int) string { return "Hello there everyone today." }}
	var got []Line
	l := &Live{Me: me, Others: others, T: f, Start: t0, OnLine: func(x Line) { got = append(got, x) }}
	ctx := context.Background()
	// 2 s of quiet, then speech still going on: nothing yet.
	others.Append(liveQuiet(2))
	others.Append(liveTone(3))
	me.Append(liveQuiet(5))
	l.Step(ctx)
	if len(f.calls) != 0 {
		t.Fatalf("transcribed speech still going on: %v", f.calls)
	}
	// The speaker pauses: the chunk is done (its hang, then the settle time).
	others.Append(liveQuiet(3))
	me.Append(liveQuiet(3))
	l.Step(ctx)
	if len(f.calls) != 1 || len(got) != 1 || got[0].Who != WhoOthers {
		t.Fatalf("calls %v lines %+v", f.calls, got)
	}
	if d := got[0].At.Sub(t0); d < 1500*time.Millisecond || d > 2*time.Second {
		t.Fatalf("line at +%v, want about 2 s (with the pre-roll)", d)
	}
	// Silence only: no more calls, and the cursor moves on.
	others.Append(liveQuiet(10))
	me.Append(liveQuiet(10))
	l.Step(ctx)
	l.Step(ctx)
	if len(f.calls) != 1 {
		t.Fatalf("silence transcribed: %v", f.calls)
	}
	if l.cur[WhoOthers] < int64(15*Rate) {
		t.Fatalf("cursor stuck at %d", l.cur[WhoOthers])
	}
}

func TestLiveDropsTheEcho(t *testing.T) {
	me, others := NewLiveBuffer(), NewLiveBuffer()
	f := &fakeLive{text: func(int) string { return "Can you send the release notes by Thursday?" }}
	var got []Line
	l := &Live{Me: me, Others: others, T: f, Start: t0, OnLine: func(x Line) { got = append(got, x) }}
	// The same speech on both streams (the mic hears the speakers).
	for _, b := range []*LiveBuffer{me, others} {
		b.Append(liveQuiet(1))
		b.Append(liveTone(4))
		b.Append(liveQuiet(3))
	}
	l.Step(context.Background())
	if len(f.calls) != 2 || len(got) != 1 || got[0].Who != WhoOthers {
		t.Fatalf("calls %d, lines %+v", len(f.calls), got)
	}
}

func TestLiveSkipsAheadWhenBehind(t *testing.T) {
	others := NewLiveBuffer()
	f := &fakeLive{text: func(int) string { return "words" }}
	l := &Live{Others: others, T: f, Start: t0}
	for i := 0; i < 9; i++ { // 90 s of talk with short pauses
		others.Append(liveTone(9))
		others.Append(liveQuiet(1))
	}
	l.Step(context.Background())
	total := 0
	for _, n := range f.calls {
		total += n
	}
	if total > 31*Rate {
		t.Fatalf("transcribed %v of a 90 s backlog, want at most the last 30 s", time.Duration(total)*time.Second/Rate)
	}
}

func TestIsEcho(t *testing.T) {
	o := []Line{{At: t0, Who: WhoOthers, Text: "Can you send the release notes by Thursday?"}}
	cases := []struct {
		me   Line
		want bool
	}{
		{Line{At: t0.Add(time.Second), Who: WhoMe, Text: "can you send the release notes by thursday"}, true},
		{Line{At: t0.Add(time.Second), Who: WhoMe, Text: "You send the release notes Thursday."}, true},
		{Line{At: t0.Add(time.Minute), Who: WhoMe, Text: "Can you send the release notes by Thursday?"}, false}, // too far apart
		{Line{At: t0.Add(time.Second), Who: WhoMe, Text: "Yes, I'll do it tomorrow."}, false},
		{Line{At: t0.Add(time.Second), Who: WhoMe, Text: "Sure, by Thursday."}, false}, // too short to tell
	}
	for _, c := range cases {
		if got := IsEcho(c.me, o); got != c.want {
			t.Errorf("IsEcho(%q) = %v", c.me.Text, got)
		}
	}
}

func TestMergeDropsTheEcho(t *testing.T) {
	lines := Merge(t0,
		[]voice.Piece{{Start: time.Second, Text: "Can you send the release notes by Thursday?"}, {Start: 5 * time.Second, Text: "Yes, I will send them on Thursday morning."}},
		[]voice.Piece{{Start: 0, Text: "Can you send the release notes by Thursday?"}})
	var got []string
	for _, l := range lines {
		got = append(got, l.Who+":"+l.Text)
	}
	if strings.Join(got, "|") != "Others:Can you send the release notes by Thursday?|Me:Yes, I will send them on Thursday morning." {
		t.Fatalf("%q", got)
	}
}

func TestIsEchoKeepsRealReplies(t *testing.T) {
	cases := [][2]string{
		{"What do you think?", "I think we should ship it on Friday, and you know, the team can do the rest after that."},
		{"Can you do that by Friday?", "Yes I can do that, but only if you can send me the numbers by Thursday."},
		{"Is that okay with you?", "Yes, that is okay with me, I will take that and get back to you."},
		{"Can you send the release notes to the client by Thursday?", "Yes, I'll send the release notes by Thursday."},
	}
	for _, c := range cases {
		o := []Line{{At: t0, Who: WhoOthers, Text: c[0]}}
		if IsEcho(Line{At: t0.Add(3 * time.Second), Who: WhoMe, Text: c[1]}, o) {
			t.Errorf("reply %q to %q taken for an echo", c[1], c[0])
		}
	}
}

func TestLiveMicNotHeldByAStalledLoopback(t *testing.T) {
	me, others := NewLiveBuffer(), NewLiveBuffer()
	f := &fakeLive{text: func(int) string { return "I'll send the deck today." }}
	var got []Line
	l := &Live{Me: me, Others: others, T: f, Start: t0, OnLine: func(x Line) { got = append(got, x) }}
	others.Append(liveQuiet(1)) // then the loopback stops delivering
	me.Append(liveQuiet(1))
	me.Append(liveTone(3))
	me.Append(liveQuiet(5))
	l.Step(context.Background())
	if len(got) != 1 || got[0].Who != WhoMe {
		t.Fatalf("lines %+v", got)
	}
}
