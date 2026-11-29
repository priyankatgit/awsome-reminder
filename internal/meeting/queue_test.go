package meeting

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"awesome-reminder/internal/voice"
)

// fakeItems is an in-memory list.
type fakeItems struct {
	mu      sync.Mutex
	n       int
	texts   map[string]string
	tags    map[string][]string
	desc    map[string]string
	deleted map[string]bool
	atts    map[string]string // item -> transcript
	descLog []string
}

func newFakeItems() *fakeItems {
	return &fakeItems{texts: map[string]string{}, tags: map[string][]string{}, desc: map[string]string{}, deleted: map[string]bool{}, atts: map[string]string{}}
}

func (f *fakeItems) AddMeetingTask(text string, tags []string, _ *time.Time, d string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	id := fmt.Sprintf("item%d", f.n)
	f.texts[id], f.tags[id], f.desc[id] = text, tags, d
	return id, nil
}
func (f *fakeItems) Description(id string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.desc[id]
	return d, ok && !f.deleted[id]
}
func (f *fakeItems) SetDescription(id, md string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.desc[id] = md
	f.descLog = append(f.descLog, md)
	return nil
}
func (f *fakeItems) AddTranscript(id string, md []byte) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.atts[id] = string(md)
	return "ATT" + id, nil
}

// fakeWhisper returns, per file base name, canned pieces; fail makes the
// next calls fail with err.
type fakeWhisper struct {
	mu     sync.Mutex
	pieces map[string][]voice.Piece
	calls  []string
	err    error
	onCall func(file string)
}

func (w *fakeWhisper) TranscribeLong(ctx context.Context, path string, prog func(d, t time.Duration)) ([]voice.Piece, error) {
	w.mu.Lock()
	base := filepath.Base(path)
	w.calls = append(w.calls, base)
	err, on := w.err, w.onCall
	w.mu.Unlock()
	if on != nil {
		on(base)
	}
	if err != nil {
		return nil, err
	}
	if prog != nil {
		prog(time.Minute, time.Minute)
	}
	return w.pieces[base], nil
}

