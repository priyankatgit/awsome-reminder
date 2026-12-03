package core

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"awesome-reminder/internal/mailwatch"
	"awesome-reminder/internal/model"
	"awesome-reminder/internal/reply"
	"awesome-reminder/internal/scheduler"
)

// ErrNotAwaiting is returned by ChaseTomorrow for an item that is not a
// reply awaited from a client.
var ErrNotAwaiting = errors.New("Not a reply you are waiting for")

// awaitingText is "Waiting on <First name>: <what>", one line, the first
// name as meeting prep reads it: from the display name ("Roe, David" gives
// David), else from the address ("sam.lee@…" gives Sam).
func awaitingText(name, addr, what string) string {
	what = strings.Join(strings.Fields(strings.ReplaceAll(what, `"`, "”")), " ")
	if what == "" {
		what = "reply"
	}
	return "Waiting on " + strings.ReplaceAll(firstName(name, addr), `"`, "”") + ": " + what
}

// CreateAwaiting stores a reply awaited from a client, asked in a sent
// email: a reminder due at the chase time, unless an item for it exists in
// any status (created is false then: a closed one is never recreated), or
// an open awaiting item already waits in its conversation (a follow-up ask:
// the poll restarts that one's clock instead).
// CreatedAt is the sent time. There is no creation card, and alerts already
// due by now are marked as fired so they never replay.
func (c *Core) CreateAwaiting(a mailwatch.AwaitingCapture) (model.Item, bool, error) {
	if a.Mail.Key() == "" {
		return model.Item{}, false, errors.New("awaiting: no key")
	}
	if a.Due.IsZero() {
		return model.Item{}, false, errors.New("awaiting: no chase time")
	}
	key := a.Key()
	var it model.Item
	created := false
	err := c.write(func() error {
		known, err := c.KnownMail(key)
		if err != nil || known {
			if err == nil {
				err = errUnchanged
			}
			return err
		}
		if conv := a.Mail.ConversationID; conv != "" {
			open, err := c.st.ListOpenMail()
			if err != nil {
				return err
			}
			if slices.ContainsFunc(open, func(o model.Item) bool { return openAwaiting(o) && o.MailConversation == conv }) {
				return errUnchanged
			}
		}
		now := c.now().UTC()
		sent := time.UnixMilli(a.Mail.SentOn.UnixMilli()).UTC()
		if a.Mail.SentOn.IsZero() || sent.After(now) {
			sent = now
		}
		due := time.UnixMilli(a.Due.UnixMilli()).UTC()
		addr := strings.ToLower(strings.TrimSpace(a.To.Addr))
		name := senderName(a.To.Name, addr)
		tags := []string{inboxTag}
		if a.Tag != "" {
			tags = []string{a.Tag}
		}
		desc := reply.QuoteMarkdown(cutRunes(strings.TrimSpace(a.Sentence), 500)) +
			fmt.Sprintf("\n\nYou asked %s this on %s.", addr, sent.In(c.loc).Format("Mon 2 Jan 15:04"))
		to := []string{}
		for _, t := range a.ToAddrs {
			if t = strings.ToLower(strings.TrimSpace(t)); t != "" && !slices.Contains(to, t) {
				to = append(to, t)
			}
		}
		it = model.Item{
			ID: MailItemID(key), Kind: model.KindReminder, Text: awaitingText(a.To.Name, addr, a.What), Tags: tags,
			DueAt: &due, TZ: c.loc.String(), Status: model.StatusOpen, CreatedAt: sent, Description: desc,
			OwedTo: name, Source: MailSource,
			MailKey: key, MailEntryID: a.Mail.EntryID, MailConversation: a.Mail.ConversationID, MailFrom: addr,
			MailFoundBy: c.st.DeviceID(), MailKind: model.MailKindAwaiting, MailTo: to,
		}
		st, err := c.settings()
		if err != nil {
			return err
		}
		never := func(string) bool { return false }
		_, covered, _ := scheduler.Plan([]model.Item{it}, SchedulerRules(st, c.loc), now, never)
		for _, k := range covered {
			if strings.HasPrefix(k, it.ID+"|") {
				if err := c.st.MarkNotified(k, now); err != nil {
					return err
				}
			}
		}
		if err := c.save(&it, now); err != nil {
			return err
		}
		created = true
		return nil
	})
	if err != nil {
		return model.Item{}, false, err
	}
	return it, created, nil
}

