package mailwatch

import (
	"context"
	"errors"
	"log"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"awesome-reminder/internal/model"
	"awesome-reminder/internal/parser"
	"awesome-reminder/internal/promise"
	"awesome-reminder/internal/settings"
)

const (
	// promiseWindow is how far back Sent Items is read for promises.
	promiseWindow = 14 * 24 * time.Hour
	// firstScanWorkDays is how far back the first scan after the switch is
	// turned on reaches, in working days.
	firstScanWorkDays = 3
	// maxSentOpens bounds the sent emails opened per poll; the rest wait for
	// the next poll, so Outlook is never kept busy for long.
	maxSentOpens = 25
	// metaPromiseFrom is the earliest sent time promises are read from: set
	// by the first scan, so mail before it is never read later.
	metaPromiseFrom = "mail.promise_from"
	// metaPromiseDone is "1" once the first scan has read its whole window.
	metaPromiseDone = "mail.promise_done"
	// metaPromiseOn is "1" while the switch was on at the last poll.
	metaPromiseOn = "mail.promise_on"
	// metaPromiseLast is when promises were last read (unix ms).
	metaPromiseLast = "mail.promise_last"
)

// AI is the local model as promises use it (*ai.Manager, through an adapter).
type AI interface {
	// Usable: installed, and "Use AI to check promises" is on.
	Usable() bool
	promise.Confirmer
	// Delivers reports whether a later email delivers what was promised.
	Delivers(ctx context.Context, what, email string) (bool, error)
}

const (
	// maxAIDelivers is how many "does this deliver it?" checks the model
	// makes per poll (each takes seconds, inside the Outlook job); the rest
	// fall back to "You wrote to <Name> since". Promise detection with the
	// model runs outside the poll (see runPromiseQueue).
	maxAIDelivers = 1
	// deliverMargin: the poll's delivery check ends this long before the
	// poll's deadline, so a slow model never fails the poll.
	deliverMargin = 3 * time.Second
)

// aiTimeLeft is the poll time a model call needs left (a var for tests).
var aiTimeLeft = 10 * time.Second

// whatOf is a promise item's "what": the text after "Promised <Name>: ".
func whatOf(it model.Item) string {
	if _, what, ok := strings.Cut(it.Text, ": "); ok {
		return what
	}
	return it.Text
}

// SentMail is one email in Sent Items, from the cheap table read.
type SentMail struct {
	EntryID        string
	MessageID      string
	ConversationID string
	SentOn         time.Time
	Subject        string
	Flagged        bool // flagged for follow-up in Outlook (olFlagMarked): an ask
}

// Key is the email's identity across computers (see Header.Key).
func (s SentMail) Key() string {
	if id := strings.ToLower(strings.TrimSpace(s.MessageID)); id != "" {
		return id
	}
	return s.EntryID
}

// Recipient is one recipient of a sent email.
type Recipient struct {
	Name string
	Addr string // SMTP, lowercase
	To   bool   // in To (else CC)
}

// SentDetails are the fields read by opening one sent email.
type SentDetails struct {
	Recipients []Recipient
	Body       string // the plain-text body, as written (quotes included)
}

// PromiseCapture is what core needs to store a promise item.
type PromiseCapture struct {
	Mail     SentMail
	To       Recipient // the client the promise was made to
	ToAddrs  []string  // every To address, lowercase
	Sentence string    // the promise as written
	What     string    // "send them the access details"
	Due      time.Time
	Tag      string // the mapped project, "" for inbox
}

// Key is the promise item's MailKey: the email's key plus "#promise".
func (p PromiseCapture) Key() string { return p.Mail.Key() + "#promise" }

// isClientRecipient: outside the company and not the user, and no sender,
// domain or name rule excludes the address; or its domain sent mail with the
// user's category. Subject, header and display-name rules are about
// incoming mail, not people.
func (c Config) isClientRecipient(r Recipient, categoryDomains []string) bool {
	addr := strings.ToLower(strings.TrimSpace(r.Addr))
	if addr == "" || c.isMe(addr) {
		return false
	}
	if c.company(addr) {
		return false // a colleague, even if a tagged email came from the company
	}
	if slices.Contains(categoryDomains, domainOf(addr)) {
		return true
	}
	for _, rule := range c.Rules {
		switch rule.Kind {
		case settings.MailRuleSender, settings.MailRuleDomain, settings.MailRuleName:
			if matchRule(rule, addr, r.Name, "", "") {
				return false
			}
		}
	}
	return true
}

