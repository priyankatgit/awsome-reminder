package core

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"awesome-reminder/internal/mailwatch"
	"awesome-reminder/internal/model"
	"awesome-reminder/internal/reply"
	"awesome-reminder/internal/scheduler"
	"awesome-reminder/internal/settings"
	"awesome-reminder/internal/store"
)

// MailSource is the Source of replies owed found in Outlook.
const MailSource = "Outlook"

// MailItemID is the stable item ID of an email: the first 128 bits of
// sha256("mail:"+key) in ULID form, so every computer that finds the email
// creates the same ID and sync merges them.
func MailItemID(key string) string {
	sum := sha256.Sum256([]byte("mail:" + key))
	var u ulid.ULID
	copy(u[:], sum[:16])
	return u.String()
}

// DeviceID is this installation's stable ID (who found an email).
func (c *Core) DeviceID() string { return c.st.DeviceID() }

// KnownMail reports whether any item, in any status, exists for the email
// key (by key, or by its stable ID from another computer).
func (c *Core) KnownMail(key string) (bool, error) {
	if _, err := c.st.FindByMailKey(key); err == nil {
		return true, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return false, err
	}
	if _, err := c.st.Get(MailItemID(key)); err == nil {
		return true, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return false, err
	}
	return false, nil
}

// OpenMail lists the items from Outlook that are still open: the replies
// owed (MailKind "" or promise) and the replies awaited (MailKind
// awaiting). Callers that only want replies owed check it.Reply.
func (c *Core) OpenMail() ([]model.Item, error) {
	items, err := c.st.ListOpenMail()
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(items, func(it model.Item) bool { return !openReply(it) && !openAwaiting(it) }), nil
}

// openAwaiting reports whether it is a reply awaited from a client that is
// still open: no outcome yet.
func openAwaiting(it model.Item) bool {
	return it.MailKind == model.MailKindAwaiting && it.Status == model.StatusOpen && it.ReplyOutcome == ""
}

// mailText is "Reply to <Name>: <Subject>", one line, with " turned into ”
// so the text never reads as a quoted parser phrase.
func mailText(name, subject string) string {
	one := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	name, subject = one(name), one(strings.ReplaceAll(subject, `"`, "”"))
	if subject == "" {
		subject = "(no subject)"
	}
	return "Reply to " + strings.ReplaceAll(name, `"`, "”") + ": " + subject
}

// senderName is the display name, else the address's local part.
func senderName(name, addr string) string {
	if n := strings.TrimSpace(name); n != "" {
		return n
	}
	l, _, _ := strings.Cut(addr, "@")
	return l
}

