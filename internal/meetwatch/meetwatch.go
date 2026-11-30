// Package meetwatch keeps today's and tomorrow's classic-Outlook meetings:
// it polls the calendar while Settings › Calendar is on, serves My day
// (myday.MeetingsSource) with a copy from today when Outlook closes, and
// fires one heads-up alert per meeting occurrence before it starts.
//
// Nothing here logs subjects, locations or links: counts and timings only.
package meetwatch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"slices"
	"sort"
	"sync"
	"time"

	"awesome-reminder/internal/mailwatch"
	"awesome-reminder/internal/myday"
	"awesome-reminder/internal/settings"
)

const (
	// PollInterval is how often the calendar is read while on.
	PollInterval = 5 * time.Minute
	// pollTimeout bounds one background read.
	pollTimeout = 20 * time.Second
	// fresh is how long a read serves My day before it reads again.
	fresh = time.Minute
)

// Watcher states (Settings › Calendar's status line).
const (
	StateOff         = "off"
	StateWaiting     = "waiting"  // Outlook (classic) is not running
	StateWatching    = "watching" // the last read worked
	StateError       = "error"
	StateBlocked     = "blocked" // programmatic access refused; stopped for this run
	StateUnsupported = "unsupported"
)

// Status is what Settings shows.
type Status struct {
	State     string    `json:"state"`
	Error     string    `json:"error"`
	CheckedAt time.Time `json:"checkedAt"`
	Today     int       `json:"today"` // timed meetings today
}

// HeadsUp is one meeting about to start.
type HeadsUp struct {
	Key     string        // the notify key: one per occurrence and start time
	Meeting myday.Meeting //
	Lead    time.Duration // how long before the start it fired
}

// Deps are the watcher's collaborators.
type Deps struct {
	// Read reads the meetings overlapping [from, to); mailwatch.ErrNotRunning
	// when Outlook is closed (it is never started).
	Read         func(ctx context.Context, from, to time.Time) ([]myday.Meeting, error)
	Settings     func() (settings.Settings, error)
	Notified     func(key string) (bool, error)
	MarkNotified func(key string, at time.Time) error
	Now          func() time.Time
	Loc          *time.Location
	OnHeadsUp    func(HeadsUp)
	OnStatus     func(Status)
}

// Watcher keeps the meetings and fires the heads-ups.
type Watcher struct {
	d    Deps
	kick chan struct{}

	mu       sync.Mutex
	cache    []myday.Meeting // today's and tomorrow's, by start
	cacheDay string          // the local date the cache was read on
	readAt   time.Time       // when the cache was read
	status   Status
	lastOn   bool // the switch at the last successful settings read
	blocked  bool // Outlook refused programmatic access: no more reads this run
}

// New creates a watcher; Run starts it.
func New(d Deps) *Watcher {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Loc == nil {
		d.Loc = time.Local
	}
	return &Watcher{d: d, kick: make(chan struct{}, 1), status: Status{State: StateOff}}
}

// Kick makes Run read now (the switch was turned on, a setting changed).
func (w *Watcher) Kick() {
	select {
	case w.kick <- struct{}{}:
	default:
	}
}

// Status returns the current status.
func (w *Watcher) Status() Status {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.status
}

func (w *Watcher) setStatus(fn func(*Status)) {
	w.mu.Lock()
	fn(&w.status)
	s := w.status
	w.mu.Unlock()
	if w.d.OnStatus != nil {
		w.d.OnStatus(s)
	}
}

func (w *Watcher) midnight(t time.Time) time.Time {
	l := t.In(w.d.Loc)
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, w.d.Loc)
}

// on reports the calendar switch, and the settings.
// A failed settings read keeps the last known switch, so one bad read
// doesn't stop the watcher. Turning it off drops the cached meetings.
func (w *Watcher) settings() (settings.Settings, bool) {
	st, err := w.d.Settings()
	w.mu.Lock()
	defer w.mu.Unlock()
	if err != nil {
		return settings.Defaults("windows"), w.lastOn && !w.blocked
	}
	w.lastOn = st.Calendar.On
	if !w.lastOn {
		w.cache, w.cacheDay = nil, ""
	}
	return st, w.lastOn && !w.blocked
}

