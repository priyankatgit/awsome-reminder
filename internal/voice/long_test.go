package voice

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// tone is n samples of a 300 Hz tone at amplitude amp (0..1).
func tone(n int, amp float64) []int16 {
	out := make([]int16, n)
	for i := range out {
		out[i] = int16(amp * 32767 * math.Sin(2*math.Pi*300*float64(i)/SampleRate))
	}
	return out
}

func silence(n int) []int16 { return make([]int16, n) }

func secs(s float64) int { return int(s * SampleRate) }

func cat(parts ...[]int16) []int16 {
	var out []int16
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func TestChunkOnSilenceCutsAt30s(t *testing.T) {
	// 75 s of unbroken speech: three chunks, none over 30 s, covering it all.
	pcm := tone(secs(75), 0.3)
	ch := ChunkOnSilence(pcm)
	if len(ch) != 3 {
		t.Fatalf("chunks %+v", ch)
	}
	for i, c := range ch {
		if c.End-c.Start > chunkMax || c.End <= c.Start {
			t.Fatalf("chunk %d too long: %+v", i, c)
		}
		if i > 0 && c.Start != ch[i-1].End {
			t.Fatalf("gap between chunks: %+v", ch)
		}
	}
	if ch[0].Start != 0 || ch[2].End != len(pcm) {
		t.Fatalf("not covered: %+v", ch)
	}
}

func TestChunkOnSilenceSplitsOnPauses(t *testing.T) {
	// speech 4 s, pause 5 s, speech 3 s, pause 1 s, speech 2 s, 10 s silence.
	pcm := cat(tone(secs(4), 0.3), silence(secs(5)), tone(secs(3), 0.3), silence(secs(1)), tone(secs(2), 0.3), silence(secs(10)))
	ch := ChunkOnSilence(pcm)
	if len(ch) != 2 {
		t.Fatalf("want 2 chunks (the 1 s pause joins), got %+v", ch)
	}
	if ch[0].Start != 0 || ch[0].End > secs(4.8) || ch[0].End < secs(4) {
		t.Fatalf("first %+v", ch[0])
	}
	if ch[1].Start > secs(9) || ch[1].Start < secs(8.6) || ch[1].End < secs(15) || ch[1].End > secs(15.8) {
		t.Fatalf("second %+v", ch[1])
	}
	if ch[1].SpeechMs < 4500 || ch[1].SpeechMs > 5100 {
		t.Fatalf("speech ms %d", ch[1].SpeechMs)
	}
	if got := ChunkOnSilence(silence(secs(60))); len(got) != 0 {
		t.Fatalf("silence gave %+v", got)
	}
	if got := ChunkOnSilence(nil); got != nil {
		t.Fatalf("nil gave %+v", got)
	}
}

func writeWAV(t *testing.T, pcm []int16) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "a.wav")
	if err := os.WriteFile(p, EncodeWAV(pcm), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadWAVUnfinalisedHeader(t *testing.T) {
	pcm := tone(1000, 0.2)
	b := EncodeWAV(pcm)
	binary.LittleEndian.PutUint32(b[40:], 0) // data size never written
	p := filepath.Join(t.TempDir(), "x.wav")
	os.WriteFile(p, b, 0o644)
	got, err := ReadWAV(p)
	if err != nil || len(got) != len(pcm) || got[10] != pcm[10] {
		t.Fatalf("got %d samples, %v", len(got), err)
	}
	os.WriteFile(p, []byte("nope"), 0o644)
	if _, err := ReadWAV(p); err == nil {
		t.Fatal("garbage must error")
	}
}

// longEngine is a fake whisper: it returns one canned text per call and
// records the prompts and the audio lengths it got.
type longEngine struct {
	mu      sync.Mutex
	texts   []string
	prompts []string
	samples []int
	low     []bool
}

func (e *longEngine) Warm(context.Context) error { return nil }
func (e *longEngine) Running() bool              { return true }
func (e *longEngine) Close()                     {}
func (e *longEngine) SetLowPriority(low bool) {
	e.mu.Lock()
	e.low = append(e.low, low)
	e.mu.Unlock()
}
func (e *longEngine) Transcribe(_ context.Context, wav []byte, prompt string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.prompts = append(e.prompts, prompt)
	e.samples = append(e.samples, (len(wav)-44)/2)
	i := len(e.prompts) - 1
	if i < len(e.texts) {
		return e.texts[i], nil
	}
	return "", nil
}

// readyManager is a Manager whose (system) engine and model are present, so
// voice is ready without a download; its engine is eng.
func readyManager(t *testing.T, eng Engine, quiet time.Duration) *Manager {
	t.Helper()
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "models"), 0o755)
	os.WriteFile(filepath.Join(dir, "models", "m.bin"), []byte("abc"), 0o644)
	m := NewManager(Config{
		Dir: dir, GOOS: "darwin", GOARCH: "arm64",
		LookPath:       func(n string) (string, error) { return "/bin/" + n, nil },
		RuntimeMissing: func() []string { return nil },
		NewEngine:      func(string, bool, EngineConfig) Engine { return eng },
		Models:         []ModelSpec{{ID: ModelBase, Label: "Base", File: "m.bin", Asset: Asset{Size: 3}}},
		DictationQuiet: quiet,
	})
	if st := m.Status(); st.State != "ready" {
		t.Fatalf("manager not ready: %+v", st)
	}
	return m
}

