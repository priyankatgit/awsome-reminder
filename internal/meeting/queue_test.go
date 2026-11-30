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
	due     map[string]*time.Time
	attN    int
	readErr error // Description fails with it
	descLog []string
}

func newFakeItems() *fakeItems {
	return &fakeItems{texts: map[string]string{}, tags: map[string][]string{}, desc: map[string]string{}, deleted: map[string]bool{}, atts: map[string]string{}}
}

func (f *fakeItems) AddMeetingTask(id, text string, tags []string, due *time.Time, d string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.texts[id]; ok {
		return id, nil
	}
	f.n++
	if f.due == nil {
		f.due = map[string]*time.Time{}
	}
	f.due[id] = due
	f.texts[id], f.tags[id], f.desc[id] = text, tags, d
	return id, nil
}
func (f *fakeItems) Description(id string) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.readErr != nil {
		return "", false, f.readErr
	}
	d, ok := f.desc[id]
	return d, ok && !f.deleted[id], nil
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
	f.attN++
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
	if items.texts["s1"] != "Meeting: Teams call (Tue 1 Dec, 11:30)" || items.tags["s1"][0] != "meeting" {
		t.Fatalf("task %q %v", items.texts["s1"], items.tags["s1"])
	}
	want := "# Meeting: Teams call (Tue 1 Dec, 11:30)\n\n[11:31] Others: Can you send it?\n\n[11:32] Me: I'll send it.\n"
	if items.atts["s1"] != want {
		t.Fatalf("transcript %q", items.atts["s1"])
	}
	if d := items.desc["s1"]; d != FinalDescription("ATTs1", 42*time.Minute, 2, true) {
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
	if items.n != 1 || !strings.Contains(items.atts["s1"], "Me: a") || !strings.Contains(items.atts["s1"], "Others: b") {
		t.Fatalf("items %d, transcript %q", items.n, items.atts["s1"])
	}
}

