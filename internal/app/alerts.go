package app

import (
	"context"
	"errors"
	"log"
	"slices"
	"sync"
	"time"

	"awesome-reminder/internal/ai"
	"awesome-reminder/internal/core"
	"awesome-reminder/internal/model"
	"awesome-reminder/internal/myday"
	"awesome-reminder/internal/scheduler"
)

// AlertCard is one alert as the alert window shows it: the scheduler's alert
// plus the item details the card displays.
type AlertCard struct {
	Key       string        `json:"key"`    // scheduler.Alert.Key; unique in the queue
	ItemID    string        `json:"itemId"` // "" for a sweep card
	Text      string        `json:"text"`
	DueAt     time.Time     `json:"dueAt"`
	Lead      time.Duration `json:"lead"`   // nanoseconds; 0 = at due time
	Missed    bool          `json:"missed"` // fired more than 2 min late
	Tags      []string      `json:"tags"`   // never nil
	Recurring bool          `json:"recurring"`
	Snoozed   bool          `json:"snoozed"` // fired at the end of a snooze

	Kind         string    `json:"kind"`         // scheduler.Alert.Kind: "", "nudge", "sweep", "brief" or "chase"; a chase card is an awaiting item's one alert (WaitingSince = when the wait began)
	Person       string    `json:"person"`       // the item's OwedTo
	Source       string    `json:"source"`       // the item's Source
	WaitingSince time.Time `json:"waitingSince"` // a nudge: when the reply was captured
	People       []string  `json:"people"`       // a sweep: who replies are owed to; never nil

	// A meeting heads-up (kind "heads-up"): DueAt is the start.
	JoinURL  string `json:"joinUrl"`  // the online-meeting link, or ""
	Location string `json:"location"` // the meeting's location, or ""
	EntryID  string `json:"entryId"`  // opens the appointment in Outlook
	// Prep is who is coming and what is open with them; nil when empty.
	Prep *core.Prep `json:"prep,omitempty"`
	// Meeting is the meeting session of a meeting card (Kind
	// KindMeetingAsk or KindMeetingLive); Text is its subject, DueAt when it
	// was noticed or started recording.
	Meeting string `json:"meeting"`
	// Phase is a meeting card's phase (meeting.Phase*); Progress its
	// transcription percent after the call.
	Phase    string `json:"phase"`
	Progress int    `json:"progress"`

	// Wrap is the end-of-day wrap (kind "sweep"); nil on every other card.
	Wrap *core.Wrap `json:"wrap"`
}

// alertQueue holds the cards the alert window shows, oldest first. Its mutex
// is also held across the window calls and the event that follow a change,
// so the window state always matches the queue (a concurrent dismiss can't
// hide the window after an alert was added). Nothing on the main thread takes
// it, so waiting there for the main thread cannot deadlock.
type alertQueue struct {
	mu    sync.Mutex
	cards []AlertCard
}

// card enriches a scheduler alert with the item's tags, recurrence and
// reply fields. An item that can't be read still gets a card from the alert
// alone; a sweep has no item. stale reports an alert for an occurrence before
// the item's current DueAt: it was fired before the item moved on or was
// marked done, and reached here late. A morning brief gets today's counts as
// its text, and with nothing to report it is stale too: not shown.
func (s *Service) card(a scheduler.Alert) (c AlertCard, stale bool) {
	c = AlertCard{Key: a.Key, ItemID: a.ItemID, Text: a.Text, DueAt: a.DueAt, Lead: a.Lead, Missed: a.Missed, Snoozed: a.Snooze, Tags: []string{},
		Kind: a.Kind, WaitingSince: a.WaitingSince, People: append([]string{}, a.People...)}
	if a.Kind == scheduler.KindBrief {
		return s.briefCard(c)
	}
	if a.Kind == scheduler.KindSweep {
		return s.wrapCard(c)
	}
	if s.d.Core == nil || a.ItemID == "" {
		return c, false
	}
	it, err := s.d.Core.Item(a.ItemID)
	if err != nil {
		log.Printf("alert %s: item: %v", a.Key, err)
		return c, false
	}
	c.Tags = append(c.Tags, it.Tags...)
	c.Recurring = it.RRule != ""
	c.Person, c.Source = it.OwedTo, it.Source
	return c, it.DueAt != nil && a.DueAt.Before(*it.DueAt)
}

// briefCard fills the morning brief's text from My day's counts; stale when
// they are all zero (or the day can't be read).
func (s *Service) briefCard(c AlertCard) (AlertCard, bool) {
	if s.d.Core == nil {
		return c, true
	}
	d, err := s.day()
	if err != nil {
		log.Printf("alert %s: my day: %v", c.Key, err)
		return c, true
	}
	c.Text = myday.BriefText(d.Counts)
	return c, c.Text == ""
}