func TestTranscribeLongOffsetsAndPrompt(t *testing.T) {
	eng := &longEngine{texts: []string{" Let's start [MUSIC] with the roadmap. ", "I'll send the notes, by Friday."}}
	m := readyManager(t, eng, time.Millisecond)
	if err := m.SetWords("Kubernetes"); err != nil {
		t.Fatal(err)
	}
	pcm := cat(silence(secs(2)), tone(secs(5), 0.3), silence(secs(6)), tone(secs(4), 0.3), silence(secs(3)))
	var last, total time.Duration
	pieces, err := m.TranscribeLong(context.Background(), writeWAV(t, pcm), func(d, tot time.Duration) { last, total = d, tot })
	if err != nil {
		t.Fatal(err)
	}
	if len(pieces) != 2 {
		t.Fatalf("pieces %+v", pieces)
	}
	if pieces[0].Text != "Let's start with the roadmap." || pieces[1].Text != "I'll send the notes, by Friday." {
		t.Fatalf("texts %q / %q", pieces[0].Text, pieces[1].Text)
	}
	if p := pieces[0].Start; p < 1600*time.Millisecond || p > 1800*time.Millisecond {
		t.Fatalf("first start %v", p)
	}
	if p := pieces[1].Start; p < 12600*time.Millisecond || p > 12800*time.Millisecond {
		t.Fatalf("second start %v", p)
	}
	if !strings.Contains(eng.prompts[0], "Words I use: Kubernetes.") || !strings.HasSuffix(eng.prompts[1], "Let's start with the roadmap.") {
		t.Fatalf("prompts %q", eng.prompts)
	}
	if total != 20*time.Second || last != total {
		t.Fatalf("progress %v/%v", last, total)
	}
	if len(eng.low) == 0 || !eng.low[0] || eng.low[len(eng.low)-1] {
		t.Fatalf("priority %v: want low while running, normal after", eng.low)
	}
}

