package app

import (
	"context"
	"errors"
	"log"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"awesome-reminder/internal/core"
	"awesome-reminder/internal/meeting"
	"awesome-reminder/internal/model"
	"awesome-reminder/internal/myday"
	"awesome-reminder/internal/parser"
	"awesome-reminder/internal/store"
	"awesome-reminder/internal/voice"
)

// Alert card kinds of meeting notes (AlertCard.Kind).
const (
	KindMeetingAsk  = "meeting-ask"  // "Transcribe this meeting?"
	KindMeetingLive = "meeting-live" // "Recording" / "Live transcript", with Open and Stop
	KindMeetingDone = "meeting-done" // "Transcribing" after the call, with Open
)

// EventMeetingStatus carries meeting.Status whenever it changes.
const EventMeetingStatus = "meeting:status"

// EventMeetingLive carries MeetingLiveLine: a new line of the live transcript.
const EventMeetingLive = "meeting:live"

// EventMeetingLiveModel carries voice.LiveStatus (the live model's download).
const EventMeetingLiveModel = "meeting:live-model"

// MeetingLiveLine is one live transcript line of a session (its task ID).
type MeetingLiveLine struct {
	Session string       `json:"session"`
	Line    meeting.Line `json:"line"`
}

func init() {
	application.RegisterEvent[meeting.Status](EventMeetingStatus)
	application.RegisterEvent[MeetingLiveLine](EventMeetingLive)
	application.RegisterEvent[voice.LiveStatus](EventMeetingLiveModel)
}

// meetingTooltip is the tray tooltip line while a meeting is recorded.
const meetingTooltip = "● Transcribing meeting"

// showMeetingCard adds (or replaces, by key) a meeting card and shows the
// alert window.
func (s *Service) showMeetingCard(c AlertCard) {
	q := &s.alerts
	q.mu.Lock()
	defer q.mu.Unlock()
	q.cards = slices.DeleteFunc(q.cards, func(o AlertCard) bool { return o.Key == c.Key })
	q.cards = append(q.cards, c)
	s.d.Windows.ShowAlerts()
	s.emitAlertsLocked()
}

// dropMeetingCard removes a meeting card.
func (s *Service) dropMeetingCard(key string) {
	s.removeAlerts(func(c AlertCard) bool { return c.Key == key }, true)
}

func meetingCard(kind string, m meeting.Session) AlertCard {
	return AlertCard{Key: kind + ":" + m.ID, Kind: kind, Meeting: m.ID, Phase: m.Phase, Text: m.Subject, DueAt: m.Start, Tags: []string{}, People: []string{}}
}

// meetingUI shows the recorder's cards in the alert window and reports its
// status to the frontend and the tray.
type meetingUI struct {
	svc     *Service
	emit    func(name string, data any)
	changed func() // the tray tooltip
}

func (u meetingUI) Ask(m meeting.Session)  { u.svc.showMeetingCard(meetingCard(KindMeetingAsk, m)) }
func (u meetingUI) Unask(id string)        { u.svc.dropMeetingCard(KindMeetingAsk + ":" + id) }
func (u meetingUI) Live(m meeting.Session) { u.svc.showMeetingCard(meetingCard(KindMeetingLive, m)) }
func (u meetingUI) Unlive(id string)       { u.svc.dropMeetingCard(KindMeetingLive + ":" + id) }
func (u meetingUI) LiveLine(id string, l meeting.Line) {
	u.emit(EventMeetingLive, MeetingLiveLine{Session: id, Line: l})
}
func (u meetingUI) Transcribing(m meeting.Session) {
	u.svc.showMeetingCard(meetingCard(KindMeetingDone, m))
}
func (u meetingUI) Changed(st meeting.Status) {
	u.emit(EventMeetingStatus, st)
	u.changed()
}

// meetingItems is the queue's view of the list.
type meetingItems struct{ c *core.Core }

func (m meetingItems) AddMeetingTask(id, text string, tags []string, due *time.Time, desc string) (string, error) {
	it, err := m.c.AddMeetingTask(id, text, tags, due, desc)
	return it.ID, err
}

func (m meetingItems) Description(id string) (string, bool, error) {
	it, err := m.c.Item(id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return "", false, nil
	case err != nil:
		return "", false, err
	case it.Status == model.StatusDeleted:
		return "", false, nil
	}
	return it.Description, true, nil
}

func (m meetingItems) SetDescription(id, md string) error {
	_, err := m.c.SetDescription(id, md)
	return err
}

func (m meetingItems) AddTranscript(id string, md []byte) (string, error) {
	a, err := m.c.AddTextAttachment(id, md)
	return a.ID, err
}