// dayCard reports a card that belongs to no item but to a day: the sweep
// and the morning brief.
func dayCard(kind string) bool { return kind == scheduler.KindSweep || kind == scheduler.KindBrief }

// showAlerts adds alerts the queue doesn't hold yet and shows the alert
// window. It is called from the scheduler's fire callback (off its loop). A
// card for a later occurrence of a recurring item replaces the item's cards
// for earlier ones, and one for an earlier occurrence than a queued card is
// dropped, so an item never shows cards for two occurrences. A sweep or
// brief card has no item and a slot per kind: a newer one replaces the
// older, and the queue never holds two of a kind.
func (s *Service) showAlerts(alerts []scheduler.Alert) {
	cards := make([]AlertCard, 0, len(alerts))
	for _, a := range alerts {
		c, stale := s.card(a)
		switch {
		case stale:
		case c.Kind == scheduler.KindBrief && s.d.BriefSummary != nil:
			// Waits for the local AI's summary on its own, so the other
			// cards of this batch show at once.
			s.briefs.Add(1)
			go func() {
				defer s.briefs.Done()
				s.showBrief(c)
			}()
		default:
			cards = append(cards, c)
		}
	}
	s.queueCards(cards)
}

// Morning brief with local AI (My day design, goal 4): the card waits up to
// briefWait for the model's day summary and shows the counts if it is not
// ready by then (or fails, or AI is off). A summary that arrives later,
// within briefLate, replaces the counts while the card is still shown.
var (
	briefWait = 15 * time.Second
	briefLate = 2 * time.Minute
)

// showBrief queues a brief card c (holding the counts) with the summary as
// its text when the model writes it in time. The summary is never logged.
func (s *Service) showBrief(c AlertCard) {
	life := s.d.Life
	if life.Err() != nil {
		return // shutting down
	}
	lines, err := s.dayLines()
	if err != nil {
		log.Printf("alert %s: my day: %v", c.Key, err)
		s.queueCards([]AlertCard{c})
		return
	}
	res := make(chan string, 1)
	go func() {
		ctx, cancel := context.WithTimeout(life, briefLate)
		defer cancel()
		start := time.Now()
		text, err := s.d.BriefSummary(ctx, lines)
		if err != nil {
			if !errors.Is(err, ai.ErrUnavailable) {
				log.Printf("alert %s: day summary failed after %v: %v", c.Key, time.Since(start).Round(time.Millisecond), err)
			}
			text = ""
		}
		res <- text
	}()
	select {
	case text := <-res:
		if life.Err() != nil {
			return // no window may open while the app quits
		}
		if text != "" {
			c.Text = text
		}
		s.queueCards([]AlertCard{c})
	case <-time.After(briefWait):
		if life.Err() != nil {
			<-res
			return
		}
		s.queueCards([]AlertCard{c})
		if text := <-res; text != "" && life.Err() == nil {
			s.setCardText(c.Key, text)
		}
	case <-life.Done():
		<-res // the summary's ctx is done too: it returns at once
	}
}

// setCardText replaces a queued card's text; nothing when it was dismissed.
func (s *Service) setCardText(key, text string) {
	q := &s.alerts
	q.mu.Lock()
	defer q.mu.Unlock()
	i := slices.IndexFunc(q.cards, func(c AlertCard) bool { return c.Key == key })
	if i < 0 {
		return
	}
	q.cards[i].Text = text
	s.emitAlertsLocked()
}

// queueCards adds cards the queue doesn't hold yet and shows the alert
// window (see showAlerts for the rules).
func (s *Service) queueCards(cards []AlertCard) {
	q := &s.alerts
	q.mu.Lock()
	defer q.mu.Unlock()
	added := 0
	for _, c := range cards {
		if dayCard(c.Kind) {
			if slices.ContainsFunc(q.cards, func(o AlertCard) bool {
				return o.Key == c.Key || (o.Kind == c.Kind && o.DueAt.After(c.DueAt))
			}) {
				continue
			}
			q.cards = slices.DeleteFunc(q.cards, func(o AlertCard) bool { return o.Kind == c.Kind })
			q.cards = append(q.cards, c)
			added++
			continue
		}
		if slices.ContainsFunc(q.cards, func(o AlertCard) bool {
			return o.Key == c.Key || (!dayCard(o.Kind) && o.ItemID == c.ItemID && o.DueAt.After(c.DueAt))
		}) {
			continue
		}
		q.cards = slices.DeleteFunc(q.cards, func(o AlertCard) bool {
			return !dayCard(o.Kind) && o.ItemID == c.ItemID && o.DueAt.Before(c.DueAt)
		})
		q.cards = append(q.cards, c)
		added++
	}
	if added == 0 {
		return
	}
	s.d.Windows.ShowAlerts()
	s.emitAlertsLocked()
}

