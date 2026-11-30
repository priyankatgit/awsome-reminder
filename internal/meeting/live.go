package meeting

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"
	"unicode"

	"awesome-reminder/internal/voice"
)

// The live transcript (docs/superpowers/plans/2026-11-30-meeting-live-transcript.md):
// while a meeting records, each stream's newest audio is cut at pauses and
// transcribed with the small live model, so the user can read along. The
// final transcript is still made from the WAV files after the call.

// LiveBuffer keeps the newest audio of one stream, on the recording's
// timeline (sample offsets from its start; padding included, so both
// streams line up).
type LiveBuffer struct {
	mu   sync.Mutex
	base int64 // the offset of buf[0]
	buf  []int16
	max  int
}

// liveKeep is how much audio a LiveBuffer holds.
const liveKeep = 3 * time.Minute

// NewLiveBuffer returns an empty buffer holding up to liveKeep of audio.
func NewLiveBuffer() *LiveBuffer {
	return &LiveBuffer{max: int(liveKeep.Seconds()) * Rate}
}

// Append adds samples at the end of the timeline.
func (b *LiveBuffer) Append(pcm []int16) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, pcm...)
	// Trim only at twice the size, so the copy is rare (not every 10 ms
	// packet); between trims up to 2 x liveKeep is held.
	if len(b.buf) <= 2*b.max {
		return
	}
	if over := len(b.buf) - b.max; over > 0 {
		b.buf = append(b.buf[:0], b.buf[over:]...)
		b.base += int64(over)
	}
}

// From returns a copy of the audio from offset off (or the oldest kept,
// if off is older) to the end, and the offset it starts at.
func (b *LiveBuffer) From(off int64) (int64, []int16) {
	b.mu.Lock()
	defer b.mu.Unlock()
	start := max(off, b.base)
	i := int(start - b.base)
	if i >= len(b.buf) {
		return b.base + int64(len(b.buf)), nil
	}
	return start, append([]int16(nil), b.buf[i:]...)
}

// End is the timeline offset just after the newest sample.
func (b *LiveBuffer) End() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.base + int64(len(b.buf))
}

// LiveTranscriber is the live model (voice.Manager.TranscribeLive).
type LiveTranscriber interface {
	TranscribeLive(ctx context.Context, pcm []int16, prev string, speechMs int, strict bool) (string, error)
}

// Live timing (rulings 3 and 4).
const (
	liveEvery    = 4 * time.Second
	liveSettle   = 1500 * time.Millisecond // a chunk is ready once this much audio follows it
	liveBehind   = 60 * time.Second        // more waiting than this: skip ahead
	liveCatchUp  = 30 * time.Second        // ... to this much before the end
	liveEchoNear = 1500 * time.Millisecond // an echo starts with its original; a reply after the question
	// liveChunkMax: a long run of speech shows in pieces of at most this.
	liveChunkMax = 8 * time.Second
	// liveOthersStale: Others this far behind Me has stopped delivering.
	liveOthersStale = 5 * time.Second
)

// Live transcribes a recording while it goes on.
type Live struct {
	Me, Others *LiveBuffer
	T          LiveTranscriber
	Start      time.Time // the recording's t0
	OnLine     func(Line)
	Every      time.Duration // default liveEvery

	cur    map[string]int64  // per stream: the next sample to look at
	prev   map[string]string // per stream: the last text (the prompt)
	recent []Line            // Others' recent lines, for the echo guard
}

// Run steps every Every until ctx ends.
func (l *Live) Run(ctx context.Context) {
	every := l.Every
	if every <= 0 {
		every = liveEvery
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := l.Step(ctx); err != nil && ctx.Err() == nil {
				log.Printf("meeting: live transcript: %v", err)
			}
		}
	}
}

type liveChunk struct {
	who      string
	at       int64 // offset on the timeline
	pcm      []int16
	speechMs int
}