// meetingDue is the meeting task's due time: the end of the working day
// (Settings › Reminders) on the day the meeting ended, or the same time the
// next day when that has passed.
func meetingDue(c *core.Core) func(end time.Time) *time.Time {
	return func(end time.Time) *time.Time {
		hh, mm := 18, 0
		if s, err := c.Settings(); err == nil {
			if h, m, ok := strings.Cut(s.EndOfDay, ":"); ok {
				if a, err := strconv.Atoi(h); err == nil {
					if b, err := strconv.Atoi(m); err == nil {
						hh, mm = a, b
					}
				}
			}
		}
		now := c.Now().In(time.Local)
		if end.After(now) {
			now = end.In(time.Local)
		}
		due := time.Date(now.Year(), now.Month(), now.Day(), hh, mm, 0, 0, time.Local)
		if !due.After(now) {
			due = due.AddDate(0, 0, 1)
		}
		return &due
	}
}

// MeetingService is the frontend's meeting notes backend (Settings ›
// Meetings, the meeting cards, the Transcript section).
type MeetingService struct {
	dir    string
	core   *core.Core
	rec    *meeting.Recorder
	queue  *meeting.Queue
	vm     *voice.Manager
	runner *meetingRunner

	mu  sync.Mutex
	cfg meeting.Config
}

// Supported reports whether meeting notes work on this system.
func (m *MeetingService) Supported() bool { return meeting.Supported() }

// Config returns the Meetings settings.
func (m *MeetingService) Config() meeting.Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// SetConfig saves the Meetings settings and applies them at once. Lifting
// "Don't sync transcripts" queues the existing transcripts for sync.
func (m *MeetingService) SetConfig(c meeting.Config) error {
	if c.Enabled && !meeting.Supported() {
		return errors.New("meeting notes are not available on this system")
	}
	if c.Mode != meeting.ModeAlways {
		c.Mode = meeting.ModeAsk
	}
	m.mu.Lock()
	prev := m.cfg
	if err := meeting.SaveConfig(m.dir, c); err != nil {
		m.mu.Unlock()
		return err
	}
	m.cfg = c
	m.mu.Unlock()
	if c.SyncTranscripts && !prev.SyncTranscripts {
		if err := m.core.RequeueAttachments(core.MimeMarkdown); err != nil {
			log.Printf("meeting: requeue transcripts: %v", err)
		}
	}
	// Turning Live transcript on is the consent to its one-time download
	// (progress as EventMeetingLiveModel).
	if c.Live && m.vm.LiveStatus().State == "absent" {
		if err := m.vm.InstallLive(); err != nil {
			log.Printf("meeting: live model: %v", err)
		}
	}
	m.rec.Kick()
	return nil
}

func (m *MeetingService) setMode(mode string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.cfg // read, change and save under one lock
	c.Mode = mode
	if err := meeting.SaveConfig(m.dir, c); err != nil {
		return err
	}
	m.cfg = c
	return nil
}

// Status reports the recorder and the transcription queue.
func (m *MeetingService) Status() meeting.Status { return m.rec.Status() }

// Answer answers a meeting's ask card: "transcribe", "skip" or "always".
func (m *MeetingService) Answer(session, answer string) error { return m.rec.Answer(session, answer) }

// Stop ends the recording in flight.
func (m *MeetingService) Stop() { m.rec.Stop() }

// Transcript returns a transcript attachment's Markdown.
func (m *MeetingService) Transcript(attID string) (string, error) {
	s, err := m.core.AttachmentText(attID)
	if errors.Is(err, store.ErrNotFound) {
		return "", errors.New("this transcript is kept on the computer that recorded the meeting")
	}
	return s, err
}

// meetingRunner starts and joins the recorder and the queue.
type meetingRunner struct {
	svc    *MeetingService
	wg     sync.WaitGroup
	cancel context.CancelFunc
}

// start runs the recorder and the queue until ctx ends or stop.
func (r *meetingRunner) start(ctx context.Context) {
	ctx, r.cancel = context.WithCancel(ctx)
	r.wg.Add(2)
	go func() { defer r.wg.Done(); r.svc.rec.Run(ctx) }()
	go func() { defer r.wg.Done(); r.svc.queue.Run(ctx, r.svc.rec.Recording) }()
}

// wait stops and joins both (a recording in flight is stopped and queued
// first). Safe on nil and before start.
func (r *meetingRunner) wait() {
	if r == nil {
		return
	}
	if r.cancel != nil {
		r.cancel()
	}
	r.wg.Wait()
}

// ServiceShutdown stops meeting notes when the app quits, before the voice
// engine (registered earlier, so shut down later) goes away: a
// transcription cut short resumes at the next start.
func (m *MeetingService) ServiceShutdown() error {
	m.runner.wait()
	return nil
}

