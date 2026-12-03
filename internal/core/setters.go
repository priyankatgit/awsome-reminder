package core

import (
	"errors"
	"regexp"
	"strings"
	"time"

	"awesome-reminder/internal/model"
)

// Errors returned by the detail setters.
var (
	ErrNoDue       = errors.New("Set a due time first")
	ErrBadPriority = errors.New("unknown priority")
	ErrBadRepeat   = errors.New("unknown repeat")
	ErrBadTag      = errors.New("tags start with a letter and use a-z, 0-9, - or _")
	ErrNotReply    = errors.New("Not a reply")
	ErrReplyClosed = errors.New("This reply is no longer open")
	ErrDeleted     = errors.New("This item was deleted")
)

var tagRe = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

var weekdayCodes = [...]string{"SU", "MO", "TU", "WE", "TH", "FR", "SA"}

// SetText replaces the item's text. It is trimmed and not parsed, so tags and
// the due time stay as they are.
func (c *Core) SetText(id, text string) (model.Item, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return model.Item{}, ErrEmpty
	}
	return c.mutate(id, func(it *model.Item, _ time.Time) error {
		it.Text = text
		return nil
	})
}

// SetOwedTo sets who the reply is owed to. The value is trimmed; an empty one
// is allowed and leaves the item a reply, listed under no person. The item
// must be a reply that is not deleted (another device may have deleted it
// while the panel was open); a closed reply can still be renamed.
func (c *Core) SetOwedTo(id, person string) (model.Item, error) {
	person = strings.TrimSpace(person)
	return c.mutate(id, func(it *model.Item, _ time.Time) error {
		switch {
		case !it.Reply:
			return ErrNotReply
		case it.Status == model.StatusDeleted:
			return ErrDeleted
		}
		it.OwedTo = person
		return nil
	})
}

// DropReply closes a reply without answering it: done, with the outcome
// "dropped". The rule is kept, so Reopen brings a recurring reply back
// recurring. Only
// an open reply can be dropped: one another device deleted or closed is left
// as it is (ErrReplyClosed), so it is not brought back as done. A reply
// awaited from a client (an awaiting item's "No reply needed") is dropped
// the same way.
func (c *Core) DropReply(id string) (model.Item, error) {
	return c.mutate(id, func(it *model.Item, now time.Time) error {
		awaiting := it.MailKind == model.MailKindAwaiting
		if !it.Reply && !awaiting {
			return ErrNotReply
		}
		if (awaiting && !openAwaiting(*it)) || (!awaiting && !openReply(*it)) {
			return ErrReplyClosed
		}
		done := now
		it.Status, it.DoneAt, it.SnoozeUntil = model.StatusDone, &done, nil
		it.ReplyOutcome = model.ReplyDropped
		return nil
	})
}

// SetPriority sets the priority: "", "low", "medium" or "high".
func (c *Core) SetPriority(id, p string) (model.Item, error) {
	if !model.ValidPriority(p) {
		return model.Item{}, ErrBadPriority
	}
	return c.mutate(id, func(it *model.Item, _ time.Time) error {
		if it.Kind == model.KindNote {
			return ErrNotATask
		}
		it.Priority = p
		return nil
	})
}

// SetDue sets the due time and clears any snooze. A recurring item keeps its
// rule, with the new due time as the series anchor; a single-day weekly rule
// re-anchors to the weekday of the new due time. nil makes the item a
// to-do and clears its recurrence (and, like StopRepeating, the DoneAt an
// open item kept from being marked done while recurring).
func (c *Core) SetDue(id string, due *time.Time) (model.Item, error) {
	var d *time.Time
	if due != nil {
		u := due.UTC()
		d = &u
	}
	return c.mutate(id, func(it *model.Item, _ time.Time) error {
		if it.Kind == model.KindNote {
			return ErrNotATask
		}
		it.DueAt, it.SnoozeUntil, it.Kind = d, nil, kindFor(d)
		switch {
		case d == nil:
			it.RRule = ""
			clearStaleDone(it)
		case isSingleDayWeekly(it.RRule):
			it.RRule = c.weeklyRule(*it)
		}
		return nil
	})
}

