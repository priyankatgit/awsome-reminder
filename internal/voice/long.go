package voice

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"slices"
	"strings"
	"time"
)

// Long transcription (meeting notes): a recording of any length is cut on
// silence into chunks of at most 30 s, which whisper transcribes one at a
// time, each prompted with the text of the chunk before it.

// Piece is the text of one chunk and where the chunk starts in the file.
type Piece struct {
	Start time.Duration `json:"start"`
	Text  string        `json:"text"`
}

// Chunk is a span of samples [Start, End) holding SpeechMs of speech.
type Chunk struct {
	Start, End int
	SpeechMs   int
}

// Chunking (16 kHz). Whisper pads every request to 30 s of audio, so packing
// speech up to that length costs no more than a short chunk; a long pause
// ends a chunk anyway, as silence inside one invites made-up words.
const (
	chunkWindow   = SampleRate * 30 / 1000 // 30 ms RMS windows
	chunkMax      = 30 * SampleRate
	chunkPreRoll  = 300 * SampleRate / 1000
	chunkHang     = 700 * SampleRate / 1000
	chunkJoinGap  = 2 * SampleRate // regions closer than this share a chunk
	chunkMinMs    = 400            // less speech than this is not worth a request
	chunkSpeechLo = 0.01           // RMS that always counts as speech ...
	chunkOverFlr  = 3.0            // ... or this many times the noise floor
	chunkFloorMax = 0.01           // a floor above this is speech, not noise
)

// ChunkOnSilence splits pcm (16 kHz mono) into chunks of at most 30 s that
// hold speech, cut at pauses. Silence-only stretches are left out.
func ChunkOnSilence(pcm []int16) []Chunk { return ChunkOnSilenceMax(pcm, chunkMax) }

// ChunkOnSilenceMax is ChunkOnSilence with chunks of at most maxSamples (a
// long run of speech is cut at its quietest point in its last third): the
// live meeting view uses short chunks so lines show soon.
func ChunkOnSilenceMax(pcm []int16, maxSamples int) []Chunk {
	maxLen, cutFrom := maxSamples, maxSamples*2/3
	nw := len(pcm) / chunkWindow
	if nw == 0 {
		return nil
	}
	rms := make([]float64, nw)
	for w := range rms {
		var acc float64
		for _, s := range pcm[w*chunkWindow : (w+1)*chunkWindow] {
			f := float64(s) / 32768
			acc += f * f
		}
		rms[w] = math.Sqrt(acc / chunkWindow)
	}
	// The noise floor is the 10th percentile (offline, the whole file is
	// known), capped so a file with no pauses at all still counts as speech.
	sorted := slices.Clone(rms)
	slices.Sort(sorted)
	thr := math.Max(chunkSpeechLo, min(sorted[len(sorted)/10], chunkFloorMax)*chunkOverFlr)
	speech := make([]bool, nw)
	for w, r := range rms {
		speech[w] = r > thr
	}

	// Speech regions in samples, with pre-roll and hang, merged on overlap.
	type region struct{ start, end, speechMs int }
	var regions []region
	for w := 0; w < nw; {
		if !speech[w] {
			w++
			continue
		}
		s := w
		n := 0
		for w < nw && speech[w] {
			w++
			n++
		}
		r := region{max(0, s*chunkWindow-chunkPreRoll), min(len(pcm), w*chunkWindow+chunkHang), n * 30}
		if k := len(regions) - 1; k >= 0 && r.start <= regions[k].end {
			regions[k].end = r.end
			regions[k].speechMs += r.speechMs
			continue
		}
		regions = append(regions, r)
	}

	var out []Chunk
	emit := func(c Chunk) {
		if c.SpeechMs >= chunkMinMs && c.End > c.Start {
			out = append(out, c)
		}
	}
	speechIn := func(a, b int) int {
		n := 0
		for w := a / chunkWindow; w < min(nw, (b+chunkWindow-1)/chunkWindow); w++ {
			if speech[w] {
				n++
			}
		}
		return n * 30
	}
	var cur *Chunk
	for _, r := range regions {
		if cur != nil && r.start-cur.End <= chunkJoinGap && r.end-cur.Start <= maxLen {
			cur.End, cur.SpeechMs = r.end, cur.SpeechMs+r.speechMs
			continue
		}
		if cur != nil {
			emit(*cur)
		}
		// A region longer than 30 s is cut at its quietest window between
		// 20 and 30 s from the chunk's start, repeatedly.
		start := r.start
		for r.end-start > maxLen {
			lo, hi := (start+cutFrom)/chunkWindow, (start+maxLen)/chunkWindow
			cut := hi
			best := math.Inf(1)
			for w := lo; w < hi && w < nw; w++ {
				if rms[w] <= best { // the latest of equally quiet windows
					best, cut = rms[w], w
				}
			}
			end := min(cut*chunkWindow, start+maxLen)
			emit(Chunk{start, end, speechIn(start, end)})
			start = end
		}
		cur = &Chunk{start, r.end, speechIn(start, r.end)}
	}
	if cur != nil {
		emit(*cur)
	}
	return out
}