// recordJob writes a session with one segment per stream (of n samples)
// and returns its job.
func recordJob(t *testing.T, q *Queue, id string, start time.Time, n int) Job {
	t.Helper()
	dir := q.SessionDir(id)
	os.MkdirAll(dir, 0o755)
	for _, s := range []string{StreamMe, StreamOthers} {
		w := NewSegmentWriter(dir, s, start)
		w.Write(start.Add(time.Duration(n)*time.Second/Rate), make([]int16, n))
		if _, err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return Job{ID: id, Start: start, End: start.Add(42 * time.Minute), Me: []string{"me-000.wav"}, Others: []string{"others-000.wav"}}
}

func newTestQueue(t *testing.T, w Transcriber, items Items, cfg Config) *Queue {
	return NewQueue(QueueConfig{Dir: t.TempDir(), Transcriber: w, Items: items, Config: func() Config { return cfg }, Retry: 20 * time.Millisecond})
}

// runUntil runs q until cond holds (or fails after 5 s).
func runUntil(t *testing.T, q *Queue, cond func() bool) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { q.Run(ctx, nil); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatal("timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
}

var start = time.Date(2026, 12, 1, 11, 30, 0, 0, time.Local)

func TestQueueFilesTaskAndDeletesAudio(t *testing.T) {
	items := newFakeItems()
	w := &fakeWhisper{pieces: map[string][]voice.Piece{
		"me-000.wav":     {{Start: 2 * time.Minute, Text: "I'll send it."}},
		"others-000.wav": {{Start: time.Minute, Text: "Can you send it?"}},
	}}
	q := newTestQueue(t, w, items, Config{})
	j := recordJob(t, q, "s1", start, Rate)
	if err := q.Add(j); err != nil {
		t.Fatal(err)
	}
	runUntil(t, q, func() bool { _, err := os.Stat(q.SessionDir("s1")); return os.IsNotExist(err) })
	if items.texts["item1"] != "Meeting: Teams call (Tue 1 Dec, 11:30)" || items.tags["item1"][0] != "meeting" {
		t.Fatalf("task %q %v", items.texts["item1"], items.tags["item1"])
	}
	want := "# Meeting: Teams call (Tue 1 Dec, 11:30)\n\n[11:31] Others: Can you send it?\n\n[11:32] Me: I'll send it.\n"
	if items.atts["item1"] != want {
		t.Fatalf("transcript %q", items.atts["item1"])
	}
	if d := items.desc["item1"]; d != FinalDescription("ATTitem1", 42*time.Minute, 2, true) {
		t.Fatalf("description %q", d)
	}
}

func TestQueueResumesAfterRestart(t *testing.T) {
	items := newFakeItems()
	stop := errors.New("app quit")
	w := &fakeWhisper{pieces: map[string][]voice.Piece{"me-000.wav": {{Text: "a"}}, "others-000.wav": {{Text: "b"}}}}
	dir := t.TempDir()
	q1 := NewQueue(QueueConfig{Dir: dir, Transcriber: w, Items: items, Retry: time.Hour})
	j := recordJob(t, q1, "s1", start, Rate)
	q1.Add(j)
	// The first run transcribes Me, then the app "quits" during Others.
	ctx, cancel := context.WithCancel(context.Background())
	w.onCall = func(f string) {
		if f == "others-000.wav" {
			w.mu.Lock()
			w.err = stop
			w.mu.Unlock()
			cancel()
		}
	}
	q1.Run(ctx, nil)
	if _, err := os.Stat(q1.SessionDir("s1")); err != nil {
		t.Fatal("job gone after quit")
	}
	// A new queue on the same folder (the restart) finishes the same task
	// without transcribing Me again.
	w.mu.Lock()
	w.err, w.onCall, w.calls = nil, nil, nil
	w.mu.Unlock()
	q2 := NewQueue(QueueConfig{Dir: dir, Transcriber: w, Items: items, Retry: time.Hour})
	runUntil(t, q2, func() bool { _, err := os.Stat(q2.SessionDir("s1")); return os.IsNotExist(err) })
	if len(w.calls) != 1 || w.calls[0] != "others-000.wav" {
		t.Fatalf("calls after restart %v", w.calls)
	}
	if items.n != 1 || !strings.Contains(items.atts["item1"], "Me: a") || !strings.Contains(items.atts["item1"], "Others: b") {
		t.Fatalf("items %d, transcript %q", items.n, items.atts["item1"])
	}
}

func TestQueueItemDeletedStillCleansUp(t *testing.T) {
	items := newFakeItems()
	w := &fakeWhisper{pieces: map[string][]voice.Piece{"me-000.wav": {{Text: "a"}}}}
	w.onCall = func(string) {
		items.mu.Lock()
		items.deleted["item1"] = true // the user deletes the task meanwhile
		items.mu.Unlock()
	}
	q := newTestQueue(t, w, items, Config{})
	q.Add(recordJob(t, q, "s1", start, Rate))
	runUntil(t, q, func() bool { _, err := os.Stat(q.SessionDir("s1")); return os.IsNotExist(err) })
	if items.n != 1 || len(items.atts) != 0 {
		t.Fatalf("made %d task(s), %d transcript(s)", items.n, len(items.atts))
	}
}

func TestQueueKeepAudioMovesAndSweeps7Days(t *testing.T) {
	items := newFakeItems()
	q := newTestQueue(t, &fakeWhisper{}, items, Config{KeepAudio: true})
	q.Add(recordJob(t, q, "s1", start, Rate))
	kept := filepath.Join(q.keptDir(), "s1", "me-000.wav")
	runUntil(t, q, func() bool { _, err := os.Stat(kept); return err == nil })
	if d := items.desc["item1"]; !strings.HasPrefix(d, "_No speech was transcribed") {
		t.Fatalf("description %q", d)
	}
	q.c.Now = func() time.Time { return time.Now().Add(8 * 24 * time.Hour) }
	q.sweepKept()
	if _, err := os.Stat(filepath.Join(q.keptDir(), "s1")); !os.IsNotExist(err) {
		t.Fatal("kept audio not swept after 7 days")
	}
}

func TestQueueRecordingAtCrashIsQueued(t *testing.T) {
	items := newFakeItems()
	w := &fakeWhisper{pieces: map[string][]voice.Piece{"others-000.wav": {{Text: "hello"}}}}
	q := newTestQueue(t, w, items, Config{})
	j := recordJob(t, q, "s1", start, 2*Rate)
	j.State, j.Me, j.Others, j.End = JobRecording, nil, nil, time.Time{}
	q.SaveJob(j) // the app died while this was recording
	runUntil(t, q, func() bool { _, err := os.Stat(q.SessionDir("s1")); return os.IsNotExist(err) })
	if !strings.Contains(items.atts["item1"], "Others: hello") {
		t.Fatalf("transcript %q", items.atts["item1"])
	}
	if !strings.Contains(items.desc["item1"], "under a minute") {
		t.Fatalf("length from the files: %q", items.desc["item1"])
	}
}

func TestQueuePausesWhileVoiceNotReady(t *testing.T) {
	items := newFakeItems()
	w := &fakeWhisper{err: fmt.Errorf("%w (absent)", voice.ErrNotReady)}
	q := newTestQueue(t, w, items, Config{})
	q.Add(recordJob(t, q, "s1", start, Rate))
	runUntil(t, q, func() bool { d, _ := items.Description("item1"); return strings.Contains(d, "paused") })
	if d := items.desc["item1"]; d != PausedDescription(0, "set up Voice in Settings to transcribe") {
		t.Fatalf("%q", d)
	}
	if _, err := os.Stat(q.SessionDir("s1")); err != nil {
		t.Fatal("job dropped while waiting for voice")
	}
}

func TestReplaceStatusKeepsUserText(t *testing.T) {
	if got := replaceStatus("_Transcribing… 40%_\n\nmy notes", "FINAL"); got != "FINAL\n\nmy notes" {
		t.Fatalf("%q", got)
	}
	if got := replaceStatus("my notes only", "FINAL"); got != "FINAL\n\nmy notes only" {
		t.Fatalf("%q", got)
	}
	if !isStatus("_Transcribing… 5%_") || isStatus("_Transcribing… 5%_\nmine") {
		t.Fatal("isStatus")
	}
}