// isSingleDayWeekly reports whether rule is exactly FREQ=WEEKLY;BYDAY=<one
// day>, the form SetRepeat("weekly") writes.
func isSingleDayWeekly(rule string) bool {
	code, ok := strings.CutPrefix(rule, "FREQ=WEEKLY;BYDAY=")
	if !ok {
		return false
	}
	for _, w := range weekdayCodes {
		if code == w {
			return true
		}
	}
	return false
}

// weeklyRule is the weekly rule on the weekday of the item's due time in the
// item's zone. The item must have a due time.
func (c *Core) weeklyRule(it model.Item) string {
	return "FREQ=WEEKLY;BYDAY=" + weekdayCodes[it.DueAt.In(c.itemLoc(it)).Weekday()]
}

// SetRepeat sets the recurrence: "none", "daily", "weekdays" or "weekly"
// (on the weekday of the due time in the item's zone). Anything but "none"
// needs a due time. "none" is StopRepeating: an open item also drops the
// DoneAt it kept from being marked done while recurring.
func (c *Core) SetRepeat(id, repeat string) (model.Item, error) {
	switch repeat {
	case "none", "daily", "weekdays", "weekly":
	default:
		return model.Item{}, ErrBadRepeat
	}
	return c.mutate(id, func(it *model.Item, _ time.Time) error {
		if it.Kind == model.KindNote {
			return ErrNotATask
		}
		if repeat == "none" {
			it.RRule = ""
			clearStaleDone(it)
			return nil
		}
		if it.DueAt == nil {
			return ErrNoDue
		}
		switch repeat {
		case "daily":
			it.RRule = "FREQ=DAILY"
		case "weekdays":
			it.RRule = "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR"
		case "weekly":
			it.RRule = c.weeklyRule(*it)
		}
		return nil
	})
}

// SetTags replaces the tags: '#' stripped, lowercased, deduplicated and
// validated. An empty list becomes ["inbox"].
func (c *Core) SetTags(id string, tags []string) (model.Item, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, t := range tags {
		t = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(t), "#")))
		if t == "" || seen[t] {
			continue
		}
		if !tagRe.MatchString(t) {
			return model.Item{}, ErrBadTag
		}
		seen[t] = true
		out = append(out, t)
	}
	out = withInbox(out)
	return c.mutate(id, func(it *model.Item, _ time.Time) error {
		it.Tags = out
		return nil
	})
}

// PendingCount is the number of open items, not counting replies awaited
// from clients (those never show in the tray badge).
func (c *Core) PendingCount() (int, error) {
	open, err := c.st.ListOpen()
	n := 0
	for _, it := range open {
		if it.MailKind != model.MailKindAwaiting {
			n++
		}
	}
	return n, err
}

// MoveInTag is a drag in the list: the item leaves the section of fromTag
// for that of toTag (the tag replaced in place, so its other tags stay) and
// order, the target section's item IDs top to bottom after the drop, sets
// each listed item's SortKey to its place. Only changed keys are written, so
// a drop that changes nothing syncs nothing. IDs no longer stored are
// skipped.
func (c *Core) MoveInTag(id, fromTag, toTag string, order []string) error {
	norm := func(t string) string { return strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(t), "#"))) }
	fromTag, toTag = norm(fromTag), norm(toTag)
	if !tagRe.MatchString(toTag) {
		return ErrBadTag
	}
	if fromTag != toTag {
		if _, err := c.mutate(id, func(it *model.Item, _ time.Time) error {
			if it.Status == model.StatusDeleted {
				return ErrDeleted
			}
			out := []string{}
			placed := false
			for _, t := range it.Tags {
				switch {
				case t == fromTag && !placed, t == toTag && !placed:
					out, placed = append(out, toTag), true
				case t == fromTag, t == toTag:
				default:
					out = append(out, t)
				}
			}
			if !placed {
				out = append(out, toTag)
			}
			it.Tags = withInbox(out)
			return nil
		}); err != nil {
			return err
		}
	}
	for i, oid := range order {
		key := i + 1
		cur, err := c.st.Get(oid)
		if err != nil || cur.SortKey == key {
			continue
		}
		if _, err := c.mutate(oid, func(it *model.Item, _ time.Time) error {
			it.SortKey = key
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}
