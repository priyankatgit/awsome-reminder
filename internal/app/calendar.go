package app

import (
	"context"
	"errors"
	"log"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"awesome-reminder/internal/core"
	"awesome-reminder/internal/mailwatch"
	"awesome-reminder/internal/meetwatch"
	"awesome-reminder/internal/myday"
	"awesome-reminder/internal/settings"
)

// EventCalendarStatus carries meetwatch.Status whenever it changes.
const EventCalendarStatus = "calendar:status"

// KindHeadsUp is the alert kind of a meeting heads-up (not the meeting notes cards).
const KindHeadsUp = "heads-up"

func init() {
	application.RegisterEvent[meetwatch.Status](EventCalendarStatus)
}

// CalendarReader reads the Outlook calendar and opens an item in Outlook
// (*outlook.Reader).
type CalendarReader interface {
	Meetings(ctx context.Context, from, to time.Time) ([]myday.Meeting, error)
	Display(ctx context.Context, entryID string) error
}

// CalendarService is Settings › Calendar and the meeting heads-up's "Open in
// Outlook", bound to the frontend next to Service. Its watcher is My day's
// meetings source.
type CalendarService struct {
	c  *core.Core
	r  CalendarReader
	w  *meetwatch.Watcher
	wg sync.WaitGroup
}

// newCalendarService wires a calendar watcher to the core and the alert window.
func newCalendarService(c *core.Core, svc *Service, r CalendarReader, emit func(string, any)) *CalendarService {
	cs := &CalendarService{c: c, r: r}
	cs.w = meetwatch.New(meetwatch.Deps{
		Read: r.Meetings, Settings: c.Settings, Notified: c.WasNotified, MarkNotified: c.MarkNotified,
		Now: c.Now, Loc: time.Local,
		// Off the watcher's goroutine, like showAlerts.
		OnHeadsUp: func(h meetwatch.HeadsUp) { go svc.showMeeting(h) },
		OnStatus: func(s meetwatch.Status) {
			if emit != nil {
				emit(EventCalendarStatus, s)
			}
		},
	})
	return cs
}

func (cs *CalendarService) start(ctx context.Context) {
	cs.wg.Add(1)
	go func() {
		defer cs.wg.Done()
		cs.w.Run(ctx)
	}()
}

func (cs *CalendarService) wait() { cs.wg.Wait() }

// Supported reports whether this computer can read classic Outlook.
func (cs *CalendarService) Supported() bool { return runtime.GOOS == "windows" }

// Status is the calendar watcher's state for Settings' status line.
func (cs *CalendarService) Status() meetwatch.Status { return cs.w.Status() }

// Settings returns the calendar settings.
func (cs *CalendarService) Settings() (settings.Calendar, error) {
	s, err := cs.c.Settings()
	return s.Calendar, err
}

// SaveSettings replaces the calendar settings and reads the calendar at once.
func (cs *CalendarService) SaveSettings(next settings.Calendar) (settings.Calendar, error) {
	out, err := cs.c.SaveCalendarSettings(func(cur *settings.Calendar) { *cur = next })
	if err != nil {
		return settings.Calendar{}, err
	}
	cs.w.Kick()
	return out, nil
}

// OpenMeeting shows an appointment in Outlook (only on the user's click).
func (cs *CalendarService) OpenMeeting(entryID string) error {
	if entryID == "" {
		return errors.New("This meeting can't be opened in Outlook")
	}
	ctx, cancel := context.WithTimeout(context.Background(), displayTimeout)
	defer cancel()
	err := cs.r.Display(ctx, entryID)
	if errors.Is(err, mailwatch.ErrNotRunning) {
		return errors.New("Open Outlook (classic) first")
	}
	return err
}

// showMeeting shows a meeting heads-up card. A card for the same meeting
// (same key) is never added twice.
func (s *Service) showMeeting(h meetwatch.HeadsUp) {
	m := h.Meeting
	c := AlertCard{Key: h.Key, Kind: KindHeadsUp, Text: m.Subject, DueAt: m.Start, Tags: []string{}, People: []string{},
		JoinURL: m.JoinURL, Location: m.Location, EntryID: m.EntryID}
	if c.Text == "" {
		c.Text = "(no subject)"
	}
	// The prep reads the store, so it is done before the queue lock.
	if p, err := s.d.Core.MeetingPrep(prepMeeting(m)); err != nil {
		log.Printf("heads-up: meeting prep: %v", err)
	} else if !p.Empty() {
		c.Prep = &p
	}
	q := &s.alerts
	q.mu.Lock()
	defer q.mu.Unlock()
	if slices.ContainsFunc(q.cards, func(o AlertCard) bool { return o.Key == c.Key }) {
		return
	}
	// A rescheduled meeting's new heads-up replaces its earlier card.
	same := c.Key[:strings.LastIndex(c.Key, "|")+1]
	q.cards = slices.DeleteFunc(q.cards, func(o AlertCard) bool { return o.Kind == KindHeadsUp && strings.HasPrefix(o.Key, same) })
	q.cards = append(q.cards, c)
	s.d.Windows.ShowAlerts()
	s.emitAlertsLocked()
}

// prepMeeting is what the prep needs to know about a meeting.
func prepMeeting(m myday.Meeting) core.PrepMeeting {
	people := make([]core.PrepPerson, len(m.Attendees))
	for i, a := range m.Attendees {
		people[i] = core.PrepPerson{Name: a.Name, Addr: a.Addr}
	}
	return core.PrepMeeting{Subject: m.Subject, Solo: m.Solo, Agenda: m.Agenda, People: people}
}