// PollOnce reads today's and tomorrow's meetings into the cache.
func (w *Watcher) PollOnce(ctx context.Context) error {
	if _, on := w.settings(); !on {
		w.mu.Lock()
		blocked := w.blocked
		w.mu.Unlock()
		if !blocked {
			w.setStatus(func(s *Status) { *s = Status{State: StateOff} })
		}
		return nil
	}
	rctx, cancel := context.WithTimeout(ctx, pollTimeout)
	defer cancel()
	err := w.read(rctx, true)
	if err != nil && rctx.Err() != nil && ctx.Err() == nil {
		w.setStatus(func(s *Status) {
			s.State, s.Error = StateError, "Reading the Outlook calendar took too long; trying again in 5 minutes"
		})
	}
	return err
}

// read reads today's and tomorrow's meetings into the cache and sets the
// status. A failure of the caller's own context (My day's short wait while
// the COM thread is busy) leaves the status alone; without report (My day's
// reads) leaves the status alone on any other failure too.
func (w *Watcher) read(ctx context.Context, report bool) error {
	now := w.d.Now()
	from := w.midnight(now)
	start := time.Now()
	ms, err := w.d.Read(ctx, from, from.AddDate(0, 0, 2))
	switch {
	case err != nil && ctx.Err() != nil:
		return err
	case err != nil && !report && !errors.Is(err, mailwatch.ErrNotRunning) && !errors.Is(err, mailwatch.ErrBlocked):
		return err
	case errors.Is(err, mailwatch.ErrBlocked):
		w.mu.Lock()
		w.blocked = true
		w.mu.Unlock()
		log.Printf("meetwatch: Outlook blocked programmatic access; stopped until the app restarts")
		w.setStatus(func(s *Status) { s.State, s.Error = StateBlocked, mailwatch.ErrBlocked.Error() })
		return err
	case errors.Is(err, mailwatch.ErrNotRunning):
		w.setStatus(func(s *Status) { s.State, s.Error = StateWaiting, "" })
		return err
	case errors.Is(err, mailwatch.ErrUnsupported):
		w.setStatus(func(s *Status) { s.State, s.Error = StateUnsupported, err.Error() })
		return err
	case err != nil:
		w.setStatus(func(s *Status) { s.State, s.Error = StateError, "Couldn't read the Outlook calendar: "+err.Error() })
		return err
	}
	sort.SliceStable(ms, func(i, j int) bool { return ms[i].Start.Before(ms[j].Start) })
	w.mu.Lock()
	w.cache, w.cacheDay, w.readAt = ms, from.Format(time.DateOnly), now
	w.mu.Unlock()
	today := countToday(ms, from)
	log.Printf("meetwatch: read %d meetings (%d today) in %dms", len(ms), today, time.Since(start).Milliseconds())
	w.setStatus(func(s *Status) { *s = Status{State: StateWatching, CheckedAt: now, Today: today} })
	return nil
}

func countToday(ms []myday.Meeting, midnight time.Time) int {
	n := 0
	for _, m := range ms {
		if !m.AllDay && m.Start.Before(midnight.AddDate(0, 0, 1)) && m.End.After(midnight) {
			n++
		}
	}
	return n
}

func overlapping(ms []myday.Meeting, from, to time.Time) []myday.Meeting {
	out := []myday.Meeting{}
	for _, m := range ms {
		if m.Start.Before(to) && m.End.After(from) {
			out = append(out, m)
		}
	}
	return out
}

// Meetings implements myday.MeetingsSource: the meetings overlapping
// [from, to), read live unless the last read is under a minute old. With
// Outlook closed it returns today's earlier copy (if any) as
// CalendarOutlookClosed; with the switch off, CalendarOff.
func (w *Watcher) Meetings(ctx context.Context, from, to time.Time) (myday.Calendar, error) {
	if _, on := w.settings(); !on {
		return myday.Calendar{State: myday.CalendarOff, Meetings: []myday.Meeting{}}, nil
	}
	now := w.d.Now()
	today := w.midnight(now).Format(time.DateOnly)
	w.mu.Lock()
	cached, day, at := slices.Clone(w.cache), w.cacheDay, w.readAt
	w.mu.Unlock()
	if day == today && now.Sub(at) < fresh {
		return myday.Calendar{State: myday.CalendarOK, Meetings: overlapping(cached, from, to)}, nil
	}
	if err := w.read(ctx, false); err != nil {
		if day != today {
			cached = nil
		}
		if errors.Is(err, mailwatch.ErrNotRunning) || len(cached) == 0 && day != today {
			return myday.Calendar{State: myday.CalendarOutlookClosed, Meetings: overlapping(cached, from, to)}, nil
		}
		// Outlook is open but busy (or the wait was short): today's copy stands.
		return myday.Calendar{State: myday.CalendarOK, Meetings: overlapping(cached, from, to)}, nil
	}
	w.mu.Lock()
	cached = slices.Clone(w.cache)
	w.mu.Unlock()
	return myday.Calendar{State: myday.CalendarOK, Meetings: overlapping(cached, from, to)}, nil
}