// promiseOptions are the promise engine's settings.
func promiseOptions(st settings.Settings, loc *time.Location) promise.Options {
	o := promise.Options{Loc: loc, DefaultWorkingDays: st.Mail.PromiseDays}
	if eod := clockMinutes(st.EndOfDay, -1); eod >= 0 {
		o.EndOfDay = parser.Clock{Hour: eod / 60, Minute: eod % 60}
	}
	for d := time.Sunday; d <= time.Saturday; d++ {
		if st.IsWorkDay(d) {
			o.WorkDays = append(o.WorkDays, d)
		}
	}
	for d := time.Sunday; d <= time.Saturday; d++ {
		if strings.EqualFold(d.String(), st.NextWeekDay) {
			o.NextWeekDay = d
		}
	}
	return o
}

// workDaysBack is the start of the working day n working days before now
// (today counts as one when it is a working day).
func (w WorkHours) workDaysBack(now time.Time, n int) time.Time {
	d := now.In(w.loc())
	day := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, w.loc())
	if w.calendar() {
		return day.AddDate(0, 0, -(n - 1))
	}
	for i := 0; i < 30; i++ {
		if w.Days(day.Weekday()) {
			n--
			if n == 0 {
				return day
			}
		}
		day = day.AddDate(0, 0, -1)
	}
	return day
}

type promiseResult struct {
	opened, created, over, wrote, skipped, delivered int
	asks                                             int // awaiting items created (no card)
	quiet                                            bool
}

// sentWindow is how far back promises read Sent Items: 14 days, but never
// before the first scan's start.
func (w *Watcher) sentWindow(cfg Config, now time.Time) (time.Time, error) {
	since := now.Add(-promiseWindow)
	v, _, err := w.d.GetMeta(metaPromiseFrom)
	if err != nil {
		return since, err
	}
	if ms, err := strconv.ParseInt(v, 10, 64); err == nil {
		if from := time.UnixMilli(ms); from.After(since) {
			since = from
		}
		return since, nil
	}
	return cfg.Hours.workDaysBack(now, firstScanWorkDays), nil // the first scan's window
}

// promiseSwitch notes the promise switch for this poll. Turned on (again),
// it starts a new first scan: quiet, 3 working days, overdue ones dropped.
// Off, it clears the promise queue.
func (w *Watcher) promiseSwitch(on bool) error {
	prev, _, err := w.d.GetMeta(metaPromiseOn)
	if err != nil {
		return err
	}
	if !on {
		if err := w.clearQueue(); err != nil {
			return err
		}
		if prev == "1" {
			return w.d.SetMeta(metaPromiseOn, "0")
		}
		return nil
	}
	if prev != "1" {
		if err := w.d.SetMeta(metaPromiseFrom, ""); err != nil {
			return err
		}
		if err := w.d.SetMeta(metaPromiseDone, "0"); err != nil {
			return err
		}
	}
	return w.d.SetMeta(metaPromiseOn, "1")
}

