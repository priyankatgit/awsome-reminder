package core

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"awesome-reminder/internal/mailwatch"
	"awesome-reminder/internal/model"
	"awesome-reminder/internal/reply"
	"awesome-reminder/internal/scheduler"
)

// sentSeenPrefix keys the sent emails already read for promises in the
// notification log (one read per email, ever).
const sentSeenPrefix = "sent|"

// SentSeen reports whether the sent email with this key was read for
// promises already.
func (c *Core) SentSeen(key string) (bool, error) { return c.st.WasNotified(sentSeenPrefix + key) }

// MarkSentSeen records that the sent email was read for promises.
func (c *Core) MarkSentSeen(key string, at time.Time) error {
	return c.st.MarkNotified(sentSeenPrefix+key, at)
}

// promiseText is "Promised <Name>: <what>", one line.
func promiseText(name, what string) string {
	one := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	what = one(strings.ReplaceAll(what, `"`, "”"))
	if what == "" {
		what = "get back to them"
	}
	return "Promised " + strings.ReplaceAll(one(name), `"`, "”") + ": " + what
}

// CreatePromise stores a promise the user made in a sent email, a reply owed
// with a due date, unless an item for it exists in any status (created is
// false then: a closed promise is never recreated). CreatedAt is the sent
// time; the normal lead-time alerts give the reminder in advance. A quiet
// one (the first scan) has the alerts due by now marked as fired.
func (c *Core) CreatePromise(p mailwatch.PromiseCapture, quiet bool) (model.Item, bool, error) {
	key := p.Key()
	if p.Mail.Key() == "" {
		return model.Item{}, false, errors.New("promise: no key")
	}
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
		now := c.now().UTC()
		sent := time.UnixMilli(p.Mail.SentOn.UnixMilli()).UTC()
		if p.Mail.SentOn.IsZero() || sent.After(now) {
			sent = now
		}
		due := time.UnixMilli(p.Due.UnixMilli()).UTC()
		addr := strings.ToLower(strings.TrimSpace(p.To.Addr))
		name := senderName(p.To.Name, addr)
		tags := []string{inboxTag}
		if p.Tag != "" {
			tags = []string{p.Tag}
		}
		desc := reply.QuoteMarkdown(cutRunes(strings.TrimSpace(p.Sentence), 500)) +
			fmt.Sprintf("\n\nYou wrote this to %s on %s.", addr, sent.In(c.loc).Format("Mon 2 Jan 15:04"))
		to := []string{}
		for _, a := range p.ToAddrs {
			if a = strings.ToLower(strings.TrimSpace(a)); a != "" && !slices.Contains(to, a) {
				to = append(to, a)
			}
		}
		it = model.Item{
			ID: MailItemID(key), Kind: model.KindReminder, Text: promiseText(name, p.What), Tags: tags,
			DueAt: &due, TZ: c.loc.String(), Status: model.StatusOpen, CreatedAt: sent, Description: desc,
			Reply: true, OwedTo: name, Source: MailSource,
			MailKey: key, MailEntryID: p.Mail.EntryID, MailConversation: p.Mail.ConversationID, MailFrom: addr,
			MailFoundBy: c.st.DeviceID(), MailKind: model.MailKindPromise, MailTo: to,
		}
		if quiet {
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

// SetWroteSince notes on an open promise that the user wrote to its person
// again (in another conversation) at at. A later time replaces an earlier
// one; a closed or missing promise is left alone.
func (c *Core) SetWroteSince(id string, at time.Time) error {
	at = time.UnixMilli(at.UnixMilli()).UTC()
	_, err := c.mutate(id, func(it *model.Item, _ time.Time) error {
		if !openReply(*it) || it.MailKind != model.MailKindPromise || (it.MailWroteSince != nil && !at.After(*it.MailWroteSince)) {
			return errUnchanged
		}
		it.MailWroteSince = &at
		return nil
	})
	if errors.Is(err, errUnchanged) {
		return nil
	}
	return err
}
