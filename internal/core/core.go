// Package core holds the domain operations (capture, done, snooze, view)
// shared by the scheduler and the UI service. It is plain Go, no Wails.
package core

import (
	"errors"
	"fmt"
	"log"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	"awesome-reminder/internal/model"
	"awesome-reminder/internal/parser"
	"awesome-reminder/internal/recur"
	"awesome-reminder/internal/reply"
	"awesome-reminder/internal/settings"
	"awesome-reminder/internal/store"
)

// ErrEmpty is returned when the input has no text left after parsing.
var ErrEmpty = errors.New("empty input")

// errUnchanged, returned by a write or mutate function, ends it successfully
// without saving or notifying listeners.
var errUnchanged = errors.New("unchanged")

// Core implements the domain operations on top of a store.
type Core struct {
	st  *store.Store
	now func() time.Time
	loc *time.Location

	// opMu serializes every mutation, including its read-modify-write, since
	// the UI service and the scheduler call Core concurrently. OnChange
	// listeners run after it is released.
	opMu sync.Mutex

	mu       sync.Mutex
	onChange func()
	attDir   string // guarded by mu
	// localOnly reports attachment types that never sync (guarded by mu).
	localOnly func(mime string) bool
}

// New creates a Core. loc is the user's local zone, used to parse input and
// as the zone recorded on newly captured items.
func New(st *store.Store, now func() time.Time, loc *time.Location) *Core {
	if loc == nil {
		loc = time.Local
	}
	return &Core{st: st, now: now, loc: loc}
}

// OnChange registers fn, called after every successful mutation. The last
// registration wins.
func (c *Core) OnChange(fn func()) {
	c.mu.Lock()
	c.onChange = fn
	c.mu.Unlock()
}