// promisePass reads Sent Items for promises: new sent emails to a client are
// opened (at most maxSentOpens per poll; each is marked read only once its
// promise item exists), their promises become items, and a later email to a
// promise's person in another conversation is noted on it ("You wrote to
// <Name> since"). sent are Sent Items' rows from sentWindow.
//
// With AI usable, a new email to a client is queued for the model instead
// (not marked read here; the worker decides it outside the poll), and a
// queued email is not opened again.
func (w *Watcher) promisePass(ctx context.Context, c Conn, st settings.Settings, cfg Config, rows []Header, sent []SentMail, now time.Time) (promiseResult, error) {
	var r promiseResult
	if err := w.promiseSwitch(true); err != nil {
		return r, err
	}
	fromV, _, err := w.d.GetMeta(metaPromiseFrom)
	if err != nil {
		return r, err
	}
	if _, perr := strconv.ParseInt(fromV, 10, 64); perr != nil {
		from := cfg.Hours.workDaysBack(now, firstScanWorkDays)
		if err := w.d.SetMeta(metaPromiseFrom, strconv.FormatInt(from.UnixMilli(), 10)); err != nil {
			return r, err
		}
	}
	doneV, _, err := w.d.GetMeta(metaPromiseDone)
	if err != nil {
		return r, err
	}
	lastV, _, err := w.d.GetMeta(metaPromiseLast)
	if err != nil {
		return r, err
	}
	first := doneV != "1"
	// A catch-up (the first scan, or after more than a working day without
	// a check) is quiet and drops promises over a working day overdue.
	catchUp := first
	if ms, perr := strconv.ParseInt(lastV, 10, 64); perr == nil && cfg.Hours.Between(time.UnixMilli(ms), now) > cfg.Hours.DayLength() {
		catchUp = true
	}
	since, err := w.sentWindow(cfg, now)
	if err != nil {
		return r, err
	}
	sent = slices.DeleteFunc(slices.Clone(sent), func(s SentMail) bool { return s.SentOn.Before(since) || s.Key() == "" })
	sort.SliceStable(sent, func(i, j int) bool { return sent[i].SentOn.Before(sent[j].SentOn) }) // oldest first
	var catDomains []string
	for _, h := range rows {
		if hasCategory(h.Categories, cfg.Category) {
			if d := domainOf(h.SenderAddr); d != "" && !slices.Contains(catDomains, d) {
				catDomains = append(catDomains, d)
			}
		}
	}
	open, err := w.d.Items.OpenMail()
	if err != nil {
		return r, err
	}
	open = slices.DeleteFunc(open, func(it model.Item) bool { return it.MailKind != model.MailKindPromise })
	opts := promiseOptions(st, w.d.Loc)
	laterInConv := func(s SentMail) bool {
		return slices.ContainsFunc(sent, func(o SentMail) bool {
			return o.ConversationID != "" && o.ConversationID == s.ConversationID && o.SentOn.After(s.SentOn.Add(time.Second))
		})
	}

	inQueue, err := w.queuedKeys()
	if err != nil {
		return r, err
	}

	type readMail struct {
		s      SentMail
		d      SentDetails
		queued bool // queued for the model: marked read by the worker
	}
	var done []readMail // read this pass, in order
	var caps []PromiseCapture
	var acs []AwaitingCapture // AI off: from the follow-up flag
	var jobs []PromiseJob
	var followed []string // queued emails since followed up in their conversation
	limited := false
	deadline, hasDeadline := ctx.Deadline()
	timeFor := func(d time.Duration) bool { return !hasDeadline || time.Until(deadline) >= d }
	aiOn := w.aiUsable()
	aiDelivers := 0
	for _, s := range sent {
		if err := ctx.Err(); err != nil {
			return r, err
		}
		seen, err := w.d.Items.SentSeen(s.Key())
		if err != nil {
			return r, err
		}
		if seen {
			continue
		}
		if inQueue[s.Key()] {
			if laterInConv(s) {
				followed = append(followed, s.Key())
				r.skipped++
			}
			continue // the worker decides it
		}
		if r.opened >= maxSentOpens || (hasDeadline && time.Until(deadline) < 3*time.Second) {
			limited = true // the rest wait for the next poll
			break
		}
		d, err := c.SentDetails(s.EntryID)
		if err != nil {
			if errors.Is(err, ErrBlocked) {
				return r, err
			}
			limited = true // that one email could not be opened; the next poll tries again
			continue
		}
		r.opened++
		if laterInConv(s) {
			done = append(done, readMail{s: s, d: d})
			r.skipped++ // already followed up in the conversation: kept, or superseded
			continue
		}
		if aiOn {
			j, ok := promiseJob(cfg, st, s, d, catDomains, catchUp)
			done = append(done, readMail{s: s, d: d, queued: ok})
			if ok {
				jobs = append(jobs, j) // the model reads it outside the poll
			} else {
				r.skipped++ // not to a client
			}
			continue
		}
		done = append(done, readMail{s: s, d: d})
		if cp, ok := w.promiseIn(ctx, cfg, st, opts, s, d, catDomains, catchUp, now); ok {
			caps = append(caps, cp)
		} else {
			r.skipped++
		}
		if s.Flagged {
			if j, ok := promiseJob(cfg, st, s, d, catDomains, catchUp); ok {
				if ac, ok := j.awaitingOf(st, nil, cfg.Hours, now); ok {
					acs = append(acs, ac)
				}
			}
		}
	}
	caps, acs, r.over = newestCreates(caps, acs)
	r.quiet = catchUp || len(caps) > burstLimit
	for _, cp := range caps {
		if err := ctx.Err(); err != nil {
			return r, err // nothing marked read: the next poll does them again
		}
		it, created, err := w.d.Items.CreatePromise(cp, r.quiet)
		if err != nil {
			return r, err
		}
		if created {
			r.created++
			open = append(open, it)
		}
	}
	// Awaiting items are created silently: not counted in created or quiet.
	for _, ac := range acs {
		if err := ctx.Err(); err != nil {
			return r, err
		}
		_, created, err := w.d.Items.CreateAwaiting(ac)
		if err != nil {
			return r, err
		}
		if created {
			r.asks++
		}
	}
	// "You wrote to <Name> since": a later email this pass read, to a
	// promise's person, in another conversation.
	for _, o := range done {
		for i, p := range open {
			if p.MailConversation == o.s.ConversationID || !o.s.SentOn.After(p.CreatedAt) {
				continue
			}
			if p.MailWroteSince != nil && !o.s.SentOn.After(*p.MailWroteSince) {
				continue
			}
			if slices.ContainsFunc(o.d.Recipients, func(rc Recipient) bool { return slices.Contains(p.MailTo, rc.Addr) }) {
				// Not while the worker is on the model (one request at a time),
				// and ended before the poll's deadline: a slow model never
				// fails the poll.
				if aiOn && !w.modelBusy.Load() && aiDelivers < maxAIDelivers && timeFor(aiTimeLeft) {
					aiDelivers++
					dctx, cancel := ctx, context.CancelFunc(func() {})
					if hasDeadline {
						dctx, cancel = context.WithDeadline(ctx, deadline.Add(-deliverMargin))
					}
					ok, err := w.d.AI.Delivers(dctx, whatOf(p), promise.StripQuoted(o.d.Body))
					cancel()
					if err != nil {
						log.Printf("mailwatch: delivery check failed")
					} else if ok {
						closed, err := w.d.Items.CloseMail(p.ID, model.ReplyReplied)
						if err != nil {
							return r, err
						}
						if closed {
							r.delivered++
							if w.d.OnClosed != nil {
								w.d.OnClosed(p.ID)
							}
						}
						continue
					}
				}
				if err := w.d.Items.SetWroteSince(p.ID, o.s.SentOn); err != nil {
					return r, err
				}
				on := o.s.SentOn
				open[i].MailWroteSince = &on
				r.wrote++
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return r, err
	}
	n, asks, err := w.enqueue(jobs, st, now)
	if err != nil {
		return r, err
	}
	r.created += n // over the queue's cap: decided by the rules
	r.asks += asks
	// A queued email's promise does not exist yet: note on its job the later
	// emails this pass read to the same person, for the worker to apply.
	reads := make([]sentRead, 0, len(done))
	for _, o := range done {
		rs := sentRead{conv: o.s.ConversationID, on: o.s.SentOn}
		for _, rc := range o.d.Recipients {
			rs.to = append(rs.to, rc.Addr)
		}
		reads = append(reads, rs)
	}
	if err := w.noteQueued(reads); err != nil {
		return r, err
	}
	for _, k := range followed {
		if err := w.dropQueued(k, now); err != nil {
			return r, err
		}
	}
	for _, o := range done {
		if o.queued {
			continue
		}
		if err := w.d.Items.MarkSentSeen(o.s.Key(), now); err != nil {
			return r, err
		}
	}
	if first && !limited {
		if err := w.d.SetMeta(metaPromiseDone, "1"); err != nil {
			return r, err
		}
	}
	if err := w.d.SetMeta(metaPromiseLast, strconv.FormatInt(now.UnixMilli(), 10)); err != nil {
		return r, err
	}
	log.Printf("mailwatch: promises: sent %d, opened %d, created %d (quiet %v), noted %d, delivered %d, model checks %d, asks %d",
		len(sent), r.opened, r.created, r.quiet, r.wrote, r.delivered, aiDelivers, r.asks)
	return r, nil
}

// newestCreates keeps the newest MaxCreate promises and awaiting items (each
// list is oldest first); over counts those left out.
func newestCreates(caps []PromiseCapture, acs []AwaitingCapture) ([]PromiseCapture, []AwaitingCapture, int) {
	over := 0
	if len(acs) > MaxCreate {
		over = len(acs) - MaxCreate
		acs = acs[len(acs)-MaxCreate:]
	}
	if len(caps) > MaxCreate {
		over += len(caps) - MaxCreate
		caps = caps[len(caps)-MaxCreate:]
	}
	return caps, acs, over
}

// promiseIn returns the promise the rules find in one sent email to a
// client, if any (AI off). In a catch-up a promise due more than a working
// day ago is dropped (see PromiseJob.capture).
func (w *Watcher) promiseIn(ctx context.Context, cfg Config, st settings.Settings, opts promise.Options, s SentMail, d SentDetails,
	catDomains []string, catchUp bool, now time.Time) (PromiseCapture, bool) {
	j, ok := promiseJob(cfg, st, s, d, catDomains, catchUp)
	if !ok {
		return PromiseCapture{}, false
	}
	cands, _ := promise.Detect(ctx, nil, s.Subject, d.Body, s.SentOn, opts) // never fails without a Confirmer
	return j.capture(cands, cfg.Hours, now)
}
