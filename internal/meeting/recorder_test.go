package meeting

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeProbe struct {
	mu sync.Mutex
	s  Signals
}

func (p *fakeProbe) set(s Signals) { p.mu.Lock(); p.s = s; p.mu.Unlock() }
func (p *fakeProbe) Sample() (Signals, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.s, nil
}

type fakeCapture struct {
	dir     string
	stopped bool
}

func (c *fakeCapture) Stop() ([]string, []string, error) {
	c.stopped = true
	os.WriteFile(filepath.Join(c.dir, "me-000.wav"), wavHeaderBytes(0), 0o644)
	os.WriteFile(filepath.Join(c.dir, "others-000.wav"), wavHeaderBytes(0), 0o644)
	return []string{"me-000.wav"}, []string{"others-000.wav"}, nil
}

type fakeCapturer struct {
	last   *fakeCapture
	device string
	fail   error
}

func (f *fakeCapturer) Start(dir, device string, _ time.Time) (Capture, error) {
	if f.fail != nil {
		return nil, f.fail
	}
	f.device = device
	f.last = &fakeCapture{dir: dir}
	return f.last, nil
}

type fakeUI struct {
	mu     sync.Mutex
	events []string
	last   Status
}

func (u *fakeUI) add(e string)              { u.mu.Lock(); u.events = append(u.events, e); u.mu.Unlock() }
func (u *fakeUI) Ask(s Session)             { u.add("ask:" + s.Subject) }
func (u *fakeUI) Unask(string)              { u.add("unask") }
func (u *fakeUI) Live(s Session)            { u.add("live:" + s.Subject) }
func (u *fakeUI) Unlive(string)             { u.add("unlive") }
func (u *fakeUI) LiveLine(_ string, l Line) { u.add("line:" + l.Text) }
func (u *fakeUI) Transcribing(s Session)    { u.add("transcribing:" + s.Subject) }
func (u *fakeUI) Done(string)               {}
func (u *fakeUI) Changed(st Status)         { u.mu.Lock(); u.last = st; u.mu.Unlock() }

func TestRecorderStartStopQueuesJob(t *testing.T) {
	now := t0
	cfg := Config{Enabled: true, Mode: ModeAsk}
	probe, capt, ui := &fakeProbe{}, &fakeCapturer{}, &fakeUI{}
	q := NewQueue(QueueConfig{Dir: t.TempDir()})
	r := NewRecorder(RecorderConfig{
		Probe: probe, Capturer: capt, UI: ui, Queue: q,
		Config:  func() Config { return cfg },
		SetMode: func(m string) error { cfg.Mode = m; return nil },
		Now:     func() time.Time { return now },
		Calendar: func(time.Time) (string, time.Time, bool) {
			return "Sprint review", t0.Add(time.Hour), true
		},
	})
	probe.set(Signals{Render: true, Mic: true, Device: "{dev}"})
	r.tick()
	st := r.Status()
	if st.State != StateAsking || st.Session.Subject != "Sprint review" {
		t.Fatalf("status %+v", st)
	}
	if err := r.Answer(st.Session.ID, "bogus"); err == nil {
		t.Fatal("bad answer accepted")
	}
	now = now.Add(10 * time.Second)
	if err := r.Answer(st.Session.ID, AnswerAlways); err != nil {
		t.Fatal(err)
	}
	if cfg.Mode != ModeAlways || capt.device != "{dev}" || r.Recording() != st.Session.ID {
		t.Fatalf("mode %q device %q recording %q", cfg.Mode, capt.device, r.Recording())
	}
	if j := q.pending(""); len(j) != 1 || j[0].State != JobRecording {
		t.Fatalf("job.json while recording: %+v", j)
	}
	// Teams' audio stops; 60 s later the recording is queued.
	probe.set(Signals{Mic: true})
	now = now.Add(30 * time.Second)
	r.tick()
	now = now.Add(61 * time.Second)
	r.tick()
	if !capt.last.stopped || r.Recording() != "" {
		t.Fatal("not stopped")
	}
	jobs := q.pending("")
	if len(jobs) != 1 || jobs[0].State != JobQueued || jobs[0].Subject != "Sprint review" || len(jobs[0].Me) != 1 ||
		!jobs[0].Start.Equal(t0.Add(10*time.Second)) || !jobs[0].End.Equal(now) {
		t.Fatalf("queued %+v", jobs)
	}
	want := []string{"ask:Sprint review", "unask", "live:Sprint review", "unlive", "transcribing:Sprint review"}
	if len(ui.events) != len(want) {
		t.Fatalf("ui %v", ui.events)
	}
	for i := range want {
		if ui.events[i] != want[i] {
			t.Fatalf("ui %v", ui.events)
		}
	}
}

func TestRecorderCaptureFailureHolds(t *testing.T) {
	cfg := Config{Enabled: true, Mode: ModeAlways}
	probe, ui := &fakeProbe{}, &fakeUI{}
	q := NewQueue(QueueConfig{Dir: t.TempDir()})
	r := NewRecorder(RecorderConfig{Probe: probe, Capturer: &fakeCapturer{fail: errors.New("no device")}, UI: ui, Queue: q,
		Config: func() Config { return cfg }, Now: func() time.Time { return t0 }})
	probe.set(Signals{Render: true, Mic: true})
	r.tick()
	st := r.Status()
	if st.State != StateHolding || st.Error == "" || r.Recording() != "" {
		t.Fatalf("status %+v", st)
	}
	if len(q.pending("")) != 0 {
		t.Fatal("a failed start left a job")
	}
	r.tick() // the same meeting is not retried every poll
	if len(ui.events) != 0 {
		t.Fatalf("ui %v", ui.events)
	}
}