// removeAlerts drops the cards matching drop. When the queue becomes empty
// the alert window is hidden (unless hide is false: it is already closing).
func (s *Service) removeAlerts(drop func(AlertCard) bool, hide bool) {
	q := &s.alerts
	q.mu.Lock()
	defer q.mu.Unlock()
	n := len(q.cards)
	q.cards = slices.DeleteFunc(q.cards, drop)
	if len(q.cards) == n {
		return
	}
	if len(q.cards) == 0 && hide {
		s.d.Windows.DismissAlerts()
	}
	s.emitAlertsLocked()
}

// emitAlertsLocked sends the current queue to the alert window. q.mu is held.
func (s *Service) emitAlertsLocked() {
	if s.d.Emit != nil {
		s.d.Emit(EventAlertsShow, cloneCards(s.alerts.cards))
	}
}

// dropItemAlerts removes every card of an item (it was done, snoozed or
// deleted, from the alert window or anywhere else). The sweep card has no
// item and is never dropped this way.
func (s *Service) dropItemAlerts(id string) {
	if id == "" {
		return
	}
	s.removeAlerts(func(c AlertCard) bool { return c.ItemID == id }, true)
}

// remoteApplied drops the alert cards that changes pulled from another
// machine made stale: the item is no longer open (done or deleted there), its
// snooze changed, or its occurrence moved (dropStaleCards). An edit that
// leaves the occurrence alone, e.g. of the text, keeps them.
func (s *Service) remoteApplied(applied []core.Applied) {
	s.d.Push.kick()
	for _, a := range applied {
		switch {
		case a.After.Status != model.StatusOpen:
			s.dropItemAlerts(a.After.ID)
		case a.Before == nil: // new here: it has no cards
		case !sameTime(a.Before.SnoozeUntil, a.After.SnoozeUntil):
			s.dropItemAlerts(a.After.ID)
		default:
			s.dropStaleCards(*a.Before, a.After)
		}
	}
}

// advanceRecurring is the scheduler's before-plan step: it moves recurring
// reminders not marked done to their latest occurrence (core.AdvanceRecurring,
// ruling R15) and drops the moved items' cards, which were for an earlier
// occurrence. It returns when the scheduler must run it again.
func (s *Service) advanceRecurring(now time.Time) (time.Time, error) {
	moved, wake, err := s.d.Core.AdvanceRecurring(now)
	if len(moved) > 0 {
		log.Printf("recurring: moved %d item(s) to their latest occurrence", len(moved))
	}
	for _, id := range moved {
		s.dropItemAlerts(id)
	}
	return wake, err
}

// latestCardDue is the latest occurrence an item has a card for (zero if
// none).
func (s *Service) latestCardDue(id string) time.Time {
	s.alerts.mu.Lock()
	defer s.alerts.mu.Unlock()
	var due time.Time
	for _, c := range s.alerts.cards {
		if c.ItemID == id && c.DueAt.After(due) {
			due = c.DueAt
		}
	}
	return due
}

// alertsClosed forgets the queue when the alert window was closed by the
// user (e.g. Alt+F4); the window is already going away.
func (s *Service) alertsClosed() {
	s.removeAlerts(func(AlertCard) bool { return true }, false)
}

// PendingAlerts returns the alert window's cards, oldest first. The alert
// page calls it when it loads, so alerts fired before it was ready show.
func (s *Service) PendingAlerts() []AlertCard {
	s.alerts.mu.Lock()
	defer s.alerts.mu.Unlock()
	return cloneCards(s.alerts.cards)
}

// cloneCards copies cards; never nil, so the frontend always gets an array.
func cloneCards(cards []AlertCard) []AlertCard {
	return append([]AlertCard{}, cards...)
}

// DismissAlert removes one card; the window hides when none are left. The
// card's phone push is cancelled too, lead-time cards excepted.
func (s *Service) DismissAlert(key string) {
	var gone []AlertCard
	s.removeAlerts(func(c AlertCard) bool {
		if c.Key != key {
			return false
		}
		gone = append(gone, c)
		return true
	}, true)
	s.d.Push.dismiss(gone)
}

// DismissAlerts removes every card and hides the alert window, cancelling
// the cards' phone pushes, lead-time cards excepted.
func (s *Service) DismissAlerts() {
	q := &s.alerts
	q.mu.Lock()
	gone := q.cards
	q.cards = nil
	s.d.Windows.DismissAlerts()
	s.emitAlertsLocked()
	q.mu.Unlock()
	s.d.Push.dismiss(gone)
}

// ResizeAlerts sets the alert window's height (CSS pixels) to fit its cards.
func (s *Service) ResizeAlerts(height int) { s.d.Windows.ResizeAlerts(height) }
