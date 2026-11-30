package meeting

import (
	"context"
	"errors"
	"log"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/oklog/ulid/v2"
)

// Session is a meeting as the cards show it.
type Session struct {
	ID      string    `json:"id"`
	Subject string    `json:"subject"` // DefaultSubject when the calendar has none
	Start   time.Time `json:"start"`   // noticed (asking) or recording since
	// Phase is what the meeting card says: PhaseRecording, PhaseLive (the
	// live transcript has lines) or PhaseTranscribing (after the call).
	Phase string `json:"phase"`
	// ItemID is the meeting task (created when recording starts).
	ItemID string `json:"itemId"`
}

// Card phases (Session.Phase).
const (
	PhaseRecording    = "recording"
	PhaseLive         = "live"
	PhaseTranscribing = "transcribing"
)

// UI shows the meeting cards (the alert window, in the app).
type UI interface {
	Ask(s Session)    // "Transcribe this meeting?"
	Unask(id string)  // withdraw it
	Live(s Session)   // the card while recording (again when Phase changes)
	Unlive(id string) // recording over
	// LiveLine is a new line of the live transcript.
	LiveLine(id string, l Line)
	// Transcribing is the card after the call, until the task is filed.
	Transcribing(s Session)
	// Done withdraws that card (the task is filed, or will not be).
	Done(id string)
	Changed(st Status) // anything changed (tray tooltip, Settings)
}

// Capture is a running two-stream recording.
type Capture interface {
	// Stop ends it and returns each stream's segment files (base names).
	Stop() (me, others []string, err error)
}

// Capturer starts captures: the microphone and the loopback of device ("":
// the default output) into dir, on a timeline starting at t0.
type Capturer interface {
	Start(dir, device string, t0 time.Time) (Capture, error)
}

// CalendarInfo returns the calendar meeting happening at now, if any (the
// calendar reader; nil until it exists).
type CalendarInfo func(now time.Time) (subject string, end time.Time, ok bool)

// Status is the recorder's state for Settings and the tray.
type Status struct {
	Supported bool        `json:"supported"`
	State     State       `json:"state"`
	Session   Session     `json:"session"` // when asking or recording
	Queue     QueueStatus `json:"queue"`
	Error     string      `json:"error"` // the last capture or probe failure
	// Config is the Meetings settings now (an answer on a card can change
	// the mode, so Settings follows this).
	Config Config `json:"config"`
}

// RecorderConfig configures a Recorder.
type RecorderConfig struct {
	Probe    Probe
	Capturer Capturer
	UI       UI
	Queue    *Queue
	Config   func() Config
	// SetMode saves the mode ("Always for Teams" from the card).
	SetMode  func(mode string) error
	Calendar CalendarInfo
	Now      func() time.Time
	Poll     time.Duration // default 5 s
	// Live is the live transcript's model; LiveReady reports whether it is
	// on and ready now (nil: never).
	Live      LiveTranscriber
	LiveReady func() bool
	LiveEvery time.Duration // the live loop's step (default 4 s)
}

// Recorder polls the Probe while the feature is on, drives the Machine and
// carries out its effects.
type Recorder struct {
	c    RecorderConfig
	kick chan struct{}

	mu         sync.Mutex
	m          *Machine
	session    Session
	capture    Capture
	lastDevice string
	recording  atomic.Value // string: the session being captured ("" none)
	lastErr    string

	// liveMu guards the live transcript of the current recording: its
	// callbacks run on the live goroutine and must stop with the recording.
	liveMu     sync.Mutex
	liveOn     bool
	liveCancel context.CancelFunc
	liveLines  []Line
	liveFor    string         // the session liveLines belong to
	liveWG     sync.WaitGroup // the live goroutine, joined when recording stops
}

// NewRecorder returns a stopped recorder.
func NewRecorder(c RecorderConfig) *Recorder {
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Poll == 0 {
		c.Poll = 5 * time.Second
	}
	return &Recorder{c: c, kick: make(chan struct{}, 1), m: NewMachine(func() string { return ulid.Make().String() })}
}