func (c *Core) changed() {
	c.mu.Lock()
	fn := c.onChange
	c.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// settings loads current settings, falling back to defaults if the stored
// ones are invalid so parsing always has a usable configuration.
func (c *Core) settings() (settings.Settings, error) {
	s, err := c.st.LoadSettings(runtime.GOOS)
	if err != nil {
		return s, err
	}
	if s.Validate() != nil {
		return settings.Defaults(runtime.GOOS), nil
	}
	return s, nil
}

func (c *Core) parse(input string) (parser.Result, settings.Settings, error) {
	s, err := c.settings()
	if err != nil {
		return parser.Result{}, s, err
	}
	return parser.Parse(input, c.now().In(c.loc), s.ParserConfig(c.loc)), s, nil
}

// itemLoc is the zone of an item, falling back to the core's zone.
func (c *Core) itemLoc(it model.Item) *time.Location {
	return recur.Loc(it.TZ, c.loc)
}

func withInbox(tags []string) []string {
	if len(tags) == 0 {
		return []string{inboxTag}
	}
	return tags
}

func kindFor(due *time.Time) model.Kind {
	if due != nil {
		return model.KindReminder
	}
	return model.KindTodo
}

// Preview parses input without saving anything.
func (c *Core) Preview(input string) Preview {
	if rest, ok := NoteLine(input); ok {
		return notePreview(rest)
	}
	r, s, err := c.parse(input)
	if err != nil {
		return Preview{Kind: model.KindTodo, Text: input, Tags: []string{inboxTag}, Alerts: []string{}, Warnings: []string{err.Error()}}
	}
	p := Preview{
		Kind: kindFor(r.DueAt), Text: r.Text, Tags: withInbox(r.Tags), DueAt: r.DueAt, RRule: r.RRule, Priority: r.Priority,
		Alerts: []string{}, Warnings: r.Warnings,
	}
	if p.Warnings == nil {
		p.Warnings = []string{}
	}
	if r.DueAt != nil {
		p.Human = humanDue(*r.DueAt, r.RRule, c.loc)
		p.Alerts = alertLabels(*r.DueAt, c.now(), s.LeadTimes)
	}
	return p
}

// WithDue re-renders input with its time replaced by due (tags, text and
// recurrence are kept). A to-do becomes a reminder at due.
func (c *Core) WithDue(input string, due time.Time) string {
	r, _, err := c.parse(input)
	if err != nil {
		return input
	}
	d := due.UTC()
	return parser.Render(r.Text, r.Tags, &d, r.RRule, r.Priority, c.loc)
}

// Capture parses input and stores a new open item.
func (c *Core) Capture(input string) (model.Item, error) {
	if _, ok := NoteLine(input); ok {
		return c.CaptureNote(input, "")
	}
	return c.capture(input, nil)
}

// CaptureReply is Capture for a reply the user owes: the input is parsed the
// same way, then the reply fields are set from m. A non-empty quote becomes
// the description as a markdown block quote, capped by reply.CapQuote.
func (c *Core) CaptureReply(input string, m reply.Meta) (model.Item, error) {
	return c.capture(input, func(it *model.Item) {
		it.Reply = true
		it.OwedTo = strings.TrimSpace(m.OwedTo)
		it.Source = strings.TrimSpace(m.Source)
		if strings.TrimSpace(m.Quote) != "" {
			it.Description = reply.QuoteMarkdown(reply.CapQuote(m.Quote))
		}
	})
}

// capture parses input and stores a new open item, after adjust (if any)
// has set extra fields on it.
func (c *Core) capture(input string, adjust func(*model.Item)) (model.Item, error) {
	r, _, err := c.parse(input)
	if err != nil {
		return model.Item{}, err
	}
	if r.Text == "" {
		return model.Item{}, ErrEmpty
	}
	now := c.now().UTC()
	it := model.Item{
		ID: ulid.Make().String(), Kind: kindFor(r.DueAt), Text: r.Text, Tags: withInbox(r.Tags),
		DueAt: r.DueAt, TZ: c.loc.String(), RRule: r.RRule, Priority: r.Priority, Status: model.StatusOpen,
		CreatedAt: now,
	}
	if adjust != nil {
		adjust(&it)
	}
	if err := c.write(func() error { return c.save(&it, now) }); err != nil {
		return model.Item{}, err
	}
	return it, nil
}

// write runs fn under the operation lock and, if it succeeded, notifies
// listeners after the lock is released. fn returning errUnchanged is a
// success that notifies no one.
func (c *Core) write(fn func() error) error {
	c.opMu.Lock()
	err := fn()
	c.opMu.Unlock()
	if errors.Is(err, errUnchanged) {
		return nil
	}
	if err != nil {
		return err
	}
	c.changed()
	return nil
}

// nextStamp is the update stamp for a record last stamped at prev (zero for a
// new record): now at millisecond precision, but always strictly after prev.
// Two saves in the same millisecond, or an edit of a version stamped by a
// device with a faster clock, then still beat the version they replace under
// last-writer-wins, so the newer one is never skipped as "equal" by a push.
func nextStamp(now, prev time.Time) time.Time {
	t := time.UnixMilli(now.UnixMilli()).UTC()
	if prev.IsZero() {
		return t
	}
	if p := time.UnixMilli(prev.UnixMilli()).UTC(); !t.After(p) {
		t = p.Add(time.Millisecond)
	}
	return t
}

// save stamps the update metadata and stores the item. it.UpdatedAt still
// holds the stamp of the version being replaced (zero for a new item).
// Callers hold opMu.
func (c *Core) save(it *model.Item, now time.Time) error {
	it.UpdatedAt = nextStamp(now, it.UpdatedAt)
	it.UpdatedBy = c.st.DeviceID()
	return c.st.Put(*it)
}

// mutate loads an item, applies fn, and saves it, all under the operation
// lock. If fn returns errUnchanged the item is returned as loaded, unsaved.
func (c *Core) mutate(id string, fn func(it *model.Item, now time.Time) error) (model.Item, error) {
	var it model.Item
	err := c.write(func() error {
		var err error
		if it, err = c.st.Get(id); err != nil {
			return fmt.Errorf("item %s: %w", id, err)
		}
		now := c.now().UTC()
		if err := fn(&it, now); err != nil {
			return err
		}
		return c.save(&it, now)
	})
	if err != nil {
		return model.Item{}, err
	}
	return it, nil
}

// EditText returns the editable one-line form of an item. The implicit
// inbox tag is left out when it is the only tag; Update adds it back. A
// note is its title and #tags as they are: Update reads no dates in a note,
// so nothing needs quoting.
func (c *Core) EditText(id string) (string, error) {
	it, err := c.st.Get(id)
	if err != nil {
		return "", fmt.Errorf("item %s: %w", id, err)
	}
	tags := it.Tags
	if len(tags) == 1 && tags[0] == inboxTag {
		tags = nil
	}
	if it.Kind == model.KindNote {
		line := it.Text
		for _, t := range tags {
			line += " #" + t
		}
		return line, nil
	}
	return parser.Render(it.Text, tags, it.DueAt, it.RRule, it.Priority, c.itemLoc(it)), nil
}

// Update re-parses input for an existing item. ID, CreatedAt, LeadTimes, TZ
// and Status are kept; any snooze is cleared. An open item left without a
// rule drops the DoneAt it kept from being marked done while recurring.
func (c *Core) Update(id, input string) (model.Item, error) {
	if cur, err := c.st.Get(id); err == nil && cur.Kind == model.KindNote {
		return c.updateNote(id, input)
	}
	r, _, err := c.parse(input)
	if err != nil {
		return model.Item{}, err
	}
	if r.Text == "" {
		return model.Item{}, ErrEmpty
	}
	return c.mutate(id, func(it *model.Item, _ time.Time) error {
		if it.Kind == model.KindNote {
			return ErrNotATask // turned into a note since the check above
		}
		it.Kind, it.Text, it.Tags = kindFor(r.DueAt), r.Text, withInbox(r.Tags)
		it.DueAt, it.RRule, it.SnoozeUntil = r.DueAt, r.RRule, nil
		it.Priority = r.Priority
		clearStaleDone(it)
		return nil
	})
}

// Done completes an item. A recurring item instead advances DueAt to its next
// occurrence after now and stays open.
func (c *Core) Done(id string) (model.Item, error) {
	return c.DoneThrough(id, time.Time{})
}

// DoneThrough is Done for an alert about the occurrence due at through: a
// recurring item advances to its first occurrence after through as well,
// even when through is after DueAt. The scheduler alerts ahead for the next
// occurrence of an item left un-done, so Done on that alert completes it
// rather than the overdue one. A zero through is plain Done.
func (c *Core) DoneThrough(id string, through time.Time) (model.Item, error) {
	return c.mutate(id, func(it *model.Item, now time.Time) error {
		if it.Kind == model.KindNote {
			return ErrNotATask
		}
		return c.doneThrough(it, now, through)
	})
}

// doneThrough applies DoneThrough to it. Callers hold opMu.
func (c *Core) doneThrough(it *model.Item, now, through time.Time) error {
	done := now
	it.DoneAt, it.SnoozeUntil = &done, nil
	if it.RRule != "" && it.DueAt != nil {
		after := now
		if through.After(after) {
			after = through
		}
		next, err := recur.Next(it.RRule, *it.DueAt, after, c.itemLoc(*it))
		if err != nil {
			return err
		}
		it.DueAt = &next
		return nil
	}
	it.Status = model.StatusDone
	if it.Reply || it.MailKind == model.MailKindAwaiting {
		it.ReplyOutcome = model.ReplyReplied // an awaiting item's Got it
	}
	return nil
}

// DoneOccurrence is Done for a reply from elsewhere (a phone) about the
// occurrence due at occ, compared in whole seconds. It applies, as
// DoneThrough(id, occ), only when the item is open and occ is still a live
// occurrence: the item has no due time (a reply accepts any occ), occ is its
// due time, or the item recurs and occ is a later occurrence of its rule
// that is not in the future (this computer has not advanced it yet, e.g. it
// was asleep). Any other occ means the item was already moved on here
// (advance, edit, snooze to a new due) and the reply is stale; completing a
// later occurrence for it would be wrong. A missing or closed item, or a
// stale occ, returns false and no error, and changes nothing.
func (c *Core) DoneOccurrence(id string, occ time.Time) (applied bool, err error) {
	_, err = c.mutate(id, func(it *model.Item, now time.Time) error {
		if it.Kind == model.KindNote {
			return ErrNotATask
		}
		if it.Status != model.StatusOpen || !c.liveOccurrence(*it, occ, now) {
			return errUnchanged
		}
		applied = true
		return c.doneThrough(it, now, occ)
	})
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return applied, nil
}

// liveOccurrence reports whether occ (whole seconds) may still be completed
// on it; see DoneOccurrence.
func (c *Core) liveOccurrence(it model.Item, occ, now time.Time) bool {
	if it.DueAt == nil {
		return true
	}
	due := it.DueAt.Unix()
	switch {
	case occ.Unix() == due:
		return true
	case it.RRule == "" || occ.Unix() < due || occ.After(now):
		return false
	}
	next, err := recur.Next(it.RRule, *it.DueAt, occ.Add(-time.Second), c.itemLoc(it))
	return err == nil && next.Unix() == occ.Unix()
}

// AdvanceRecurring keeps recurring reminders reminding when they are not
// marked done (ruling R15). Every open recurring item whose next occurrence
// after DueAt is at or before now moves to its latest occurrence at or before
// now; missed occurrences in between collapse into it and any snooze is
// cleared. The scheduler calls it before each plan, so the new occurrence's
// at-time alert fires through the normal catch-up path. Its leads are in the
// past of the bumped UpdatedAt (ruling R6); the scheduler fired them before
// the move by planning each recurring item's next occurrence. It returns the
// IDs of the items that moved and wake, the earliest next occurrence still to
// come (zero if none), when it must run again. Listeners are notified only if
// an item moved. An item whose rule can't be evaluated is logged and left
// alone.
func (c *Core) AdvanceRecurring(now time.Time) (moved []string, wake time.Time, err error) {
	c.opMu.Lock()
	moved, wake, err = c.advanceRecurringLocked(now)
	c.opMu.Unlock()
	if len(moved) > 0 {
		c.changed()
	}
	return moved, wake, err
}

func (c *Core) advanceRecurringLocked(now time.Time) ([]string, time.Time, error) {
	items, err := c.st.ListOpen()
	if err != nil {
		return nil, time.Time{}, err
	}
	var moved []string
	var wake time.Time
	for _, it := range items {
		if it.Status != model.StatusOpen || it.RRule == "" || it.DueAt == nil {
			continue
		}
		latest, next, err := recur.CatchUp(it.RRule, *it.DueAt, now, c.itemLoc(it))
		if err != nil {
			log.Printf("recurring %s: %v", it.ID, err)
			continue
		}
		if !latest.IsZero() {
			it.DueAt, it.SnoozeUntil = &latest, nil
			if err := c.save(&it, now); err != nil {
				return moved, wake, fmt.Errorf("item %s: %w", it.ID, err)
			}
			moved = append(moved, it.ID)
		}
		if !next.IsZero() && (wake.IsZero() || next.Before(wake)) {
			wake = next
		}
	}
	return moved, wake, nil
}

// Reopen marks a done item open again.
func (c *Core) Reopen(id string) error {
	_, err := c.mutate(id, func(it *model.Item, _ time.Time) error {
		if it.Kind == model.KindNote {
			return ErrNotATask
		}
		it.Status, it.DoneAt, it.SnoozeUntil = model.StatusOpen, nil, nil
		it.ReplyOutcome = ""
		return nil
	})
	return err
}

// StopRepeating clears the recurrence; the item keeps its current due time.
// An open item also drops the DoneAt it kept from being marked done while
// recurring.
func (c *Core) StopRepeating(id string) error {
	_, err := c.mutate(id, func(it *model.Item, _ time.Time) error {
		if it.Kind == model.KindNote {
			return ErrNotATask
		}
		it.RRule = ""
		clearStaleDone(it)
		return nil
	})
	return err
}

// clearStaleDone drops DoneAt from an open item with no rule. Done keeps
// DoneAt on a recurring item that stays open; once it stops recurring that
// DoneAt is stale, and Undelete would read it as "was done".
func clearStaleDone(it *model.Item) {
	if it.Status == model.StatusOpen && it.RRule == "" {
		it.DoneAt = nil
	}
}

// Snooze postpones a reminder, or an open reply with or without a due time
// (a nudge card's Snooze): "10m", "1h" or "tomorrow" (tomorrow at the
// default time, in the item's zone).
func (c *Core) Snooze(id, preset string) error {
	s, err := c.settings()
	if err != nil {
		return err
	}
	_, err = c.mutate(id, func(it *model.Item, now time.Time) error {
		if it.Kind == model.KindNote {
			return ErrNotATask
		}
		if it.Kind != model.KindReminder && !openReply(*it) {
			return errors.New("only reminders and open replies can be snoozed")
		}
		var until time.Time
		switch strings.TrimSpace(preset) {
		case "10m":
			until = now.Add(10 * time.Minute)
		case "1h":
			until = now.Add(time.Hour)
		case "tomorrow":
			cfg := s.ParserConfig(c.loc)
			l := c.itemLoc(*it)
			t := now.In(l).AddDate(0, 0, 1)
			until = time.Date(t.Year(), t.Month(), t.Day(), cfg.DefaultTime.Hour, cfg.DefaultTime.Minute, 0, 0, l)
		default:
			return fmt.Errorf("unknown snooze preset %q", preset)
		}
		until = until.UTC()
		it.SnoozeUntil = &until
		return nil
	})
	return err
}

// openReply reports whether it is a reply still owed: open, no outcome yet.
func openReply(it model.Item) bool {
	return it.Reply && it.Status == model.StatusOpen && it.ReplyOutcome == ""
}

// SnoozeRepliesUntil snoozes every open reply until t (the end-of-day
// sweep's Tomorrow), whatever its kind, in one write, and returns the IDs it
// snoozed. Listeners are notified once if any reply was saved (even when a
// later save fails), and not at all if there is no open reply.
func (c *Core) SnoozeRepliesUntil(t time.Time) ([]string, error) {
	until := t.UTC()
	var ids []string
	err := func() error {
		c.opMu.Lock()
		defer c.opMu.Unlock()
		items, err := c.st.ListOpen()
		if err != nil {
			return err
		}
		now := c.now().UTC()
		for _, it := range items {
			if !openReply(it) {
				continue
			}
			u := until
			it.SnoozeUntil = &u
			if err := c.save(&it, now); err != nil {
				return fmt.Errorf("item %s: %w", it.ID, err)
			}
			ids = append(ids, it.ID)
		}
		return nil
	}()
	if len(ids) > 0 {
		c.changed()
	}
	return ids, err
}

// Delete tombstones an item (status=deleted); the row is kept.
func (c *Core) Delete(id string) error {
	_, err := c.mutate(id, func(it *model.Item, _ time.Time) error {
		it.Status = model.StatusDeleted
		return nil
	})
	return err
}

// Undelete undoes Delete, restoring the status the item had: done for a
// completed one-off item (DoneAt set, no recurrence), open otherwise. DoneAt
// and SnoozeUntil are kept as they were, unlike Reopen. An item that is not
// deleted is left as it is: not saved, and listeners are not notified.
func (c *Core) Undelete(id string) error {
	_, err := c.mutate(id, func(it *model.Item, _ time.Time) error {
		if it.Status != model.StatusDeleted {
			return errUnchanged
		}
		it.Status = model.StatusOpen
		// A closed reply (dropped, or replied) was done even with a rule.
		if it.DoneAt != nil && (it.RRule == "" || it.ReplyOutcome != "") {
			it.Status = model.StatusDone
		}
		return nil
	})
	return err
}

// View builds the main-window data.
func (c *Core) View() (View, error) {
	open, err := c.st.ListOpen()
	if err != nil {
		return View{}, err
	}
	done, err := c.st.ListDone(doneLimit)
	if err != nil {
		return View{}, err
	}
	pending, err := c.st.PendingItemIDs()
	if err != nil {
		return View{}, err
	}
	v := buildView(open, done, c.now())
	v.Pending = pending
	if v.Pending == nil {
		v.Pending = []string{}
	}
	return v, nil
}

// Now returns the current time by the core's clock.
func (c *Core) Now() time.Time { return c.now() }

// OpenItems returns every open item, oldest first (My day).
func (c *Core) OpenItems() ([]model.Item, error) { return c.st.ListOpen() }

// Loc is the user's local zone.
func (c *Core) Loc() *time.Location { return c.loc }

// Item returns the stored item with the given ID.
func (c *Core) Item(id string) (model.Item, error) { return c.st.Get(id) }

// Settings returns the saved settings (defaults if none saved).
func (c *Core) Settings() (settings.Settings, error) {
	return c.st.LoadSettings(runtime.GOOS)
}

// SettingsChangedElsewhere is SaveSettings' note when it kept the stored
// shared settings over a stale draft's.
const SettingsChangedElsewhere = "Saved. The reminder and reply settings were changed on another computer while this window was open, so those changes were kept."

// SaveSettings validates and saves the settings. The shared-settings stamp
// in s is the one the caller loaded, used as an optimistic check: when the
// stored shared settings are newer (another computer's change landed since)
// and differ from s's, the stored ones are kept, only the local-only fields
// are saved, and the returned note says so. Otherwise the note is "".
func (c *Core) SaveSettings(s settings.Settings) (note string, err error) {
	s.PushServer = strings.TrimRight(strings.TrimSpace(s.PushServer), "/")
	s.PushTopic = strings.TrimSpace(s.PushTopic)
	if s.PushEnabled && s.PushTopic == "" {
		s.PushTopic = settings.NewPushTopic()
	}
	err = c.write(func() error {
		// The stamp is the store's, not the caller's.
		old, err := c.st.LoadSettings(runtime.GOOS)
		if err != nil {
			return err
		}
		// The client email block belongs to SaveMailSettings: a draft's
		// copy is never saved, so the form can't revert a change made in
		// the email section while it was open.
		s.Mail = old.Mail
		s.Calendar = old.Calendar // likewise CalendarService's
		if err := s.Validate(); err != nil {
			return err
		}
		// A stamp moved on only by the email section's own saves is not
		// another computer's change.
		stale := model.Newer(old.SharedUpdatedAt, old.SharedUpdatedBy, s.SharedUpdatedAt, s.SharedUpdatedBy) &&
			!c.ownMailChange(old.SharedUpdatedAt, old.SharedUpdatedBy, s.SharedUpdatedAt, s.SharedUpdatedBy)
		s.SharedUpdatedAt, s.SharedUpdatedBy = old.SharedUpdatedAt, old.SharedUpdatedBy
		if s.Shared().Equal(old.Shared()) {
			return c.st.SaveSettings(s)
		}
		if stale {
			// Re-stamping the draft's old shared values would revert the
			// other computer's change everywhere.
			note = SettingsChangedElsewhere
			return c.st.SaveSettings(s.WithShared(old.Shared()))
		}
		s.SharedUpdatedAt, s.SharedUpdatedBy = nextStamp(c.now(), old.SharedUpdatedAt), c.st.DeviceID()
		return c.st.SaveSettingsShared(s)
	})
	if err != nil {
		return "", err
	}
	return note, nil
}
