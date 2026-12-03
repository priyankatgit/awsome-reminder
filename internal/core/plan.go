package core

import (
	"errors"
	"fmt"
	"log"
	"sort"
	"time"

	"awesome-reminder/internal/model"
	"awesome-reminder/internal/recur"
	"awesome-reminder/internal/scheduler"
	"awesome-reminder/internal/store"
)

// ErrNotPlannable is PlanAt's refusal of a reply, a promise or a "waiting on
// them" item: they have their own follow-up and never take a slot.
var ErrNotPlannable = errors.New("Replies can't be planned")

// ErrLaterDeadline is PlanAt's refusal of a task due later on another day:
// planning it today would move its deadline, so it is kept.
var ErrLaterDeadline = errors.New("Due later — kept")

// ErrNoWorkDays is MoveToTomorrow's error when no working day is set.
var ErrNoWorkDays = errors.New("No working days are set")

// wrapLeftCap is how many leftover tasks the wrap lists by name.
const wrapLeftCap = 5

// Times are an item's times before a change, for its Undo (RestoreTimes).
type Times struct {
	ID          string     `json:"id"`
	DueAt       *time.Time `json:"dueAt"`
	SnoozeUntil *time.Time `json:"snoozeUntil"`
}

// WrapLine is one leftover task on the end-of-day wrap.
type WrapLine struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// Wrap is the end-of-day wrap card's content.
type Wrap struct {
	Done     int        `json:"done"`     // items completed today, notes excluded
	Left     []WrapLine `json:"left"`     // leftover tasks, oldest effective time first, at most 5
	LeftMore int        `json:"leftMore"` // leftover tasks beyond Left
	People   []string   `json:"people"`   // who open replies are owed to
	Tomorrow string     `json:"tomorrow"` // filled by the app (meetings or NextDue)
	NextDay  time.Time  `json:"nextDay"`  // midnight (local) of the next working day; zero if none
	NextDue  int        `json:"nextDue"`  // open plannable tasks due on NextDay
	LeftIDs  []string   `json:"leftIds"`  // every leftover task's ID, in Left's order; never nil
}

// plannable is myday.Plannable (core cannot import myday): an open task that
// may take a slot of the day. Notes, replies and mail items (promises,
// "waiting on them") never do. Keep the two in step.
func plannable(it model.Item) bool {
	return it.Status == model.StatusOpen && it.Kind != model.KindNote && !it.Reply && it.MailKind == ""
}

// timesOf copies its times.
func timesOf(it model.Item) Times {
	return Times{ID: it.ID, DueAt: copyTime(it.DueAt), SnoozeUntil: copyTime(it.SnoozeUntil)}
}

func copyTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func sameDay(a, b time.Time, loc *time.Location) bool {
	ay, am, ad := a.In(loc).Date()
	by, bm, bd := b.In(loc).Date()
	return ay == by && am == bm && ad == bd
}

// midnight is the start of t's day in loc.
func midnight(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, loc)
}

// PlanAt places a task at at (a slot of today's free time) and returns its
// times before, for Undo. Only DueAt, SnoozeUntil and Kind change, never the
// rule:
//   - no due time: it becomes a reminder due at at;
//   - a one-off due at or before at: DueAt moves to at and any snooze ends;
//   - due later today, or a recurring item due at or before at: it is
//     snoozed until at, so it comes back then and its deadline (or the
//     series' clock) is kept;
//   - due later on another day: ErrLaterDeadline, nothing changes.
//
// Notes and closed items give ErrNotATask; replies and mail items (any
// MailKind) give ErrNotPlannable.
func (c *Core) PlanAt(id string, at time.Time) (Times, error) {
	at = at.UTC()
	var before Times
	_, err := c.mutate(id, func(it *model.Item, now time.Time) error {
		if it.Kind == model.KindNote || it.Status != model.StatusOpen {
			return ErrNotATask
		}
		if !plannable(*it) {
			return ErrNotPlannable
		}
		before = timesOf(*it)
		a := at
		switch {
		case it.DueAt == nil:
			it.DueAt, it.SnoozeUntil = &a, nil
		case it.DueAt.After(at):
			if !sameDay(*it.DueAt, now, c.loc) {
				return ErrLaterDeadline
			}
			it.SnoozeUntil = &a
		case it.RRule != "":
			it.SnoozeUntil = &a
		default:
			it.DueAt, it.SnoozeUntil = &a, nil
		}
		it.Kind = kindFor(it.DueAt)
		return nil
	})
	if err != nil {
		return Times{}, err
	}
	return before, nil
}