// NotifyKey is the heads-up's key in the notification log: one per
// occurrence and start time, so a rescheduled meeting alerts once at its new
// time, and never twice for one time.
func NotifyKey(m myday.Meeting) string {
	sum := sha256.Sum256([]byte(m.Key))
	return fmt.Sprintf("meet|%s|%d", hex.EncodeToString(sum[:8]), m.Start.Unix())
}

// due returns the heads-ups to fire at now from the cache, and the next time
// one comes due (zero if none). A heads-up fires from Start-lead until
// Start; once the meeting has started it is dropped.
func (w *Watcher) due(st settings.Settings, now time.Time) ([]HeadsUp, time.Time, error) {
	lead := st.Calendar.HeadsUp
	if lead <= 0 {
		return nil, time.Time{}, nil
	}
	w.mu.Lock()
	ms := slices.Clone(w.cache)
	if w.cacheDay != w.midnight(now).Format(time.DateOnly) {
		ms = nil // yesterday's read of "tomorrow" may be stale: wait for today's
	}
	w.mu.Unlock()
	var fire []HeadsUp
	var next time.Time
	for _, m := range ms {
		if m.AllDay || (m.Solo && st.Calendar.SkipSolo) || !m.Start.After(now) {
			continue
		}
		at := m.Start.Add(-lead)
		if at.After(now) {
			if next.IsZero() || at.Before(next) {
				next = at
			}
			continue
		}
		key := NotifyKey(m)
		done, err := w.d.Notified(key)
		if err != nil {
			return nil, time.Time{}, err
		}
		if !done {
			fire = append(fire, HeadsUp{Key: key, Meeting: m, Lead: lead})
		}
	}
	return fire, next, nil
}

// Check fires the heads-ups due at now and returns when the next one is due.
func (w *Watcher) Check() time.Time {
	st, on := w.settings()
	if !on {
		return time.Time{}
	}
	now := w.d.Now()
	fire, next, err := w.due(st, now)
	if err != nil {
		log.Printf("meetwatch: heads-up check failed: %v", err)
		return time.Time{}
	}
	for _, h := range fire {
		if err := w.d.MarkNotified(h.Key, now); err != nil {
			log.Printf("meetwatch: marking a heads-up failed: %v", err)
			continue
		}
		if w.d.OnHeadsUp != nil {
			w.d.OnHeadsUp(h)
		}
	}
	return next
}

// Run reads the calendar every PollInterval while it is on, and wakes for
// each heads-up, until ctx ends. Off, it only waits for Kick.
func (w *Watcher) Run(ctx context.Context) {
	var lastPoll time.Time
	for {
		_, on := w.settings()
		now := w.d.Now()
		if on && (lastPoll.IsZero() || now.Sub(lastPoll) >= PollInterval) {
			if err := w.PollOnce(ctx); err != nil && !errors.Is(err, mailwatch.ErrNotRunning) && ctx.Err() == nil {
				log.Printf("meetwatch: read failed")
			}
			lastPoll = now
		} else if !on {
			lastPoll = time.Time{}
			w.mu.Lock()
			blocked := w.blocked
			w.mu.Unlock()
			if !blocked {
				w.setStatus(func(s *Status) { *s = Status{State: StateOff} })
			}
		}
		var tick <-chan time.Time
		var timer *time.Timer
		if on {
			wait := PollInterval - w.d.Now().Sub(lastPoll)
			if next := w.Check(); !next.IsZero() {
				if d := next.Sub(w.d.Now()); d < wait {
					wait = d
				}
			}
			timer = time.NewTimer(max(wait, time.Second))
			tick = timer.C
		}
		select {
		case <-ctx.Done():
		case <-w.kick:
			lastPoll = time.Time{} // read now
		case <-tick:
		}
		if timer != nil {
			timer.Stop()
		}
		if ctx.Err() != nil {
			return
		}
	}
}