func TestTranscribeLongSkipsSilence(t *testing.T) {
	eng := &longEngine{texts: []string{"Thank you."}}
	m := readyManager(t, eng, time.Millisecond)
	// A muted stream: nothing reaches whisper.
	pieces, err := m.TranscribeLong(context.Background(), writeWAV(t, silence(secs(120))), nil)
	if err != nil || len(pieces) != 0 || len(eng.prompts) != 0 {
		t.Fatalf("pieces %+v calls %d err %v", pieces, len(eng.prompts), err)
	}
	// A cough (under 1.5 s of sound) whisper hears as "Thank you." is dropped.
	pieces, err = m.TranscribeLong(context.Background(), writeWAV(t, cat(silence(secs(3)), tone(secs(0.8), 0.3), silence(secs(3)))), nil)
	if err != nil || len(pieces) != 0 || len(eng.prompts) != 1 {
		t.Fatalf("hallucination kept: %+v calls %d %v", pieces, len(eng.prompts), err)
	}
}

func TestTranscribeLongWaitsForDictation(t *testing.T) {
	eng := &longEngine{texts: []string{"a", "b"}}
	m := readyManager(t, eng, 300*time.Millisecond)
	done := m.dictationStart() // a dictation is in flight
	pcm := cat(tone(secs(3), 0.3), silence(secs(5)), tone(secs(3), 0.3))
	res := make(chan error, 1)
	go func() {
		_, err := m.TranscribeLong(context.Background(), writeWAV(t, pcm), nil)
		res <- err
	}()
	time.Sleep(700 * time.Millisecond)
	eng.mu.Lock()
	n := len(eng.prompts)
	eng.mu.Unlock()
	if n != 0 {
		t.Fatalf("transcribed %d chunk(s) during dictation", n)
	}
	ended := time.Now()
	done()
	if err := <-res; err != nil {
		t.Fatal(err)
	}
	if time.Since(ended) < 300*time.Millisecond {
		t.Fatal("did not wait for the quiet period after dictation")
	}
	// Cancelling while waiting returns the context error.
	done = m.dictationStart()
	defer done()
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	if _, err := m.TranscribeLong(ctx, writeWAV(t, pcm), nil); err != context.Canceled {
		t.Fatalf("cancel: %v", err)
	}
}

// greedyFake records whether the greedy path was used.
type greedyFake struct {
	longEngine
	greedy int
	conf   Confidence
}

func (g *greedyFake) TranscribeGreedy(ctx context.Context, wav []byte, prompt string) (string, Confidence, error) {
	g.greedy++
	text, err := g.longEngine.Transcribe(ctx, wav, prompt)
	return text, g.conf, err
}

func TestTranscribeLiveIsGreedyAndLow(t *testing.T) {
	g := &greedyFake{longEngine: longEngine{texts: []string{" Hello [MUSIC] there. "}}, conf: Confidence{Logprob: -0.05, WordProb: 0.95}}
	m := readyManager(t, g, time.Millisecond)
	text, err := m.TranscribeLive(context.Background(), tone(secs(3), 0.3), "earlier words", 3000, false)
	if err != nil || text != "Hello there." {
		t.Fatalf("%q %v", text, err)
	}
	if g.greedy != 1 || len(g.low) == 0 || !g.low[0] || !strings.HasSuffix(g.prompts[0], "earlier words") {
		t.Fatalf("greedy %d, low %v, prompt %q", g.greedy, g.low, g.prompts)
	}
	if text, _ := m.TranscribeLive(context.Background(), tone(100, 0.3), "", 10, false); text != "" || g.greedy != 1 {
		t.Fatal("a too-short chunk went to the engine")
	}
}

func TestGreedyFieldsKeepTheRest(t *testing.T) {
	got := map[string]string{}
	for _, f := range greedyFields {
		got[f[0]] = f[1]
	}
	if got["beam_size"] != "1" || got["best_of"] != "1" || got["language"] != "en" || got["temperature_inc"] != "0.2" {
		t.Fatalf("%v", got)
	}
	for _, f := range decodeFields {
		if f[0] == "beam_size" && f[1] != "5" {
			t.Fatal("decodeFields changed")
		}
	}
}