// Step transcribes the chunks that are ready now: Others' first, so the
// echo guard can compare Me's with them.
func (l *Live) Step(ctx context.Context) error {
	if l.cur == nil {
		l.cur, l.prev = map[string]int64{}, map[string]string{}
	}
	var jobs []liveChunk
	hold := int64(-1) // Me's chunks wait until Others is read past them
	if l.Others != nil {
		jobs = append(jobs, l.ready(WhoOthers, l.Others, -1)...)
		hold = l.cur[WhoOthers]
	}
	// A loopback that stopped delivering (a device change) must not hold
	// the microphone back.
	if l.Me != nil && l.Others != nil && l.Me.End()-l.Others.End() > int64(liveOthersStale.Seconds())*Rate {
		hold = -1
	}
	if l.Me != nil {
		jobs = append(jobs, l.ready(WhoMe, l.Me, hold)...)
	}
	var lastErr error
	for _, j := range jobs {
		// Strict for the mic: without a headset it hears the meeting too, and
		// an unsure line from it is that sound, not the user (ruling 14).
		text, err := l.T.TranscribeLive(ctx, j.pcm, l.prev[j.who], j.speechMs, j.who == WhoMe)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			lastErr = err // this chunk is lost to the preview; the file has it
			continue
		}
		if text == "" {
			continue
		}
		line := Line{At: l.Start.Add(time.Duration(j.at) * time.Second / Rate), Who: j.who, Text: text}
		if j.who == WhoMe && IsEcho(line, l.recent) {
			continue
		}
		l.prev[j.who] = text
		if j.who == WhoOthers {
			l.recent = append(l.recent, line)
			for len(l.recent) > 0 && line.At.Sub(l.recent[0].At) > liveKeep {
				l.recent = l.recent[1:]
			}
		}
		if l.OnLine != nil {
			l.OnLine(line)
		}
	}
	return lastErr
}

// ready cuts one stream's waiting audio into the chunks that are done (a
// pause follows them, and they end by hold when hold >= 0) and moves its
// cursor past them, and past silence.
func (l *Live) ready(who string, b *LiveBuffer, hold int64) []liveChunk {
	start, pcm := b.From(l.cur[who])
	if behind := len(pcm) - int(liveBehind.Seconds())*Rate; behind > 0 {
		skip := len(pcm) - int(liveCatchUp.Seconds())*Rate
		log.Printf("meeting: live transcript skipped %v of %s to keep up", time.Duration(skip)*time.Second/Rate, strings.ToLower(who))
		start, pcm = start+int64(skip), pcm[skip:]
	}
	limit := len(pcm) - int(liveSettle.Seconds()*Rate)
	var out []liveChunk
	next := start
	if hold >= 0 {
		limit = min(limit, int(hold-start))
	}
	for _, c := range voice.ChunkOnSilenceMax(pcm, int(liveChunkMax.Seconds())*Rate) {
		if c.End > limit {
			next = start + int64(c.Start) // speech still going on: wait for it
			l.cur[who] = next
			return out
		}
		out = append(out, liveChunk{who: who, at: start + int64(c.Start), pcm: pcm[c.Start:c.End], speechMs: c.SpeechMs})
		next = start + int64(c.End)
	}
	// Nothing pending: skip the silence, keeping a little in case speech
	// is just starting.
	l.cur[who] = max(next, start+int64(max(0, limit)))
	return out
}

// echoShare is how much of each line's content words the two must share for
// a Me line to be the speakers heard by the microphone (ruling 5); lines
// with fewer content words than echoMinWords are never judged.
const (
	echoShare    = 0.6
	echoMinWords = 3
)

// stopwords are left out when comparing lines: an answer shares them with
// any question ("Can you do that?" / "Yes I can do that").
var stopwords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`a an the and or but so if then of to in on at by for with from up about into over
		i me my we us our you your he him his she her it its they them their this that these those there here
		is am are was were be been being do does did have has had will would can could shall should may might must
		not no yes yeah ok okay just also too very really what which who whom whose when where why how all any some
		as than i'll i'm i've we'll we're you'll you're it's that's let's don't can't won't`) {
		stopwords[w] = true
	}
}

// contentWords is the distinct non-stopwords of s.
func contentWords(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range words(s) {
		if !stopwords[w] {
			out[w] = true
		}
	}
	return out
}

// IsEcho reports whether a Me line is the meeting's sound picked up by the
// microphone: it and an Others line starting within ±1.5 s share most of each
// other's content words. An answer that echoes a few words of the
// question ("Can you do that by Friday?" / "Yes, I can do that by Friday,
// if you send the numbers") is not an echo.
func IsEcho(me Line, others []Line) bool {
	mw := contentWords(me.Text)
	if len(mw) < echoMinWords {
		return false
	}
	for _, o := range others {
		if d := me.At.Sub(o.At); d > liveEchoNear || d < -liveEchoNear {
			continue
		}
		ow := contentWords(o.Text)
		if len(ow) < echoMinWords {
			continue
		}
		n := 0
		for w := range mw {
			if ow[w] {
				n++
			}
		}
		if float64(n) >= echoShare*float64(len(mw)) && float64(n) >= echoShare*float64(len(ow)) {
			return true
		}
	}
	return false
}

func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '\'' })
}