// CreateMail stores a reply owed for an email unless an item for it already
// exists in any status (created is false then: a closed email is never
// recreated). The item is not parsed: its text is exactly
// "Reply to <Name>: <Subject>". CreatedAt is the received time, so the
// reply shows how long the client has waited. A quiet item (a backlog) has
// the alerts due by now marked as fired, so its first nudge is the next
// working morning; otherwise SnoozeUntil=now makes it nudge at once.
func (c *Core) CreateMail(m mailwatch.Capture, quiet bool) (model.Item, bool, error) {
	key := m.Header.Key()
	if key == "" {
		return model.Item{}, false, errors.New("mail: no key")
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
		recv := time.UnixMilli(m.Header.Received.UnixMilli()).UTC()
		if recv.IsZero() || m.Header.Received.IsZero() || recv.After(now) {
			recv = now
		}
		from := m.Sender()
		name := senderName(m.Header.SenderName, from)
		tags := []string{inboxTag}
		if m.Tag != "" {
			tags = []string{m.Tag}
		}
		desc := fmt.Sprintf("From %s · received %s", from, recv.In(c.loc).Format("Mon 2 Jan 15:04"))
		if p := strings.TrimSpace(m.Details.Preview); p != "" {
			desc += "\n\n" + reply.QuoteMarkdown(cutRunes(p, mailwatch.PreviewLimit))
		}
		it = model.Item{
			ID: MailItemID(key), Kind: model.KindTodo, Text: mailText(name, m.Header.Subject), Tags: tags,
			TZ: c.loc.String(), Status: model.StatusOpen, CreatedAt: recv, Description: desc,
			Reply: true, OwedTo: name, Source: MailSource,
			MailKey: key, MailEntryID: m.Header.EntryID, MailConversation: m.Header.ConversationID, MailFrom: from,
			MailByCategory: m.ByCategoryOnly, MailFoundBy: c.st.DeviceID(),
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
		} else {
			u := now
			it.SnoozeUntil = &u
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

// cutRunes cuts s to at most n characters, marking a cut with an ellipsis.
func cutRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// CloseMail closes an open reply from Outlook, owed or awaited, with the
// outcome (model.ReplyReplied or model.ReplyDropped). A reply that is
// already closed, deleted or missing is left alone and reports false.
func (c *Core) CloseMail(id, outcome string) (bool, error) {
	if outcome != model.ReplyReplied && outcome != model.ReplyDropped {
		return false, fmt.Errorf("mail: bad outcome %q", outcome)
	}
	closed := false
	_, err := c.mutate(id, func(it *model.Item, now time.Time) error {
		if (!openReply(*it) && !openAwaiting(*it)) || it.MailKey == "" {
			return errUnchanged
		}
		done := now
		it.Status, it.DoneAt, it.SnoozeUntil, it.ReplyOutcome = model.StatusDone, &done, nil, outcome
		closed = true
		return nil
	})
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return closed, err
}

// saveMailLocked applies fn to the stored mail settings, validates and
// saves them, stamping the shared settings when their shared part changed.
// Callers hold opMu. errUnchanged when nothing changed.
func (c *Core) saveMailLocked(fn func(*settings.Mail)) (settings.Mail, error) {
	old, err := c.st.LoadSettings(runtime.GOOS)
	if err != nil {
		return settings.Mail{}, err
	}
	next := old
	next.Mail = old.Mail.WithShared(old.Mail.Shared()) // a copy fn may change freely
	fn(&next.Mail)
	next.Mail = next.Mail.Normalized()
	if err := next.Mail.Validate(); err != nil {
		return settings.Mail{}, err
	}
	switch {
	case next.Mail.Shared().Equal(old.Mail.Shared()):
		if next.Mail.CategoryOn == old.Mail.CategoryOn && next.Mail.OutsideOn == old.Mail.OutsideOn && next.Mail.PromisesOn == old.Mail.PromisesOn &&
			next.Mail.ChaseOn == old.Mail.ChaseOn && next.Mail.ChaseDays == old.Mail.ChaseDays {
			return next.Mail, errUnchanged
		}
		return next.Mail, c.st.SaveSettings(next)
	default:
		next.SharedUpdatedAt, next.SharedUpdatedBy = nextStamp(c.now(), old.SharedUpdatedAt), c.st.DeviceID()
		if err := c.st.SaveSettingsShared(next); err != nil {
			return next.Mail, err
		}
		return next.Mail, c.extendMailChain(old.SharedUpdatedAt, old.SharedUpdatedBy, next.SharedUpdatedAt, next.SharedUpdatedBy)
	}
}

// metaMailChain lists the shared-settings stamps produced by consecutive
// email-section saves, after the stamp they started from. A Settings form
// draft stamped with any of them is not stale: only the email section moved
// the stamp on since (core.SaveSettings).
const metaMailChain = "mail.stamp_chain"

func stampKey(at time.Time, by string) string { return fmt.Sprintf("%d|%s", at.UnixMilli(), by) }

func (c *Core) mailChain() []string {
	v, ok, err := c.st.Meta(metaMailChain)
	if err != nil || !ok || v == "" {
		return nil
	}
	return strings.Split(v, ",")
}

func (c *Core) extendMailChain(prevAt time.Time, prevBy string, at time.Time, by string) error {
	prev, chain := stampKey(prevAt, prevBy), c.mailChain()
	if len(chain) == 0 || chain[len(chain)-1] != prev {
		chain = []string{prev}
	}
	chain = append(chain, stampKey(at, by))
	if len(chain) > 50 {
		chain = append(chain[:1], chain[len(chain)-49:]...)
	}
	return c.st.SetMeta(metaMailChain, strings.Join(chain, ","))
}

// ownMailChange reports whether the stored stamp was produced by email
// section saves alone since the draft's stamp.
func (c *Core) ownMailChange(storedAt time.Time, storedBy string, draftAt time.Time, draftBy string) bool {
	chain := c.mailChain()
	return len(chain) > 1 && chain[len(chain)-1] == stampKey(storedAt, storedBy) &&
		slices.Contains(chain[:len(chain)-1], stampKey(draftAt, draftBy))
}

// SaveMailSettings changes the client email watch settings: fn edits a copy
// of the stored ones, which are then normalized, validated and saved. It is
// the only writer of Settings.Mail (SaveSettings keeps the stored block).
func (c *Core) SaveMailSettings(fn func(*settings.Mail)) (settings.Mail, error) {
	var out settings.Mail
	err := c.write(func() error {
		var err error
		out, err = c.saveMailLocked(fn)
		return err
	})
	if err != nil {
		return settings.Mail{}, err
	}
	return out, nil
}

// SetMailProject maps a client domain (or an address at a public mail
// domain) to a tag, and gives every open reply from that sender the tag
// (replies owed and replies awaited alike: both carry the client's project).
func (c *Core) SetMailProject(key, tag string) error {
	key = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(key)), "@")
	tag = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(tag)), "#")
	if !tagRe.MatchString(tag) {
		return ErrBadTag
	}
	if key == "" || strings.ContainsAny(key, " 	,;") || !strings.Contains(key, ".") {
		return errors.New("Use a domain such as client.com, or an email address")
	}
	return c.write(func() error {
		_, err := c.saveMailLocked(func(m *settings.Mail) {
			m.Projects = append(slices.DeleteFunc(m.Projects, func(p settings.MailProject) bool { return p.Key == key }),
				settings.MailProject{Key: key, Tag: tag})
		})
		if err != nil && !errors.Is(err, errUnchanged) {
			return err
		}
		items, err := c.OpenMail()
		if err != nil {
			return err
		}
		now := c.now().UTC()
		for _, it := range items {
			if settings.MailKeyFor(it.MailFrom) != key || slices.Equal(it.Tags, []string{tag}) {
				continue
			}
			it.Tags = []string{tag}
			if err := c.save(&it, now); err != nil {
				return err
			}
		}
		return nil
	})
}