func TestLiveEngineIsBaseOfItsOwn(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "models"), 0o755)
	os.WriteFile(filepath.Join(dir, "models", "turbo.bin"), []byte("abcd"), 0o644)
	os.WriteFile(filepath.Join(dir, "voice.json"), []byte(`{"model":"turbo"}`), 0o644)
	var made []EngineConfig
	main, live := &longEngine{}, &longEngine{texts: []string{"live words"}}
	var statuses []LiveStatus
	m := NewManager(Config{
		Dir: dir, GOOS: "darwin", GOARCH: "arm64",
		LookPath:       func(n string) (string, error) { return "/bin/" + n, nil },
		RuntimeMissing: func() []string { return nil },
		NewEngine: func(_ string, _ bool, c EngineConfig) Engine {
			made = append(made, c)
			if strings.Contains(c.Model, "live") {
				return live
			}
			return main
		},
		Models: []ModelSpec{
			{ID: ModelBase, Label: "Base", File: "base.bin", Asset: Asset{Size: 3}},
			{ID: "turbo", Label: "Turbo", File: "turbo.bin", Asset: Asset{Size: 4}},
		},
		DictationQuiet: time.Millisecond,
		OnLiveStatus:   func(s LiveStatus) { statuses = append(statuses, s) },
	})
	if st := m.Status(); st.State != "ready" || st.Model != "turbo" {
		t.Fatalf("%+v", st)
	}
	if st := m.LiveStatus(); st.State != "absent" || st.Download != 3 {
		t.Fatalf("live %+v", st)
	}
	if _, err := m.TranscribeLive(context.Background(), tone(secs(2), 0.3), "", 2000, false); !errors.Is(err, ErrNotReady) {
		t.Fatalf("live without its model: %v", err)
	}
	// The live model in its own folder (what InstallLive downloads).
	os.MkdirAll(filepath.Join(dir, "live"), 0o755)
	os.WriteFile(filepath.Join(dir, "live", "base.bin"), []byte("abc"), 0o644)
	if st := m.LiveStatus(); st.State != "ready" {
		t.Fatalf("live %+v", st)
	}
	text, err := m.TranscribeLive(context.Background(), tone(secs(2), 0.3), "", 2000, false)
	if err != nil || text != "live words" {
		t.Fatalf("%q %v", text, err)
	}
	if len(made) != 1 || made[0].Threads != liveThreads || filepath.Base(filepath.Dir(made[0].Model)) != "live" {
		t.Fatalf("engines %+v", made)
	}
	if _, err := os.Stat(filepath.Join(dir, "models", "turbo.bin")); err != nil {
		t.Fatal("the chosen model was touched")
	}
}

func TestTranscribeLiveStrictDropsUnsureText(t *testing.T) {
	g := &greedyFake{longEngine: longEngine{texts: []string{"I'll see you in the next video.", "I'll see you in the next video.", "I'll send the notes."}}}
	m := readyManager(t, g, time.Millisecond)
	g.conf = Confidence{Logprob: -0.47, WordProb: 0.75} // made up from a quiet echo
	if text, _ := m.TranscribeLive(context.Background(), tone(secs(3), 0.3), "", 3000, true); text != "" {
		t.Fatalf("strict kept %q", text)
	}
	if text, _ := m.TranscribeLive(context.Background(), tone(secs(3), 0.3), "", 3000, false); text == "" {
		t.Fatal("not strict (the loopback stream) dropped it")
	}
	g.conf = Confidence{Logprob: -0.06, WordProb: 0.93} // the user speaking
	if text, _ := m.TranscribeLive(context.Background(), tone(secs(3), 0.3), "", 3000, true); text != "I'll send the notes." {
		t.Fatalf("strict dropped real speech: %q", text)
	}
}

func TestLoneWordNoise(t *testing.T) {
	for in, want := range map[string]bool{" I\n": true, "The.": true, "Yes.": false, " Sure!": false, "OK": false, "Send it.": false, "": false} {
		if got := loneWordNoise(in); got != want {
			t.Errorf("loneWordNoise(%q) = %v", in, got)
		}
	}
}
