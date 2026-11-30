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