// SaveCalendarSettings changes the calendar settings: fn edits a copy of
// the stored ones, which are validated and saved, the shared part stamped
// when it changed. It is the only writer of Settings.Calendar.
func (c *Core) SaveCalendarSettings(fn func(*settings.Calendar)) (settings.Calendar, error) {
	var out settings.Calendar
	err := c.write(func() error {
		old, err := c.st.LoadSettings(runtime.GOOS)
		if err != nil {
			return err
		}
		next := old
		fn(&next.Calendar)
		out = next.Calendar
		if err := next.Calendar.Validate(); err != nil {
			return err
		}
		if next.Calendar == old.Calendar {
			return errUnchanged
		}
		if next.Calendar.Shared() == old.Calendar.Shared() {
			return c.st.SaveSettings(next)
		}
		next.SharedUpdatedAt, next.SharedUpdatedBy = nextStamp(c.now(), old.SharedUpdatedAt), c.st.DeviceID()
		if err := c.st.SaveSettingsShared(next); err != nil {
			return err
		}
		return c.extendMailChain(old.SharedUpdatedAt, old.SharedUpdatedBy, next.SharedUpdatedAt, next.SharedUpdatedBy)
	})
	if err != nil {
		return settings.Calendar{}, err
	}
	return out, nil
}

// WasNotified reports whether an alert with this key already fired (the
// meeting heads-ups use the same log as the scheduler).
func (c *Core) WasNotified(key string) (bool, error) { return c.st.WasNotified(key) }

// MarkNotified records that an alert fired.
func (c *Core) MarkNotified(key string, at time.Time) error { return c.st.MarkNotified(key, at) }