// Run polls until ctx ends, then stops (and queues) a recording in flight.
func (r *Recorder) Run(ctx context.Context) {
	t := time.NewTicker(r.c.Poll)
	defer t.Stop()
	for {
		r.tick()
		select {
		case <-ctx.Done():
			r.mu.Lock()
			r.apply(r.m.Tick(r.c.Now(), Signals{}, Config{})) // as if turned off
			r.mu.Unlock()
			return
		case <-t.C:
		case <-r.kick:
		}
	}
}

// Kick runs a poll now (the config changed).
func (r *Recorder) Kick() {
	select {
	case r.kick <- struct{}{}:
	default:
	}
}

func (r *Recorder) tick() {
	cfg := r.c.Config()
	var s Signals
	if cfg.Enabled {
		var err error
		if s, err = r.c.Probe.Sample(); err != nil {
			r.setErr("probe: " + err.Error())
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lastDevice = s.Device // where Teams plays: the capture starting now loops it back
	r.apply(r.m.Tick(r.c.Now(), s, cfg))
}

func (r *Recorder) setErr(e string) {
	r.mu.Lock()
	changed := r.lastErr != e
	r.lastErr = e
	r.mu.Unlock()
	if changed {
		log.Printf("meeting: %s", e)
	}
}

// Answer applies the user's answer to the ask card.
func (r *Recorder) Answer(session, answer string) error {
	switch answer {
	case AnswerTranscribe, AnswerSkip, AnswerAlways:
	default:
		return errors.New("unknown answer")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.m.Answer(r.c.Now(), session, answer)
	if e.Always && r.c.SetMode != nil {
		if err := r.c.SetMode(ModeAlways); err != nil {
			log.Printf("meeting: save mode: %v", err)
		}
	}
	r.apply(e)
	return nil
}

// Stop ends the recording in flight (the Stop button).
func (r *Recorder) Stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.apply(r.m.Stop())
}

// Recording is the session being captured ("" if none).
func (r *Recorder) Recording() string {
	// Lock-free: the UI callbacks, made while r.mu is held, ask for it (the
	// tray tooltip re-renders synchronously).
	if id, ok := r.recording.Load().(string); ok {
		return id
	}
	return ""
}

// Status reports the recorder and its queue.
func (r *Recorder) Status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.statusLocked()
}

func (r *Recorder) statusLocked() Status {
	st, _ := r.m.State()
	s := Status{Supported: Supported(), State: st, Error: r.lastErr}
	if r.c.Config != nil {
		s.Config = r.c.Config()
	}
	if st == StateAsking || st == StateRecording {
		s.Session = r.session
	}
	if r.c.Queue != nil {
		s.Queue = r.c.Queue.Status()
	}
	return s
}

// apply carries out an effect. r.mu is held.
func (r *Recorder) apply(e Effect) {
	if e == (Effect{}) {
		return
	}
	now := r.c.Now()
	if e.Ask || e.Start && r.session.ID != e.Session {
		r.session = Session{ID: e.Session, Subject: DefaultSubject, Start: now}
		if r.c.Calendar != nil {
			if subj, end, ok := r.c.Calendar(now); ok {
				if subj != "" {
					r.session.Subject = subj
				}
				r.m.SetCalendarEnd(end)
			}
		}
	}
	if e.Unask {
		r.c.UI.Unask(e.Session)
	}
	if e.Ask {
		r.c.UI.Ask(r.session)
	}
	if e.Start {
		r.start(now)
	}
	if e.Stop {
		r.stop(now, e.Reason)
	}
	r.c.UI.Changed(r.statusLocked())
}

func (r *Recorder) start(now time.Time) {
	r.session.Start = now
	j := Job{ID: r.session.ID, Subject: r.subjectForJob(), Start: now, State: JobRecording}
	err := r.c.Queue.SaveJob(j)
	var c Capture
	if err == nil {
		c, err = r.c.Capturer.Start(r.c.Queue.SessionDir(j.ID), r.lastDevice, now)
	}
	if err != nil {
		r.lastErr = "capture: " + err.Error()
		log.Printf("meeting: %s", r.lastErr)
		os.RemoveAll(r.c.Queue.SessionDir(j.ID))
		r.m.Abort()
		return
	}
	r.capture, r.lastErr = c, ""
	r.recording.Store(r.session.ID)
	log.Printf("meeting: recording started")

	// The task now, so the meeting shows in the list while it goes on.
	live := r.c.Live != nil && r.c.LiveReady != nil && r.c.LiveReady()
	if err := r.c.Queue.StartTask(&j, live); err != nil {
		log.Printf("meeting: file task at start: %v", err) // the queue files it after the call
	}
	r.session.ItemID, r.session.Phase = j.ItemID, PhaseRecording

	r.liveMu.Lock()
	r.liveLines, r.liveFor, r.liveOn = nil, r.session.ID, true
	if lc, ok := c.(interface {
		Live() (*LiveBuffer, *LiveBuffer)
	}); ok && live {
		ctx, cancel := context.WithCancel(context.Background())
		r.liveCancel = cancel
		me, others := lc.Live()
		sess := r.session
		l := &Live{Me: me, Others: others, T: r.c.Live, Start: now, OnLine: func(line Line) { r.liveLine(sess, line) }, Every: r.c.LiveEvery}
		r.liveWG.Add(1)
		go func() {
			defer r.liveWG.Done()
			l.Run(ctx)
		}()
		log.Printf("meeting: live transcript on")
	}
	r.liveMu.Unlock()
	r.c.UI.Live(r.session)
}

// liveLine records a live line and shows it; the first one turns the card
// into "Live transcript". It runs on the live goroutine.
func (r *Recorder) liveLine(sess Session, line Line) {
	r.liveMu.Lock()
	defer r.liveMu.Unlock()
	if !r.liveOn || r.liveFor != sess.ID {
		return // the recording stopped meanwhile
	}
	r.liveLines = append(r.liveLines, line)
	if len(r.liveLines) == 1 {
		sess.Phase = PhaseLive
		r.c.UI.Live(sess)
	}
	r.c.UI.LiveLine(sess.ID, line)
}

// LiveLines returns the live transcript of a session so far (the current
// recording, or the last one until another starts), in time order.
func (r *Recorder) LiveLines(id string) []Line {
	r.liveMu.Lock()
	defer r.liveMu.Unlock()
	if id != r.liveFor {
		return []Line{}
	}
	out := slices.Clone(r.liveLines)
	slices.SortStableFunc(out, func(a, b Line) int { return a.At.Compare(b.At) })
	if out == nil {
		out = []Line{}
	}
	return out
}

func (r *Recorder) stop(now time.Time, reason string) {
	c := r.capture
	r.capture = nil
	r.recording.Store("")
	r.liveMu.Lock()
	r.liveOn = false
	if r.liveCancel != nil {
		r.liveCancel()
		r.liveCancel = nil
	}
	r.liveMu.Unlock()
	// Joined outside liveMu (its callbacks take it): a chunk in flight is
	// cancelled, so this is quick, and no live request outlives the
	// recording (or the app's voice engine at quit).
	r.liveWG.Wait()
	r.c.UI.Unlive(r.session.ID)
	if c == nil {
		return
	}
	me, others, err := c.Stop()
	if err != nil {
		log.Printf("meeting: capture stopped with: %v", err)
	}
	j := Job{ID: r.session.ID, Subject: r.subjectForJob(), Start: r.session.Start, End: now, Me: me, Others: others, ItemID: r.session.ItemID}
	log.Printf("meeting: recording stopped (%s) after %v", reason, now.Sub(r.session.Start).Round(time.Second))
	// The card first: a short job can be filed (and its card dropped) before
	// Add returns.
	s := r.session
	s.Phase = PhaseTranscribing
	r.c.UI.Transcribing(s)
	if err := r.c.Queue.Add(j); err != nil {
		log.Printf("meeting: queue: %v", err)
		r.c.UI.Done(s.ID) // no job will drop it
	}
}

// subjectForJob is the session's subject, "" for the default (so the task
// title says DefaultSubject either way).
func (r *Recorder) subjectForJob() string {
	if r.session.Subject == DefaultSubject {
		return ""
	}
	return r.session.Subject
}
