package mailwatch

import (
	"slices"
	"strings"
	"time"

	"awesome-reminder/internal/model"
	"awesome-reminder/internal/promise"
)

// AwaitingCapture is what core needs to store a "Waiting on them" item: a
// question or request the user asked a client in a sent email.
type AwaitingCapture struct {
	Mail     SentMail
	To       Recipient // the client who was asked
	ToAddrs  []string  // every To address, lowercase
	Sentence string    // the ask as written
	What     string    // "confirm the go-live date"
	Due      time.Time // the chase time
	Tag      string    // the mapped project, "" for inbox
}

// Key is the awaiting item's MailKey: the email's key plus "#awaiting".
func (a AwaitingCapture) Key() string { return a.Mail.Key() + "#awaiting" }

// defaultChaseDays is the chase delay when the setting holds none.
const defaultChaseDays = 2

// chaseAt is when to chase an ask sent at sent: the sent clock time on the
// days-th working day after the sent day, moved to the start of the next
// working window when that falls outside working hours. With calendar hours
// (no working days or window) it is days calendar days later.
func chaseAt(sent time.Time, days int, hours WorkHours) time.Time {
	if days < 1 {
		days = defaultChaseDays
	}
	if hours.calendar() {
		return sent.AddDate(0, 0, days)
	}
	s := sent.In(hours.loc())
	day := s
	for n := 0; n < days; {
		day = hours.nextDay(day)
		if hours.Days(day.Weekday()) {
			n++
		}
	}
	t := time.Date(day.Year(), day.Month(), day.Day(), s.Hour(), s.Minute(), s.Second(), s.Nanosecond(), hours.loc())
	for range 400 {
		start, end, ok := hours.window(t)
		if ok {
			if t.Before(start) {
				return start
			}
			if !t.After(end) {
				return t
			}
		}
		t = hours.nextDay(t) // midnight: the next day's window start, if a working day
	}
	return t
}

// subjectWhat is a flagged email's ask: its subject without the leading
// "RE:", "FW:" and "FWD:" prefixes.
func subjectWhat(subject string) string {
	s := strings.TrimSpace(subject)
	for {
		l := strings.ToLower(s)
		cut := ""
		for _, p := range []string{"re:", "fw:", "fwd:"} {
			if strings.HasPrefix(l, p) {
				cut = p
				break
			}
		}
		if cut == "" {
			return s
		}
		s = strings.TrimSpace(s[len(cut):])
	}
}

// awaiting picks the job's ask: the model's first ask, else the Outlook
// follow-up flag on the email (its subject as the what). In a catch-up an
// ask whose chase time is more than a working day past is dropped, as
// capture drops promises.
func (j PromiseJob) awaiting(asks []promise.Ask, hours WorkHours, days int, now time.Time) (AwaitingCapture, bool) {
	var sentence, what string
	switch {
	case len(asks) > 0:
		sentence, what = asks[0].Sentence, asks[0].What
	case j.Mail.Flagged:
		sentence, what = j.Mail.Subject, subjectWhat(j.Mail.Subject)
		if what == "" {
			return AwaitingCapture{}, false // "RE:" alone: nothing to name the ask by
		}
	default:
		return AwaitingCapture{}, false
	}
	due := chaseAt(j.Mail.SentOn, days, hours)
	if j.CatchUp && now.After(due) && hours.Between(due, now) > hours.DayLength() {
		return AwaitingCapture{}, false
	}
	return AwaitingCapture{Mail: j.Mail, To: j.To, ToAddrs: j.ToAddrs, Sentence: sentence, What: what, Due: due, Tag: j.Tag}, true
}

// awaitingReplied reports whether this poll's Inbox holds a reply to an
// awaiting item: an email in its conversation, received after the ask, from
// an address it was sent to; with no To address known, from anyone. Either
// way the user and the company (colleagues on the To line) never count,
// except the client who was asked (MailFrom).
func awaitingReplied(cfg Config, it model.Item, byConv map[string][]Header) bool {
	if it.MailConversation == "" {
		return false
	}
	for _, h := range byConv[it.MailConversation] {
		addr := strings.ToLower(strings.TrimSpace(h.SenderAddr))
		if addr == "" || !h.Received.After(it.CreatedAt) {
			continue
		}
		if !strings.EqualFold(addr, it.MailFrom) && (cfg.isMe(addr) || cfg.company(addr)) {
			continue
		}
		if len(it.MailTo) == 0 || slices.ContainsFunc(it.MailTo, func(a string) bool { return strings.EqualFold(a, addr) }) {
			return true
		}
	}
	return false
}

// awaitingClosing is closing for an awaiting item: model.ReplyReplied when
// the client replied. Otherwise, when the user wrote again in the
// conversation since the ask (or the last restart), the chase clock
// restarts from that email, and the item stays open ("").
func (w *Watcher) awaitingClosing(cfg Config, days int, it model.Item, byConv map[string][]Header, sentAt func(string) (time.Time, bool)) (string, error) {
	if awaitingReplied(cfg, it, byConv) {
		return model.ReplyReplied, nil
	}
	wrote, ok := sentAt(it.MailConversation)
	if !ok {
		return "", nil
	}
	// Core keeps MailWroteSince to the millisecond: finer noise is no new email.
	wrote = wrote.Truncate(time.Millisecond)
	floor := it.CreatedAt.Add(time.Second)
	if it.MailWroteSince != nil && it.MailWroteSince.After(floor) {
		floor = *it.MailWroteSince
	}
	if !wrote.After(floor) {
		return "", nil // nothing new: a "Chase tomorrow" stays as it is
	}
	return "", w.d.Items.RestartAwaiting(it.ID, wrote, chaseAt(wrote, days, cfg.Hours))
}