// RestartAwaiting restarts the chase clock of an open awaiting item when
// the user wrote again in its conversation at wrote: DueAt becomes due and
// MailWroteSince wrote, and any snooze goes. Only a write after both the ask
// itself (CreatedAt, to the second) and the last restart counts; anything
// else, or an item that is closed, missing or not awaiting, is left alone
// with no error.
func (c *Core) RestartAwaiting(id string, wrote, due time.Time) error {
	wrote = time.UnixMilli(wrote.UnixMilli()).UTC()
	due = time.UnixMilli(due.UnixMilli()).UTC()
	_, err := c.mutate(id, func(it *model.Item, _ time.Time) error {
		if !openAwaiting(*it) {
			return errUnchanged
		}
		floor := it.CreatedAt.Add(time.Second)
		if it.MailWroteSince != nil && it.MailWroteSince.After(floor) {
			floor = *it.MailWroteSince
		}
		if !wrote.After(floor) {
			return errUnchanged
		}
		it.DueAt, it.MailWroteSince, it.SnoozeUntil = &due, &wrote, nil
		return nil
	})
	if errors.Is(err, errUnchanged) {
		return nil
	}
	return err
}

// ChaseTomorrow moves an open awaiting item's chase time to tomorrow at the
// default time, or to the first working day after today when tomorrow is
// not one, and clears any snooze.
func (c *Core) ChaseTomorrow(id string) (model.Item, error) {
	s, err := c.settings()
	if err != nil {
		return model.Item{}, err
	}
	return c.mutate(id, func(it *model.Item, now time.Time) error {
		switch {
		case it.MailKind != model.MailKindAwaiting:
			return ErrNotAwaiting
		case !openAwaiting(*it):
			return ErrReplyClosed
		}
		at := SchedulerRules(s, c.loc).NextWorkDay(now, s.DefaultTime)
		if at.IsZero() { // no working days: plain tomorrow
			cfg := s.ParserConfig(c.loc)
			t := now.In(c.loc).AddDate(0, 0, 1)
			at = time.Date(t.Year(), t.Month(), t.Day(), cfg.DefaultTime.Hour, cfg.DefaultTime.Minute, 0, 0, c.loc)
		}
		at = at.UTC()
		it.DueAt, it.SnoozeUntil = &at, nil
		return nil
	})
}

// groupAwaiting groups open awaiting items by person (OwedTo,
// case-insensitive, trimmed), like groupReplies. Items run by chase time
// (DueAt) within a group, groups by their earliest chase time, and the group
// with no person last. A group shows the person as its earliest item
// spelled it.
func groupAwaiting(items []model.Item) []PersonGroup {
	out := []PersonGroup{}
	if len(items) == 0 {
		return out
	}
	sorted := append([]model.Item(nil), items...)
	sort.SliceStable(sorted, func(i, j int) bool {
		a, b := sorted[i].DueAt, sorted[j].DueAt
		switch {
		case a == nil || b == nil:
			return a != nil && b == nil
		default:
			return a.Before(*b)
		}
	})
	idx := map[string]int{}
	for _, it := range sorted {
		person := strings.TrimSpace(it.OwedTo)
		key := strings.ToLower(person)
		i, ok := idx[key]
		if !ok {
			i = len(out)
			idx[key] = i
			out = append(out, PersonGroup{Person: person})
		}
		out[i].Items = append(out[i].Items, it)
	}
	sort.SliceStable(out, func(i, j int) bool { return (out[i].Person == "") != (out[j].Person == "") && out[j].Person == "" })
	return out
}

// GroupAwaiting is groupAwaiting for other packages (My day's Waiting on
// them).
func GroupAwaiting(items []model.Item) []PersonGroup { return groupAwaiting(items) }