// RestoreTimes puts back each item's DueAt and SnoozeUntil exactly as given
// (the Undo of PlanAt and MoveToTomorrow), with Kind following DueAt, in one
// write. Missing items and notes are skipped, as are items already holding
// those times. Listeners are notified once if any item was saved (even when
// a later save fails).
func (c *Core) RestoreTimes(ts []Times) error {
	saved := 0
	err := func() error {
		c.opMu.Lock()
		defer c.opMu.Unlock()
		now := c.now().UTC()
		for _, t := range ts {
			it, err := c.st.Get(t.ID)
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				return fmt.Errorf("item %s: %w", t.ID, err)
			}
			if it.Kind == model.KindNote {
				continue
			}
			due, snooze := copyTime(t.DueAt), copyTime(t.SnoozeUntil)
			if equalTime(it.DueAt, due) && equalTime(it.SnoozeUntil, snooze) && it.Kind == kindFor(due) {
				continue
			}
			it.DueAt, it.SnoozeUntil, it.Kind = due, snooze, kindFor(due)
			if err := c.save(&it, now); err != nil {
				return fmt.Errorf("item %s: %w", it.ID, err)
			}
			saved++
		}
		return nil
	}()
	if saved > 0 {
		c.changed()
	}
	return err
}

func equalTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

// MoveToTomorrow moves the wrap's leftover tasks to the next working day and
// returns the times before of the items it moved, for Undo (RestoreTimes). A
// task keeps its clock time (in its zone); an undated one gets the default
// time. A recurring one instead skips to its next occurrence after today: it
// is not marked done and its rule is untouched. Snoozes are cleared. IDs that
// are missing or no longer leftovers (closed, notes, replies, mail items, or
// due after today) are skipped. One write; listeners are notified once if
// any item moved (even when a later save fails).
func (c *Core) MoveToTomorrow(ids []string) ([]Times, error) {
	s, err := c.settings()
	if err != nil {
		return nil, err
	}
	moved := []Times{}
	err = func() error {
		c.opMu.Lock()
		defer c.opMu.Unlock()
		now := c.now().UTC()
		day := SchedulerRules(s, c.loc).NextWorkDay(now, s.DefaultTime)
		if day.IsZero() {
			return ErrNoWorkDays
		}
		endOfToday := midnight(now, c.loc).AddDate(0, 0, 1)
		for _, id := range ids {
			it, err := c.st.Get(id)
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				return fmt.Errorf("item %s: %w", id, err)
			}
			if !plannable(it) || (it.DueAt != nil && !Leftover(it, now, endOfToday)) {
				continue
			}
			before := timesOf(it)
			var to time.Time
			switch {
			case it.DueAt == nil:
				to = day
			case it.RRule != "":
				// The first occurrence from tomorrow's midnight on.
				next, err := recur.Next(it.RRule, *it.DueAt, endOfToday.Add(-time.Nanosecond), c.itemLoc(it))
				if err != nil { // an ended or broken rule: left alone, like AdvanceRecurring
					log.Printf("move to tomorrow %s: %v", it.ID, err)
					continue
				}
				to = next
			default:
				l := c.itemLoc(it)
				clock := it.DueAt.In(l)
				y, m, d := day.In(c.loc).Date()
				to = time.Date(y, m, d, clock.Hour(), clock.Minute(), clock.Second(), 0, l)
			}
			to = to.UTC()
			it.DueAt, it.SnoozeUntil, it.Kind = &to, nil, model.KindReminder
			if err := c.save(&it, now); err != nil {
				return fmt.Errorf("item %s: %w", it.ID, err)
			}
			moved = append(moved, before)
		}
		return nil
	}()
	if len(moved) > 0 {
		c.changed()
	}
	return moved, err
}

