package meeting

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"awesome-reminder/internal/voice"
)

// TestRealLive runs the live transcript over a real two-stream recording,
// by hand: AR_VOICE_LONG names a voice folder (a copy, with the live model)
// and AR_MEETING_REC a folder with me-000.wav and others-000.wav (made by
// --meeting-capture-test). The audio is fed at twice real time; the test
// logs each line with its delay after the audio, and the echo drops.
func TestRealLive(t *testing.T) {
	dir, rec := os.Getenv("AR_VOICE_LONG"), os.Getenv("AR_MEETING_REC")
	if dir == "" || rec == "" {
		t.Skip("set AR_VOICE_LONG and AR_MEETING_REC")
	}
	m := voice.NewManager(voice.Config{Dir: dir})
	defer m.Close()
	if st := m.LiveStatus(); st.State != "ready" {
		t.Fatalf("live model not ready: %+v", st)
	}
	me, err := voice.ReadWAV(filepath.Join(rec, "me-000.wav"))
	if err != nil {
		t.Fatal(err)
	}
	others, err := voice.ReadWAV(filepath.Join(rec, "others-000.wav"))
	if err != nil {
		t.Fatal(err)
	}
	const speed = 2
	mb, ob := NewLiveBuffer(), NewLiveBuffer()
	start := time.Now()
	var mu sync.Mutex
	var lines []Line
	fed := func() time.Duration { return time.Since(start) * speed } // audio time fed so far
	l := &Live{Me: mb, Others: ob, T: m, Start: start, Every: time.Second, OnLine: func(x Line) {
		mu.Lock()
		lines = append(lines, x)
		mu.Unlock()
		t.Logf("+%5.1fs audio, shown at +%5.1fs: %s: %s", x.At.Sub(start).Seconds(), fed().Seconds(), x.Who, x.Text)
	}}
	ctx, cancel := context.WithCancel(context.Background())
	go l.Run(ctx)
	block := Rate / 10
	n := max(len(me), len(others))
	for i := 0; i < n; i += block {
		if i+block <= len(me) {
			mb.Append(me[i : i+block])
		}
		if i+block <= len(others) {
			ob.Append(others[i : i+block])
		}
		time.Sleep(100 * time.Millisecond / speed)
	}
	// 3 s of quiet after the call, then a last step.
	mb.Append(make([]int16, 3*Rate))
	ob.Append(make([]int16, 3*Rate))
	time.Sleep(4 * time.Second)
	cancel()
	mu.Lock()
	defer mu.Unlock()
	byWho := map[string]int{}
	for _, x := range lines {
		byWho[x.Who]++
	}
	t.Logf("%d line(s): %v (Me lines left after the echo guard)", len(lines), byWho)
}