// ReadWAV reads a 16 kHz mono 16-bit PCM WAV. A data chunk whose size was
// never finalised (0, or past the end: the app stopped mid-recording) is
// read to the end of the file.
func ReadWAV(path string) ([]int16, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(b) < 12 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, errors.New("voice: not a WAV file")
	}
	var fmtOK bool
	for off := 12; off+8 <= len(b); {
		id, size := string(b[off:off+4]), int(binary.LittleEndian.Uint32(b[off+4:]))
		body := off + 8
		switch id {
		case "fmt ":
			if body+16 > len(b) {
				return nil, io.ErrUnexpectedEOF
			}
			tag := binary.LittleEndian.Uint16(b[body:])
			ch := binary.LittleEndian.Uint16(b[body+2:])
			rate := binary.LittleEndian.Uint32(b[body+4:])
			bits := binary.LittleEndian.Uint16(b[body+14:])
			if tag != 1 || ch != 1 || rate != SampleRate || bits != 16 {
				return nil, fmt.Errorf("voice: WAV must be 16 kHz mono 16-bit PCM (got tag %d, %d ch, %d Hz, %d bit)", tag, ch, rate, bits)
			}
			fmtOK = true
		case "data":
			if !fmtOK {
				return nil, errors.New("voice: WAV data before its format")
			}
			end := body + size
			if size == 0 || end > len(b) {
				end = len(b)
			}
			n := (end - body) / 2
			pcm := make([]int16, n)
			for i := range pcm {
				pcm[i] = int16(binary.LittleEndian.Uint16(b[body+2*i:]))
			}
			return pcm, nil
		}
		off = body + size + size%2
	}
	return nil, errors.New("voice: WAV has no data")
}

// CleanMeetingText is CleanTranscript for a meeting script: non-speech tags
// and annotations go, but punctuation stays (it is prose, not a to-do).
func CleanMeetingText(s string) string {
	s = bracketed.ReplaceAllString(s, " ")
	s = strings.Join(strings.Fields(s), " ")
	if annotation.MatchString(s) {
		return ""
	}
	return s
}

func samplesDur(n int) time.Duration { return time.Duration(n) * time.Second / SampleRate }

// dictationQuietFor is how long after the last dictation a long
// transcription waits before its next chunk.
const dictationQuietFor = 20 * time.Second

// dictationStart marks a dictation (Warm or a transcription) in flight; the
// returned func ends it. While one runs, and for dictationQuiet after,
// TranscribeLong waits between chunks.
func (m *Manager) dictationStart() func() {
	m.mu.Lock()
	m.dictBusy++
	e := m.eng
	// Under mu, like TranscribeLong's lowering: whichever runs second wins.
	if p, ok := e.(lowPriority); ok {
		p.SetLowPriority(false)
	}
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		m.dictBusy--
		m.dictLast = time.Now()
		m.mu.Unlock()
	}
}

// waitDictationQuiet returns once no dictation has run for dictationQuiet.
func (m *Manager) waitDictationQuiet(ctx context.Context) error {
	quiet := m.c.DictationQuiet
	if quiet == 0 {
		quiet = dictationQuietFor
	}
	for {
		m.mu.Lock()
		wait := time.Duration(0)
		if m.dictBusy > 0 {
			wait = 500 * time.Millisecond
		} else if left := quiet - time.Since(m.dictLast); !m.dictLast.IsZero() && left > 0 {
			wait = left
		}
		m.mu.Unlock()
		if wait == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(min(wait, 500*time.Millisecond)):
		}
	}
}

// ErrBadWAV wraps a TranscribeLong failure to read its file (missing,
// not a WAV, wrong format): retrying will not help.
var ErrBadWAV = errors.New("voice: cannot read the recording")

// ErrNotReady is returned while voice is not installed (see Status).
var ErrNotReady = errors.New("voice: not ready")

// lowPriority is an engine whose process can run below normal priority.
type lowPriority interface{ SetLowPriority(low bool) }