func TestQueueItemDeletedStillCleansUp(t *testing.T) {
	items := newFakeItems()
	w := &fakeWhisper{pieces: map[string][]voice.Piece{"me-000.wav": {{Text: "a"}}}}
	w.onCall = func(string) {
		items.mu.Lock()
		items.deleted["s1"] = true // the user deletes the task meanwhile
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
	if d := items.desc["s1"]; !strings.HasPrefix(d, "_No speech was transcribed") {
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
	if !strings.Contains(items.atts["s1"], "Others: hello") {
		t.Fatalf("transcript %q", items.atts["s1"])
	}
	if !strings.Contains(items.desc["s1"], "under a minute") {
		t.Fatalf("length from the files: %q", items.desc["s1"])
	}
}

func TestQueuePausesWhileVoiceNotReady(t *testing.T) {
	items := newFakeItems()
	w := &fakeWhisper{err: fmt.Errorf("%w (absent)", voice.ErrNotReady)}
	q := newTestQueue(t, w, items, Config{})
	q.Add(recordJob(t, q, "s1", start, Rate))
	runUntil(t, q, func() bool { d, _, _ := items.Description("s1"); return strings.Contains(d, "paused") })
	if d := items.desc["s1"]; d != PausedDescription(0, "set up Voice in Settings to transcribe") {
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

func TestQueueStoreErrorKeepsAudio(t *testing.T) {
	items := newFakeItems()
	w := &fakeWhisper{pieces: map[string][]voice.Piece{"me-000.wav": {{Text: "a"}}}}
	q := newTestQueue(t, w, items, Config{})
	q.Add(recordJob(t, q, "s1", start, Rate))
	items.readErr = errors.New("database is locked") // a passing store failure
	runUntil(t, q, func() bool { return items.n == 1 })
	time.Sleep(100 * time.Millisecond) // a few retries
	if _, err := os.Stat(filepath.Join(q.SessionDir("s1"), "me-000.wav")); err != nil {
		t.Fatal("a store error dropped the recording")
	}
	items.mu.Lock()
	items.readErr = nil
	items.mu.Unlock()
	runUntil(t, q, func() bool { _, err := os.Stat(q.SessionDir("s1")); return os.IsNotExist(err) })
	if items.attN != 1 || !strings.Contains(items.atts["s1"], "Me: a") {
		t.Fatalf("%d transcript(s): %q", items.attN, items.atts["s1"])
	}
}

func TestQueueFilesOnceAfterACrash(t *testing.T) {
	items := newFakeItems()
	w := &fakeWhisper{pieces: map[string][]voice.Piece{"me-000.wav": {{Text: "a"}}}}
	q := newTestQueue(t, w, items, Config{})
	j := recordJob(t, q, "s1", start, Rate)
	// The app died after filing but before deleting the audio.
	j.State, j.ItemID, j.TranscriptID = JobFiled, "s1", "ATTs1"
	j.Done = map[string][]voice.Piece{"me-000.wav": {{Text: "a"}}, "others-000.wav": {}}
	items.texts["s1"], items.desc["s1"] = "t", FinalDescription("ATTs1", time.Minute, 1, true)
	q.SaveJob(j)
	runUntil(t, q, func() bool { _, err := os.Stat(q.SessionDir("s1")); return os.IsNotExist(err) })
	if items.attN != 0 || len(w.calls) != 0 || items.desc["s1"] != FinalDescription("ATTs1", time.Minute, 1, true) {
		t.Fatalf("refiled: %d attachment(s), %d call(s), %q", items.attN, len(w.calls), items.desc["s1"])
	}
	// A crash between attaching and the description: the same attachment.
	j2 := recordJob(t, q, "s2", start, Rate)
	j2.ItemID, j2.TranscriptID, j2.State = "s2", "ATTold", JobTranscribing
	j2.Done = map[string][]voice.Piece{"me-000.wav": {{Text: "a"}}, "others-000.wav": {}}
	items.texts["s2"], items.desc["s2"] = "t", ProgressDescription(95)
	q.SaveJob(j2)
	runUntil(t, q, func() bool { _, err := os.Stat(q.SessionDir("s2")); return os.IsNotExist(err) })
	if items.attN != 0 || !strings.Contains(items.desc["s2"], "att:ATTold") {
		t.Fatalf("%d new attachment(s), %q", items.attN, items.desc["s2"])
	}
}

func TestReplaceStatusNeverStacks(t *testing.T) {
	first := FinalDescription("A", time.Minute, 2, true)
	again := replaceStatus(first+"\n\nmy notes", FinalDescription("A", time.Minute, 2, true))
	if again != first+"\n\nmy notes" {
		t.Fatalf("%q", again)
	}
}

func TestSweepRemovesOrphanedSessions(t *testing.T) {
	q := newTestQueue(t, &fakeWhisper{}, newFakeItems(), Config{})
	dir := q.SessionDir("orphan")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "me-000.wav"), wavHeaderBytes(0), 0o644)
	q.sweepKept()
	if _, err := os.Stat(dir); err != nil {
		t.Fatal("a fresh folder (a recording starting) was removed")
	}
	q.c.Now = func() time.Time { return time.Now().Add(time.Hour) }
	q.sweepKept()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("orphaned audio left behind")
	}
}

// fakeExtractor returns fixed outcomes and counts its calls.
type fakeExtractor struct {
	o      Outcomes
	err    error
	calls  int
	onCall func()
}

func (f *fakeExtractor) Extract(_ context.Context, _ time.Time, lines []Line) (Outcomes, error) {
	f.calls++
	if f.onCall != nil {
		f.onCall()
	}
	return f.o, f.err
}

func TestQueueFilesOutcomesAndActionTasks(t *testing.T) {
	items := newFakeItems()
	w := &fakeWhisper{pieces: map[string][]voice.Piece{"me-000.wav": {{Text: "I'll send the deck by Friday."}}}}
	due := time.Date(2026, 12, 4, 18, 0, 0, 0, time.UTC)
	x := &fakeExtractor{o: Outcomes{
		Summary: []string{"Release is on track."},
		Mine:    []Action{{What: "Send the deck", WhenPhrase: "by Friday", Due: &due}, {What: "Check the budget"}},
	}}
	q := NewQueue(QueueConfig{Dir: t.TempDir(), Transcriber: w, Items: items, Extractor: x, Retry: 20 * time.Millisecond})
	q.Add(recordJob(t, q, "01JD00000000000000000000S1", start, Rate))
	runUntil(t, q, func() bool { _, err := os.Stat(q.SessionDir("01JD00000000000000000000S1")); return os.IsNotExist(err) })
	if items.n != 2 {
		t.Fatalf("%d tasks, want the meeting and one action task", items.n)
	}
	var actID string
	for id, text := range items.texts {
		if text == "Send the deck" {
			actID = id
		}
	}
	if actID == "" || items.tags[actID][0] != "meeting" || !strings.Contains(items.desc[actID], "(item:01JD00000000000000000000S1)") {
		t.Fatalf("action task %q: %q", actID, items.desc[actID])
	}
	d := items.desc["01JD00000000000000000000S1"]
	if !strings.HasPrefix(d, "**Summary**\n\n- Release is on track.") || !strings.Contains(d, "([task](item:"+actID+"))") ||
		!strings.Contains(d, "- [ ] Check the budget") || strings.Contains(d, AINote) || !strings.Contains(d, "[Transcript](att:") {
		t.Fatalf("description:\n%s", d)
	}
	if actionTaskID("01JD00000000000000000000S1", 0, start) != actID {
		t.Fatal("the action task ID is not derived from the job")
	}
}

func TestQueueActionTasksOnce(t *testing.T) {
	items := newFakeItems()
	due := time.Date(2026, 12, 4, 18, 0, 0, 0, time.UTC)
	x := &fakeExtractor{o: Outcomes{Mine: []Action{{What: "Send the deck", Due: &due}}}}
	w := &fakeWhisper{pieces: map[string][]voice.Piece{"me-000.wav": {{Text: "a"}}}}
	q := NewQueue(QueueConfig{Dir: t.TempDir(), Transcriber: w, Items: items, Extractor: x, Retry: 20 * time.Millisecond})
	j := recordJob(t, q, "s1", start, Rate)
	// A first attempt that died after the action task was made, before
	// job.json recorded it (and before the description).
	j.ItemID, j.Outcomes = "s1", &x.o
	j.Done = map[string][]voice.Piece{"me-000.wav": {{Text: "a"}}, "others-000.wav": {}}
	items.texts["s1"], items.desc["s1"] = "t", ProgressDescription(100)
	items.AddMeetingTask(actionTaskID("s1", 0, start), "Send the deck", []string{"meeting"}, &due, "")
	items.n = 1
	q.SaveJob(j)
	runUntil(t, q, func() bool { _, err := os.Stat(q.SessionDir("s1")); return os.IsNotExist(err) })
	if items.n != 1 || x.calls != 0 {
		t.Fatalf("%d new task(s), %d model run(s)", items.n, x.calls)
	}
}

func TestQueueOutcomeErrorRetries(t *testing.T) {
	items := newFakeItems()
	x := &fakeExtractor{err: errors.New("the AI engine did not start in time")}
	w := &fakeWhisper{pieces: map[string][]voice.Piece{"me-000.wav": {{Text: "a"}}}}
	q := NewQueue(QueueConfig{Dir: t.TempDir(), Transcriber: w, Items: items, Extractor: x, Retry: 20 * time.Millisecond})
	q.Add(recordJob(t, q, "s1", start, Rate))
	// A failure: the job waits, and the task says why.
	runUntil(t, q, func() bool { d, _, _ := items.Description("s1"); return strings.Contains(d, "paused: local AI failed") })
	if _, err := os.Stat(q.SessionDir("s1")); err != nil {
		t.Fatal("the job was dropped")
	}
	// After maxFails failures: the rules, and the task is filed.
	runUntil(t, q, func() bool { _, err := os.Stat(q.SessionDir("s1")); return os.IsNotExist(err) })
	// maxFails counted attempts; one more is possible when the first
	// runUntil cancels the queue mid-call (a cancelled attempt isn't counted).
	if x.calls < maxFails || x.calls > maxFails+1 || !strings.Contains(items.desc["s1"], "From the rules") {
		t.Fatalf("%d attempts, description %q", x.calls, items.desc["s1"])
	}
}

func TestQueueOutcomeCancelRetriesWithoutCounting(t *testing.T) {
	items := newFakeItems()
	x := &fakeExtractor{err: context.Canceled}
	w := &fakeWhisper{pieces: map[string][]voice.Piece{"me-000.wav": {{Text: "a"}}}}
	q := NewQueue(QueueConfig{Dir: t.TempDir(), Transcriber: w, Items: items, Extractor: x, Retry: time.Hour})
	q.Add(recordJob(t, q, "s1", start, Rate))
	ctx, cancel := context.WithCancel(context.Background())
	x.onCall = cancel // the app quits while the model runs
	q.Run(ctx, nil)
	j := q.pending("")
	if len(j) != 1 || j[0].OutcomeFails != 0 || j[0].Outcomes != nil {
		t.Fatalf("%+v", j)
	}
}

func TestQueueRulesOutcomesKeepTheAINote(t *testing.T) {
	items := newFakeItems()
	x := &fakeExtractor{o: Outcomes{FromRules: true, Mine: []Action{{What: "Send it", WhenPhrase: "tomorrow"}}}}
	w := &fakeWhisper{pieces: map[string][]voice.Piece{"me-000.wav": {{Text: "a"}}}}
	q := NewQueue(QueueConfig{Dir: t.TempDir(), Transcriber: w, Items: items, Extractor: x})
	q.Add(recordJob(t, q, "s1", start, Rate))
	runUntil(t, q, func() bool { _, err := os.Stat(q.SessionDir("s1")); return os.IsNotExist(err) })
	if d := items.desc["s1"]; !strings.Contains(d, "(from what you said)") || !strings.HasSuffix(d, AINote) {
		t.Fatalf("%q", d)
	}
}

func (f *fakeExtractor) Rules(lines []Line) Outcomes {
	return Outcomes{FromRules: true, Mine: []Action{{What: "From the rules", WhenPhrase: "tomorrow"}}}
}

func TestQueueRefilingDoesNotStackOutcomes(t *testing.T) {
	items := newFakeItems()
	x := &fakeExtractor{o: Outcomes{Summary: []string{"Release is on track."}}}
	w := &fakeWhisper{}
	q := NewQueue(QueueConfig{Dir: t.TempDir(), Transcriber: w, Items: items, Extractor: x})
	j := recordJob(t, q, "s1", start, Rate)
	j.ItemID, j.TranscriptID, j.Outcomes = "s1", "ATTs1", &x.o
	j.Done = map[string][]voice.Piece{"me-000.wav": {{Text: "a"}}, "others-000.wav": {}}
	final := OutcomesMarkdown(x.o, time.Local) + "\n\n" + FinalDescription("ATTs1", 42*time.Minute, 1, false)
	// The app died after writing the description, before job.json said so.
	items.texts["s1"], items.desc["s1"] = "t", final+"\n\nmy notes"
	q.SaveJob(j)
	runUntil(t, q, func() bool { _, err := os.Stat(q.SessionDir("s1")); return os.IsNotExist(err) })
	if items.desc["s1"] != final+"\n\nmy notes" {
		t.Fatalf("stacked:\n%s", items.desc["s1"])
	}
}

func TestMeetingTaskHasNoDueTime(t *testing.T) {
	items := newFakeItems()
	due := time.Date(2026, 12, 4, 18, 0, 0, 0, time.UTC)
	x := &fakeExtractor{o: Outcomes{Mine: []Action{{What: "Send the deck", Due: &due}}}}
	w := &fakeWhisper{pieces: map[string][]voice.Piece{"me-000.wav": {{Text: "a"}}}}
	q := NewQueue(QueueConfig{Dir: t.TempDir(), Transcriber: w, Items: items, Extractor: x})
	q.Add(recordJob(t, q, "01JD00000000000000000000S1", start, Rate))
	runUntil(t, q, func() bool { _, err := os.Stat(q.SessionDir("01JD00000000000000000000S1")); return os.IsNotExist(err) })
	// The meeting is a record, not a to-do with a time: only its action items are due.
	if d := items.due["01JD00000000000000000000S1"]; d != nil {
		t.Fatalf("the meeting task is due %v", d)
	}
	if d := items.due[actionTaskID("01JD00000000000000000000S1", 0, start)]; d == nil || !d.Equal(due) {
		t.Fatalf("the action item's due %v", d)
	}
}

// slowWhisper reports progress every 30 s of audio and moves the clock as
// a model at real time would.
type slowWhisper struct {
	mu    sync.Mutex
	clock time.Time
}

func (w *slowWhisper) now() time.Time { w.mu.Lock(); defer w.mu.Unlock(); return w.clock }

func (w *slowWhisper) TranscribeLong(_ context.Context, path string, prog func(d, t time.Duration)) ([]voice.Piece, error) {
	st, _ := os.Stat(path)
	length := time.Duration(st.Size()-wavHeader) * time.Second / (2 * Rate)
	for d := 30 * time.Second; d <= length; d += 30 * time.Second {
		w.mu.Lock()
		w.clock = w.clock.Add(30 * time.Second)
		w.mu.Unlock()
		prog(d, length)
	}
	return nil, nil
}

func TestQueueProgressMovesWithinASegment(t *testing.T) {
	items := newFakeItems()
	w := &slowWhisper{clock: start}
	q := NewQueue(QueueConfig{Dir: t.TempDir(), Transcriber: w, Items: items, Now: w.now})
	j := recordJob(t, q, "s1", start, Rate)
	for _, f := range []string{"me-000.wav", "others-000.wav"} { // two 10-minute segments
		os.Truncate(filepath.Join(q.SessionDir("s1"), f), wavHeader+int64(10*60*2*Rate))
	}
	q.Add(j)
	runUntil(t, q, func() bool { _, err := os.Stat(q.SessionDir("s1")); return os.IsNotExist(err) })
	var seen []string
	for _, d := range items.descLog {
		if strings.HasPrefix(d, "_Transcribing…") {
			seen = append(seen, d)
		}
	}
	// 20 min of audio at real time: a line about every 30 s, with the time left.
	if len(seen) < 30 || seen[0] != "_Transcribing… 2% · about 20 min left_" && seen[0] != "_Transcribing… 2% · about 19 min left_" {
		t.Fatalf("%d progress lines, first %q", len(seen), seen)
	}
	if last := seen[len(seen)-1]; !strings.Contains(last, "97%") && !strings.Contains(last, "less than a minute") {
		t.Fatalf("last %q", last)
	}
}

func TestQueueReplacesTheRecordingLine(t *testing.T) {
	items := newFakeItems()
	block := make(chan struct{})
	w := &fakeWhisper{onCall: func(string) { <-block }}
	q := NewQueue(QueueConfig{Dir: t.TempDir(), Transcriber: w, Items: items})
	j := recordJob(t, q, "s1", start, Rate)
	if err := q.StartTask(&j, true); err != nil {
		t.Fatal(err)
	}
	if d := items.desc["s1"]; d != StatusRecordingLive {
		t.Fatalf("while recording %q", d)
	}
	q.Add(j) // the call ends
	if d, _, _ := items.Description("s1"); d != ProgressDescription(0) {
		t.Fatalf("after the call %q", d)
	}
	close(block)
	runUntil(t, q, func() bool { _, err := os.Stat(q.SessionDir("s1")); return os.IsNotExist(err) })
}