// registerMeeting builds meeting notes on c and binds MeetingService. Its
// cards go through svc; changed re-renders the tray tooltip.
func registerMeeting(app *application.App, c *core.Core, svc *Service, vm *voice.Manager, mai meeting.MeetingAI, dir string, changed func()) *meetingRunner {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("meeting dir: %v", err)
	}
	ms := &MeetingService{dir: dir, core: c, vm: vm, cfg: meeting.LoadConfig(dir)}
	c.SetLocalOnly(func(mime string) bool { return mime == core.MimeMarkdown && !ms.Config().SyncTranscripts })
	emit := func(name string, data any) { app.Event.Emit(name, data) }
	ms.queue = meeting.NewQueue(meeting.QueueConfig{
		Dir: dir, Transcriber: vm, Items: meetingItems{c}, Config: ms.Config, Due: meetingDue(c),
		// Phase 2: summary, action items and decisions from the local AI, or
		// the promise rules on what the user said when it is not set up.
		Extractor: &meeting.Extractor{AI: mai, Times: meetingTimes(c)},
		OnStatus: func(st meeting.QueueStatus) {
			if st.Current != "" {
				svc.setMeetingProgress(st.Current, st.Progress)
			}
			if ms.rec != nil {
				emit(EventMeetingStatus, ms.rec.Status())
			}
		},
		// The after-the-call card goes once the task is filed.
		OnFiled: func(id string) { svc.dropMeetingCard(KindMeetingDone + ":" + id) },
	})
	ms.rec = meeting.NewRecorder(meeting.RecorderConfig{
		Probe: meeting.NewProbe(), Capturer: meeting.NewCapturer(), Queue: ms.queue,
		UI:       meetingUI{svc: svc, emit: emit, changed: changed},
		Config:   ms.Config,
		SetMode:  ms.setMode,
		Calendar: meetingCalendar(svc),
		// The live transcript: on in Settings and its model downloaded.
		Live:      vm,
		LiveReady: func() bool { return ms.Config().Live && vm.LiveStatus().State == "ready" },
	})
	ms.runner = &meetingRunner{svc: ms}
	app.RegisterService(application.NewService(ms))
	return ms.runner
}

// tooltip is the tray line for the meeting state ("" when idle).
func (r *meetingRunner) tooltip() string {
	if r == nil || r.svc.rec.Recording() == "" {
		return ""
	}
	return meetingTooltip
}

// currentMeeting picks the calendar meeting a call happening at now belongs
// to: not all-day, started by now (or within 10 minutes: people join
// early) and not yet over; a Teams meeting wins, then the latest start.
func currentMeeting(ms []myday.Meeting, now time.Time) (myday.Meeting, bool) {
	var best myday.Meeting
	found := false
	for _, m := range ms {
		if m.AllDay || m.Start.After(now.Add(10*time.Minute)) || !m.End.After(now) {
			continue
		}
		teams := strings.Contains(strings.ToLower(m.JoinURL), "teams")
		bestTeams := strings.Contains(strings.ToLower(best.JoinURL), "teams")
		if !found || (teams && !bestTeams) || (teams == bestTeams && m.Start.After(best.Start)) {
			best, found = m, true
		}
	}
	return best, found
}

// meetingCalendar is the recorder's calendar: My day's source (nil until a
// calendar reader is set up, then the subject defaults to "Teams call").
func meetingCalendar(s *Service) meeting.CalendarInfo {
	return func(now time.Time) (string, time.Time, bool) {
		if s.d.Meetings == nil {
			return "", time.Time{}, false
		}
		cal := s.meetings(now.Add(-6*time.Hour), now.Add(time.Hour))
		m, ok := currentMeeting(cal.Meetings, now)
		return m.Subject, m.End, ok
	}
}

// meetingTimes are the time settings due phrases said in a meeting resolve
// with: a date without a time lands at the end of the working day
// (Settings › Reminders), and "next week" is the configured day.
func meetingTimes(c *core.Core) func() parser.Config {
	return func() parser.Config {
		s, err := c.Settings()
		if err != nil {
			return parser.Config{Loc: time.Local, NextWeekDay: time.Monday}
		}
		cfg := s.ParserConfig(time.Local)
		eod := parser.Clock{Hour: 17}
		if h, m, ok := strings.Cut(s.EndOfDay, ":"); ok {
			if a, err := strconv.Atoi(h); err == nil {
				if b, err := strconv.Atoi(m); err == nil {
					eod = parser.Clock{Hour: a, Minute: b}
				}
			}
		}
		cfg.EndOfDay, cfg.DefaultTime, cfg.NextWeekTime = eod, eod, eod
		return cfg
	}
}

// setMeetingProgress shows a transcription's percent on its after-the-call
// card, if it has one.
func (s *Service) setMeetingProgress(id string, pct int) {
	q := &s.alerts
	q.mu.Lock()
	defer q.mu.Unlock()
	for i := range q.cards {
		if q.cards[i].Key == KindMeetingDone+":"+id && q.cards[i].Progress != pct {
			q.cards[i].Progress = pct
			s.emitAlertsLocked()
			return
		}
	}
}

// LiveTranscript is the live transcript of a meeting so far (its session,
// which is also its task's ID), in time order; empty once another meeting
// has started.
func (m *MeetingService) LiveTranscript(session string) []meeting.Line {
	return m.rec.LiveLines(session)
}

// Recording is the session being recorded now ("" if none).
func (m *MeetingService) Recording() string { return m.rec.Recording() }

// LiveModel reports the live transcript's model (its download).
func (m *MeetingService) LiveModel() voice.LiveStatus { return m.vm.LiveStatus() }

// CancelLiveModel stops the live model's download.
func (m *MeetingService) CancelLiveModel() { m.vm.CancelLive() }