// TranscribeLong transcribes a 16 kHz mono WAV of any length: it chunks on
// silence (ChunkOnSilence), sends each chunk with BuildPrompt(words, the
// previous chunk's text), runs the engine below normal priority, and waits
// while the user dictates. onProgress (may be nil) gets the audio covered so
// far and the file's length. Each Piece starts where its chunk starts.
func (m *Manager) TranscribeLong(ctx context.Context, wavPath string, onProgress func(done, total time.Duration)) ([]Piece, error) {
	pcm, err := ReadWAV(wavPath)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBadWAV, err)
	}
	total := samplesDur(len(pcm))
	report := func(d time.Duration) {
		if onProgress != nil {
			onProgress(d, total)
		}
	}
	chunks := ChunkOnSilence(pcm)
	pieces := []Piece{}
	prev := ""
	start := time.Now()
	for _, ch := range chunks {
		var (
			e      Engine
			prompt string
		)
		for {
			if err := m.waitDictationQuiet(ctx); err != nil {
				return nil, err
			}
			var err error
			if e, err = m.engine(); err != nil {
				return nil, err
			}
			// Lower the priority under mu, so a dictation starting now
			// either is seen here (and waited for) or raises it again after.
			m.mu.Lock()
			if m.dictBusy > 0 {
				m.mu.Unlock()
				continue
			}
			if p, ok := e.(lowPriority); ok {
				p.SetLowPriority(true)
			}
			prompt = BuildPrompt(m.cfg.Words, prev)
			m.mu.Unlock()
			break
		}
		raw, err := e.Transcribe(ctx, EncodeWAV(pcm[ch.Start:ch.End]), prompt)
		if err != nil {
			return nil, err
		}
		text := DropPromptEcho(DropHallucination(CleanMeetingText(raw), ch.SpeechMs), ch.SpeechMs)
		if text != "" {
			pieces = append(pieces, Piece{Start: samplesDur(ch.Start), Text: text})
			prev = text
		}
		report(samplesDur(ch.End))
	}
	if e, err := m.engine(); err == nil {
		if p, ok := e.(lowPriority); ok {
			p.SetLowPriority(false)
		}
	}
	report(total)
	log.Printf("voice: long transcription of %v in %d chunk(s) took %v", total.Round(time.Second), len(chunks), time.Since(start).Round(time.Second))
	return pieces, nil
}

// greedyEngine is an engine that can decode greedily (ServerEngine).
type greedyEngine interface {
	TranscribeGreedy(ctx context.Context, wav []byte, prompt string) (string, Confidence, error)
}

// Below these, a strict live chunk is taken for noise or an echo (see
// Confidence; meeting live transcript plan, ruling 14).
const (
	minLiveLogprob  = -0.3
	minLiveWordProb = 0.7
)

// TranscribeLive transcribes one chunk of a meeting while it is still going
// on (the live view): 16 kHz mono pcm holding speechMs of speech, prompted
// with prev (the stream's last text). It decodes greedily, at below-normal
// priority, and waits while the user dictates, like TranscribeLong. ""
// means nothing worth showing was said. strict (the microphone stream,
// which hears the meeting's sound without a headset) also drops text whisper
// was unsure of: that is noise or a quiet echo, not the user speaking.
func (m *Manager) TranscribeLive(ctx context.Context, pcm []int16, prev string, speechMs int, strict bool) (string, error) {
	if len(pcm) < MinSamples {
		return "", nil
	}
	var (
		e      Engine
		prompt string
	)
	for {
		if err := m.waitDictationQuiet(ctx); err != nil {
			return "", err
		}
		var err error
		if e, err = m.liveEngine(); err != nil {
			return "", err
		}
		m.mu.Lock()
		if m.dictBusy > 0 {
			m.mu.Unlock()
			continue
		}
		if p, ok := e.(lowPriority); ok {
			p.SetLowPriority(true)
		}
		prompt = BuildLivePrompt(m.cfg.Words, prev)
		m.mu.Unlock()
		break
	}
	wav := EncodeWAV(pcm)
	var raw string
	var err error
	if g, ok := e.(greedyEngine); ok {
		var c Confidence
		raw, c, err = g.TranscribeGreedy(ctx, wav, prompt)
		if liveConfHook != nil && err == nil {
			liveConfHook(raw, c, strict)
		}
		if err == nil && strict && (c.Logprob < minLiveLogprob || c.WordProb < minLiveWordProb) {
			return "", nil
		}
		if err == nil && strict && loneWordNoise(raw) {
			return "", nil
		}
	} else {
		raw, err = e.Transcribe(ctx, wav, prompt)
	}
	if err != nil {
		return "", err
	}
	// Without a headset the mic hears the meeting's sound as low noise, which
	// the small live model reads as "Thank you." whatever its length: in the
	// preview a known hallucination is always dropped (the final transcript
	// keeps the usual rule).
	return DropPromptEcho(DropHallucination(CleanMeetingText(raw), 0), speechMs), nil
}

// The live path relies on the server engine's greedy, scored requests.
var _ greedyEngine = (*ServerEngine)(nil)

// liveConfHook, when set (tests), sees each live chunk's text and confidence.
var liveConfHook func(text string, c Confidence, strict bool)

// replyWords are the one-word lines a person really says in a meeting.
var replyWords = map[string]bool{
	"yes": true, "yeah": true, "yep": true, "no": true, "nope": true, "sure": true, "okay": true, "ok": true,
	"right": true, "thanks": true, "great": true, "correct": true, "agreed": true, "exactly": true, "done": true,
	"perfect": true, "fine": true, "cool": true, "hello": true, "hi": true, "bye": true,
}

// loneWordNoise reports a one-word line that is not a real reply ("I",
// "The"): what the live model makes of mic noise even when it is sure.
func loneWordNoise(raw string) bool {
	f := strings.Fields(CleanMeetingText(raw))
	if len(f) != 1 {
		return false
	}
	w := strings.ToLower(strings.Trim(f[0], ".,!?;:'\""))
	return !replyWords[w]
}
