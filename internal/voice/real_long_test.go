package voice

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestRealLong runs TranscribeLong with the real speech engine, by hand. It
// is skipped unless AR_VOICE_LONG names a voice folder (a copy: the manager
// tidies its models folder) and AR_VOICE_LONG_WAV a 16 kHz mono WAV. It logs
// timings only, never the text, unless AR_VOICE_LONG_SHOW is set.
func TestRealLong(t *testing.T) {
	dir, wav := os.Getenv("AR_VOICE_LONG"), os.Getenv("AR_VOICE_LONG_WAV")
	if dir == "" || wav == "" {
		t.Skip("set AR_VOICE_LONG and AR_VOICE_LONG_WAV")
	}
	m := NewManager(Config{Dir: dir})
	defer m.Close()
	if st := m.Status(); st.State != "ready" {
		t.Fatalf("voice not ready: %+v", st)
	}
	start := time.Now()
	pieces, err := m.TranscribeLong(context.Background(), wav, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d piece(s) in %v (model %s)", len(pieces), time.Since(start).Round(time.Millisecond), m.Status().Model)
	if os.Getenv("AR_VOICE_LONG_SHOW") != "" {
		for _, p := range pieces {
			t.Logf("[%v] %s", p.Start.Round(time.Second), p.Text)
		}
	}
}

// TestRealLiveSpeed compares greedy (live) and beam (final) decoding on the
// chunks of a real recording, by hand: AR_VOICE_LONG and AR_VOICE_LONG_WAV
// as for TestRealLong. It logs timings only.
func TestRealLiveSpeed(t *testing.T) {
	dir, wav := os.Getenv("AR_VOICE_LONG"), os.Getenv("AR_VOICE_LONG_WAV")
	if dir == "" || wav == "" {
		t.Skip("set AR_VOICE_LONG and AR_VOICE_LONG_WAV")
	}
	m := NewManager(Config{Dir: dir})
	defer m.Close()
	pcm, err := ReadWAV(wav)
	if err != nil {
		t.Fatal(err)
	}
	e, err := m.engine()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := e.Warm(ctx); err != nil {
		t.Fatal(err)
	}
	g := e.(greedyEngine)
	var audio, greedy, beam time.Duration
	for _, ch := range ChunkOnSilence(pcm) {
		w := EncodeWAV(pcm[ch.Start:ch.End])
		audio += samplesDur(ch.End - ch.Start)
		s := time.Now()
		if _, _, err := g.TranscribeGreedy(ctx, w, ""); err != nil {
			t.Fatal(err)
		}
		greedy += time.Since(s)
		s = time.Now()
		if _, err := e.Transcribe(ctx, w, ""); err != nil {
			t.Fatal(err)
		}
		beam += time.Since(s)
	}
	t.Logf("model %s: %v of speech; greedy %v (%.2fx real time), beam %v (%.2fx real time)", m.Status().Model,
		audio.Round(time.Second), greedy.Round(time.Millisecond), greedy.Seconds()/audio.Seconds(),
		beam.Round(time.Millisecond), beam.Seconds()/audio.Seconds())
}