// reentrantUI asks the recorder for its state from inside the callbacks,
// as the app's tray tooltip does.
type reentrantUI struct {
	fakeUI
	r    *Recorder
	seen []string
}

func (u *reentrantUI) Changed(st Status) { u.seen = append(u.seen, u.r.Recording()) }

func TestRecorderCallbacksMayAskForState(t *testing.T) {
	cfg := Config{Enabled: true, Mode: ModeAlways}
	probe := &fakeProbe{}
	ui := &reentrantUI{}
	r := NewRecorder(RecorderConfig{Probe: probe, Capturer: &fakeCapturer{}, UI: ui, Queue: NewQueue(QueueConfig{Dir: t.TempDir()}),
		Config: func() Config { return cfg }, Now: func() time.Time { return t0 }})
	ui.r = r
	probe.set(Signals{Render: true, Mic: true})
	done := make(chan struct{})
	go func() { r.tick(); r.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("deadlock: a UI callback asked for Recording()")
	}
	if len(ui.seen) != 2 || ui.seen[0] == "" || ui.seen[1] != "" {
		t.Fatalf("seen %q", ui.seen)
	}
}

// liveCapture is a fakeCapture with live buffers.
type liveCapture struct {
	fakeCapture
	me, others *LiveBuffer
}

func (c *liveCapture) Live() (*LiveBuffer, *LiveBuffer) { return c.me, c.others }

type liveCapturer struct{ last *liveCapture }

func (f *liveCapturer) Start(dir, _ string, _ time.Time) (Capture, error) {
	f.last = &liveCapture{fakeCapture: fakeCapture{dir: dir}, me: NewLiveBuffer(), others: NewLiveBuffer()}
	return f.last, nil
}

// phaseUI records the phases the live card goes through.
type phaseUI struct {
	fakeUI
	phases []string
	lines  []string
}

func (u *phaseUI) Live(s Session) {
	u.mu.Lock()
	u.phases = append(u.phases, s.Phase)
	u.mu.Unlock()
}
func (u *phaseUI) LiveLine(_ string, l Line) {
	u.mu.Lock()
	u.lines = append(u.lines, l.Who+":"+l.Text)
	u.mu.Unlock()
}
func (u *phaseUI) Transcribing(s Session) {
	u.mu.Lock()
	u.phases = append(u.phases, s.Phase)
	u.mu.Unlock()
}

func TestRecorderTaskAtStartAndLiveTranscript(t *testing.T) {
	cfg := Config{Enabled: true, Mode: ModeAlways, Live: true}
	items := newFakeItems()
	probe, capt, ui := &fakeProbe{}, &liveCapturer{}, &phaseUI{}
	f := &fakeLive{text: func(int) string { return "Let's review the release." }}
	q := NewQueue(QueueConfig{Dir: t.TempDir(), Items: items})
	r := NewRecorder(RecorderConfig{Probe: probe, Capturer: capt, UI: ui, Queue: q,
		Config: func() Config { return cfg }, Now: time.Now,
		Live: f, LiveReady: func() bool { return true }, LiveEvery: 20 * time.Millisecond})
	probe.set(Signals{Render: true, Mic: true})
	r.tick()
	id := r.Recording()
	if id == "" || items.desc[id] != StatusRecordingLive || !strings.HasPrefix(items.texts[id], "Meeting: Teams call (") {
		t.Fatalf("task at start: %q %q", items.texts[id], items.desc[id])
	}
	if j := q.pending(""); len(j) != 1 || j[0].ItemID != id {
		t.Fatalf("job %+v", j)
	}
	// Someone speaks, then pauses: a live line, and the card becomes "live".
	capt.last.others.Append(liveTone(3))
	capt.last.others.Append(liveQuiet(3))
	capt.last.me.Append(liveQuiet(6))
	deadline := time.Now().Add(5 * time.Second)
	for len(r.LiveLines(id)) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	ui.mu.Lock()
	phases, lines := slices.Clone(ui.phases), slices.Clone(ui.lines)
	ui.mu.Unlock()
	if len(lines) != 1 || lines[0] != "Others:Let's review the release." || strings.Join(phases, ",") != "recording,live" {
		t.Fatalf("phases %v, lines %v", phases, lines)
	}
	r.Stop()
	ui.mu.Lock()
	phases = slices.Clone(ui.phases)
	ui.mu.Unlock()
	if phases[len(phases)-1] != PhaseTranscribing {
		t.Fatalf("after the call: %v", phases)
	}
	if j := q.pending(""); len(j) != 1 || j[0].ItemID != id || j[0].State != JobQueued {
		t.Fatalf("queued job %+v", j)
	}
	if got := r.LiveLines(id); len(got) != 1 {
		t.Fatalf("live lines after the call: %v", got)
	}
}