// Leftover reports whether it is left over at the end of the day: an open
// plannable task due before endOfToday (older overdue ones included) whose
// effective time is too. A task due on a later day is never a leftover, even
// when snoozed to today: moving it to tomorrow would pull its deadline
// earlier.
func Leftover(it model.Item, now, endOfToday time.Time) bool {
	return plannable(it) && it.DueAt != nil && it.DueAt.Before(endOfToday) &&
		effectiveTime(it, now).Before(endOfToday)
}

// DoneSince returns the items completed at or after t: done items with
// DoneAt >= t, and open recurring items marked done since (they advanced and
// stayed open). Notes, items closed by mail ("waiting on them" that came) and
// dropped replies are left out; promises and replied replies count.
func (c *Core) DoneSince(t time.Time) ([]model.Item, error) {
	out := []model.Item{}
	since := func(it model.Item) bool {
		return it.Kind != model.KindNote && it.MailKind != "awaiting" &&
			it.ReplyOutcome != model.ReplyDropped && it.DoneAt != nil && !it.DoneAt.Before(t)
	}
	done, err := c.st.ListDoneSince(t)
	if err != nil {
		return nil, err
	}
	// Newest DoneAt first (a missing one last): stop at the first before t.
	for _, it := range done {
		if it.DoneAt == nil || it.DoneAt.Before(t) {
			break
		}
		if since(it) {
			out = append(out, it)
		}
	}
	open, err := c.st.ListOpen()
	if err != nil {
		return nil, err
	}
	for _, it := range open {
		if it.RRule != "" && since(it) {
			out = append(out, it)
		}
	}
	return out, nil
}

// WrapUp builds the end-of-day wrap at now: what was done today, the
// leftover tasks (see Leftover), who is waiting on a reply, and the next
// working day with the number of tasks due then. Tomorrow is left for the
// app, which reads the meetings.
func (c *Core) WrapUp(now time.Time) (Wrap, error) {
	s, err := c.settings()
	if err != nil {
		return Wrap{}, err
	}
	today := midnight(now, c.loc)
	endOfToday := today.AddDate(0, 0, 1)
	done, err := c.DoneSince(today)
	if err != nil {
		return Wrap{}, err
	}
	open, err := c.st.ListOpen()
	if err != nil {
		return Wrap{}, err
	}
	w := Wrap{Done: len(done), Left: []WrapLine{}}

	var left, replies []model.Item
	for _, it := range open {
		if Leftover(it, now, endOfToday) {
			left = append(left, it)
		}
		if openReply(it) {
			replies = append(replies, it)
		}
	}
	// ListOpen is oldest first, so equal times stay oldest first.
	sort.SliceStable(left, func(i, j int) bool {
		return effectiveTime(left[i], now).Before(effectiveTime(left[j], now))
	})
	w.LeftIDs = []string{}
	for i, it := range left {
		w.LeftIDs = append(w.LeftIDs, it.ID)
		if i >= wrapLeftCap {
			continue
		}
		w.Left = append(w.Left, WrapLine{ID: it.ID, Text: it.Text})
	}
	if len(left) > wrapLeftCap {
		w.LeftMore = len(left) - wrapLeftCap
	}
	w.People = scheduler.People(replies)

	next := SchedulerRules(s, c.loc).NextWorkDay(now, "00:00")
	if !next.IsZero() {
		w.NextDay = next
		end := next.AddDate(0, 0, 1)
		for _, it := range open {
			if plannable(it) && it.DueAt != nil && !it.DueAt.Before(next) && it.DueAt.Before(end) {
				w.NextDue++
			}
		}
	}
	return w, nil
}
