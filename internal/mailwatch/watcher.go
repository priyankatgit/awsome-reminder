package mailwatch

import (
	"context"
	"errors"
	"log"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"awesome-reminder/internal/model"
	"awesome-reminder/internal/settings"
)

const (
	// PollInterval is how often Outlook is read while a source is on.
	PollInterval = 5 * time.Minute
	// PollTimeout cancels a poll that takes longer.
	PollTimeout = 20 * time.Second
	// Window is how far back the Inbox and Sent Items are read.
	Window = 7 * 24 * time.Hour
	// MaxCreate is the most items one poll creates.
	MaxCreate = 50
	// burstLimit: a regular poll that would create more than this many
	// items treats them as a backlog (quiet, one summary card).
	burstLimit = 3
	// maxExcluded is how many excluded emails Settings lists.
	maxExcluded = 20
	// maxDetails bounds the in-memory cache of opened emails.
	maxDetails = 2000
)

// Meta keys (local to this computer).
const (
	metaLastPoll = "mail.last_poll"
	metaSources  = "mail.sources"
	// metaLeftover is "1" after a poll that left emails over the cap: the
	// next poll adds them quietly too.
	metaLeftover = "mail.leftover"
)

// Conn is one attached Outlook session. Its methods run on the reader's COM
// thread, inside Reader.Poll's callback.
type Conn interface {
	Me() ([]string, error)                              // the user's own SMTP addresses
	Inbox(since time.Time) ([]Header, error)            // Inbox mail received since
	Details(entryID string) (Details, error)            // open one email
	Sent(since time.Time) (map[string]time.Time, error) // ConversationID → latest SentOn
	State(entryID string) (State, error)                // where an email is now
	SentMail(since time.Time) ([]SentMail, error)       // Sent Items since (table rows)
	SentDetails(entryID string) (SentDetails, error)    // open one sent email
}

// Reader reaches classic Outlook. It never starts Outlook: Poll returns
// ErrNotRunning when it is not running.
type Reader interface {
	Poll(ctx context.Context, fn func(Conn) error) error
	Display(ctx context.Context, entryID string) error
}

// Items is what the watcher needs from the item store (*core.Core).
// OpenMail returns the open replies owed and the open replies awaited
// (MailKind awaiting).
type Items interface {
	OpenMail() ([]model.Item, error)
	KnownMail(key string) (bool, error)
	CreateMail(m Capture, quiet bool) (model.Item, bool, error)
	CloseMail(id, outcome string) (bool, error)
	CreatePromise(p PromiseCapture, quiet bool) (model.Item, bool, error)
	SetWroteSince(id string, at time.Time) error
	CreateAwaiting(a AwaitingCapture) (model.Item, bool, error)
	RestartAwaiting(id string, wrote, due time.Time) error
	SentSeen(key string) (bool, error)
	MarkSentSeen(key string, at time.Time) error
}

// Excluded is one client email an exclude rule kept out, for Settings. In
// memory only.
type Excluded struct {
	Sender  string    `json:"sender"`
	Subject string    `json:"subject"`
	Rule    string    `json:"rule"`    // RuleLabel of the rule
	RuleKey string    `json:"ruleKey"` // settings.MailRule.Key()
	At      time.Time `json:"at"`      // received
}

// Watcher states.
const (
	StateOff         = "off"         // both sources off
	StateWaiting     = "waiting"     // Outlook (classic) is not running
	StateWatching    = "watching"    // the last poll worked
	StateBlocked     = "blocked"     // programmatic access refused; stopped for this run
	StateError       = "error"       // the last poll failed
	StateUnsupported = "unsupported" // not Windows
)

// Status is what Settings shows.
type Status struct {
	State         string         `json:"state"`
	Error         string         `json:"error"`
	CheckedAt     time.Time      `json:"checkedAt"` // zero before the first successful poll
	Waiting       int            `json:"waiting"`   // open replies from Outlook
	Over          int            `json:"over"`      // not created by the last poll (over the cap)
	AccountDomain string         `json:"accountDomain"`
	Excluded      []Excluded     `json:"excluded"`   // newest first, at most 20; never nil
	RuleCounts    map[string]int `json:"ruleCounts"` // rule key → emails it excluded in the last poll; never nil
	Unmapped      []string       `json:"unmapped"`   // project keys of open replies with no project; never nil
}

// Deps are the watcher's collaborators.
type Deps struct {
	Reader   Reader
	Items    Items
	Settings func() (settings.Settings, error)
	GetMeta  func(key string) (string, bool, error)
	SetMeta  func(key, value string) error
	Now      func() time.Time
	Loc      *time.Location
	// DeviceID is this computer's: only the computer whose Outlook found an
	// email asks Outlook where it went (another mailbox would not know it).
	DeviceID string
	// OnSummary shows the one summary card of a quiet poll: n items added,
	// over more not added.
	OnSummary func(n, over int)
	// OnPromises shows the one card of a quiet promise scan: n added.
	OnPromises func(n int)
	// AI is the optional local model; nil or not Usable: rules alone.
	AI AI
	// OnClosed is called for each item a poll closed (drop its alert cards).
	OnClosed func(id string)
	// OnStatus is called after the status changed.
	OnStatus func(Status)
}

// Watcher polls Outlook and keeps the replies owed in step with it.
type Watcher struct {
	d    Deps
	kick chan struct{}

	pollMu sync.Mutex // one poll at a time
	// queueMu guards the promise queue's read-modify-write (the poll adds,
	// the worker removes); never held during a model call.
	queueMu  sync.Mutex
	queueRun sync.Mutex     // one promise worker at a time
	queueWG  sync.WaitGroup // the running promise worker, joined by Run
	// modelBusy is set while the promise worker is on the model: the poll
	// then skips its delivery check (llama-server serves one request at a
	// time).
	modelBusy atomic.Bool

	mu       sync.Mutex
	status   Status
	blocked  bool
	details  map[string]Details // by key: opened emails don't change
	excluded []Excluded
}

// New creates a watcher; Run starts it.
func New(d Deps) *Watcher {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Loc == nil {
		d.Loc = time.Local
	}
	return &Watcher{d: d, kick: make(chan struct{}, 1), details: map[string]Details{},
		status: Status{State: StateOff, Excluded: []Excluded{}, RuleCounts: map[string]int{}, Unmapped: []string{}}}
}

// SetAI gives the watcher the local model for promises (before Run).
func (w *Watcher) SetAI(a AI) { w.d.AI = a }

// Kick makes Run poll now (a switch was turned on, a rule changed).
func (w *Watcher) Kick() {
	select {
	case w.kick <- struct{}{}:
	default:
	}
}

// Status returns a copy of the current status.
func (w *Watcher) Status() Status {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.copyStatusLocked()
}

func (w *Watcher) copyStatusLocked() Status {
	s := w.status
	s.Excluded = slices.Clone(w.excluded)
	if s.Excluded == nil {
		s.Excluded = []Excluded{}
	}
	s.RuleCounts = make(map[string]int, len(w.status.RuleCounts))
	for k, v := range w.status.RuleCounts {
		s.RuleCounts[k] = v
	}
	s.Unmapped = slices.Clone(w.status.Unmapped)
	if s.Unmapped == nil {
		s.Unmapped = []string{}
	}
	return s
}

func (w *Watcher) setStatus(fn func(*Status)) {
	w.mu.Lock()
	fn(&w.status)
	s := w.copyStatusLocked()
	w.mu.Unlock()
	if w.d.OnStatus != nil {
		w.d.OnStatus(s)
	}
}

// Display opens the email in Outlook (the user's click).
func (w *Watcher) Display(ctx context.Context, entryID string) error {
	if entryID == "" {
		return errors.New("This item has no Outlook email")
	}
	return w.d.Reader.Display(ctx, entryID)
}

// Run polls every PollInterval while a source is on, and on Kick, until ctx
// ends. With both sources off (or access blocked) it only waits for Kick.
// After each poll, and so once at start-up, sent emails queued for the model
// are decided on another goroutine (see runPromiseQueue), even when Outlook
// is not running; Run waits for it before returning.
func (w *Watcher) Run(ctx context.Context) {
	defer w.queueWG.Wait()
	for {
		on := false
		if st, err := w.d.Settings(); err == nil {
			on = st.Mail.CategoryOn || st.Mail.OutsideOn || st.Mail.PromisesOn
		}
		if err := w.PollOnce(ctx); err != nil && !errors.Is(err, ErrNotRunning) && ctx.Err() == nil {
			log.Printf("mailwatch: poll failed: %v", err)
		}
		w.startPromiseQueue(ctx)
		w.mu.Lock()
		blocked := w.blocked
		w.mu.Unlock()
		var (
			tick  <-chan time.Time
			timer *time.Timer
		)
		if on && !blocked {
			timer = time.NewTimer(PollInterval)
			tick = timer.C
		}
		select {
		case <-ctx.Done():
		case <-w.kick:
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

// PollOnce runs one poll now: nothing with both sources off.
func (w *Watcher) PollOnce(ctx context.Context) error {
	w.pollMu.Lock()
	defer w.pollMu.Unlock()
	st, err := w.d.Settings()
	if err != nil {
		return err
	}
	if !st.Mail.PromisesOn {
		if err := w.promiseSwitch(false); err != nil {
			return err
		}
	}
	if !st.Mail.CategoryOn && !st.Mail.OutsideOn && !st.Mail.PromisesOn {
		w.setStatus(func(s *Status) { s.State, s.Error = StateOff, "" })
		return nil
	}
	w.mu.Lock()
	blocked := w.blocked
	w.mu.Unlock()
	if blocked {
		return ErrBlocked
	}
	ctx, cancel := context.WithTimeout(ctx, PollTimeout)
	defer cancel()
	start := time.Now()
	var r pollResult
	err = w.d.Reader.Poll(ctx, func(c Conn) error {
		var err error
		r, err = w.pass(ctx, c, st)
		return err
	})
	elapsed := time.Since(start).Milliseconds()
	switch {
	case err == nil:
	case errors.Is(err, ErrNotRunning):
		w.setStatus(func(s *Status) { s.State, s.Error = StateWaiting, "" })
		return err
	case errors.Is(err, ErrUnsupported):
		w.setStatus(func(s *Status) { s.State, s.Error = StateUnsupported, err.Error() })
		return err
	case errors.Is(err, ErrBlocked):
		w.mu.Lock()
		w.blocked = true
		w.mu.Unlock()
		log.Printf("mailwatch: Outlook blocked programmatic access; stopped until the app restarts")
		w.setStatus(func(s *Status) { s.State, s.Error = StateBlocked, ErrBlocked.Error() })
		return err
	case errors.Is(err, context.DeadlineExceeded):
		log.Printf("mailwatch: poll cancelled after %dms", elapsed)
		w.setStatus(func(s *Status) {
			s.State, s.Error = StateError, "Reading Outlook took too long; trying again in 5 minutes"
		})
		return err
	default:
		w.setStatus(func(s *Status) { s.State, s.Error = StateError, "Couldn't read Outlook: "+err.Error() })
		return err
	}
	log.Printf("mailwatch: poll %dms: inbox %d, opened %d, owed %d, created %d (quiet %v, over %d), closed %d, excluded %d, open %d",
		elapsed, r.inbox, r.opened, r.owed, r.created, r.quiet, r.over, r.closed, r.excludedN, r.open)
	if r.quiet && r.created > 0 && w.d.OnSummary != nil {
		w.d.OnSummary(r.created, r.over)
	}
	if r.promises.quiet && r.promises.created > 0 && w.d.OnPromises != nil {
		w.d.OnPromises(r.promises.created)
	}
	w.setStatus(func(s *Status) {
		s.State, s.Error, s.CheckedAt = StateWatching, "", w.d.Now()
		s.Waiting, s.Over, s.AccountDomain = r.open, r.over, r.accountDomain
		s.RuleCounts, s.Unmapped = r.ruleCounts, r.unmapped
	})
	return nil
}

type pollResult struct {
	inbox, opened, owed, created, over, closed, excludedN, open int
	quiet                                                       bool
	accountDomain                                               string
	ruleCounts                                                  map[string]int
	unmapped                                                    []string
	promises                                                    promiseResult
}

type candidate struct {
	h Header
	d Details
	v Verdict
}

// pass is one poll's work on an attached Outlook: close what was dealt with,
// then add what is owed.
func (w *Watcher) pass(ctx context.Context, c Conn, st settings.Settings) (pollResult, error) {
	r := pollResult{ruleCounts: map[string]int{}}
	me, err := c.Me()
	if err != nil {
		return r, err
	}
	if len(me) == 0 {
		return r, errors.New("no email address found for your Outlook account")
	}
	cfg := NewConfig(st, me, w.d.Loc)
	if doms := AccountDomains(cfg.Me); len(doms) > 0 {
		r.accountDomain = doms[0]
	}
	now := w.d.Now()
	since := now.Add(-Window)
	sent, err := c.Sent(since)
	if err != nil {
		return r, err
	}
	// Promises read further back (14 days); their rows close promises too.
	var sentRows []SentMail
	if st.Mail.PromisesOn {
		from, err := w.sentWindow(cfg, now)
		if err != nil {
			return r, err
		}
		if sentRows, err = c.SentMail(from); err != nil {
			return r, err
		}
		for _, s := range sentRows {
			if s.ConversationID != "" && s.SentOn.After(sent[s.ConversationID]) {
				sent[s.ConversationID] = s.SentOn
			}
		}
	}
	// sentAt is the latest sent time in a conversation.
	sentAt := func(conv string) (time.Time, bool) {
		at, ok := sent[conv]
		return at, conv != "" && ok
	}
	sentAfter := func(conv string, t time.Time) bool {
		at, ok := sentAt(conv)
		return ok && at.After(t)
	}
	rows, err := c.Inbox(since)
	if err != nil {
		return r, err
	}
	rows = slices.DeleteFunc(rows, func(h Header) bool { return h.Received.Before(since) || h.Key() == "" })
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Received.After(rows[j].Received) })
	r.inbox = len(rows)
	byKey := make(map[string]Header, len(rows))
	byConv := map[string][]Header{} // for the replies awaited
	for _, h := range rows {
		byKey[h.Key()] = h
		if h.ConversationID != "" {
			byConv[h.ConversationID] = append(byConv[h.ConversationID], h)
		}
	}

	// Close what the user dealt with in Outlook.
	open, err := w.d.Items.OpenMail()
	if err != nil {
		return r, err
	}
	closeItem := func(id, outcome string) error {
		closed, err := w.d.Items.CloseMail(id, outcome)
		if err != nil {
			return err
		}
		if closed {
			r.closed++
			if w.d.OnClosed != nil {
				w.d.OnClosed(id)
			}
		}
		return nil
	}
	// One reply reminder per thread: the conversations that already have one.
	threads := map[string]model.Item{}
	for _, it := range open {
		if err := ctx.Err(); err != nil {
			return r, err
		}
		if it.MailKind == model.MailKindAwaiting {
			// A reply awaited, not owed: closed by the client's reply, never
			// by the reply-owed rules, and no part of the one-per-thread rule.
			outcome, err := w.awaitingClosing(cfg, st.Mail.ChaseDays, it, byConv, sentAt)
			if err != nil {
				return r, err
			}
			if outcome != "" {
				if err := closeItem(it.ID, outcome); err != nil {
					return r, err
				}
			}
			continue
		}
		outcome, err := w.closing(c, cfg, it, byKey, sentAfter)
		if err != nil {
			return r, err
		}
		if outcome != "" {
			if err := closeItem(it.ID, outcome); err != nil {
				return r, err
			}
			continue
		}
		if it.MailKind == model.MailKindPromise || it.MailConversation == "" {
			continue
		}
		// A thread with two reminders (made before this rule, or on two
		// computers): keep the newer one, close the older as a duplicate.
		if prev, ok := threads[it.MailConversation]; ok {
			older, newer := prev, it
			if it.CreatedAt.Before(prev.CreatedAt) {
				older, newer = it, prev
			}
			if err := closeItem(older.ID, model.ReplyDropped); err != nil {
				return r, err
			}
			threads[it.MailConversation] = newer
			continue
		}
		threads[it.MailConversation] = it
	}

	// Find what is owed.
	var cands []candidate
	var newExcluded []Excluded
	exclude := func(h Header, d Details, rule *settings.MailRule) {
		r.excludedN++
		r.ruleCounts[rule.Key()]++
		sender := strings.ToLower(d.SenderAddr)
		if sender == "" {
			sender = strings.ToLower(h.SenderAddr)
		}
		newExcluded = append(newExcluded, Excluded{Sender: sender, Subject: h.Subject, Rule: RuleLabel(*rule), RuleKey: rule.Key(), At: h.Received})
	}
	mailOn := st.Mail.CategoryOn || st.Mail.OutsideOn
	for _, h := range rows {
		if !mailOn {
			break // promises only: no unanswered-email items
		}
		if err := ctx.Err(); err != nil {
			return r, err
		}
		byCat, outside, ex := cfg.Prefilter(h)
		if !byCat && !outside {
			if ex != nil {
				exclude(h, Details{}, ex)
			}
			continue
		}
		if _, ok := threads[h.ConversationID]; ok && h.ConversationID != "" {
			continue // the thread already has a reply reminder
		}
		if !byCat && cfg.Hours.Add(h.Received, cfg.Grace).After(now) {
			continue // not owed yet whatever the details say (a tagged email has no grace)
		}
		known, err := w.d.Items.KnownMail(h.Key())
		if err != nil {
			return r, err
		}
		if known {
			continue
		}
		d, err := w.detailsFor(c, h)
		if err != nil {
			if errors.Is(err, ErrBlocked) || ctx.Err() != nil {
				return r, err
			}
			continue // that one email could not be opened; the next poll tries again
		}
		r.opened++
		v := cfg.Decide(h, d, sentAfter, now)
		if !v.Client {
			if v.ExcludedBy != nil && !byCat {
				exclude(h, d, v.ExcludedBy)
			}
			continue
		}
		if v.Owed {
			cands = append(cands, candidate{h, d, v})
			if h.ConversationID != "" {
				// Rows run newest first: older emails in this thread add nothing.
				threads[h.ConversationID] = model.Item{}
			}
		}
	}
	r.owed = len(cands)
	if len(cands) > MaxCreate {
		r.over = len(cands) - MaxCreate
		cands = cands[:MaxCreate]
	}
	backlog, err := w.backlog(st, cfg, now)
	if err != nil {
		return r, err
	}
	r.quiet = backlog || len(cands) > burstLimit
	for _, cd := range cands {
		if err := ctx.Err(); err != nil {
			return r, err // a cancelled poll writes nothing more
		}
		tag, _ := st.Mail.ProjectFor(senderOf(cd))
		_, created, err := w.d.Items.CreateMail(Capture{Header: cd.h, Details: cd.d, ByCategoryOnly: cd.v.ByCategoryOnly, Tag: tag}, r.quiet)
		if err != nil {
			return r, err
		}
		if created {
			r.created++
		}
	}
	if err := ctx.Err(); err != nil {
		return r, err
	}
	if err := w.d.SetMeta(metaLastPoll, strconv.FormatInt(now.UnixMilli(), 10)); err != nil {
		return r, err
	}
	left := "0"
	if r.over > 0 {
		left = "1"
	}
	if err := w.d.SetMeta(metaLeftover, left); err != nil {
		return r, err
	}
	if err := w.d.SetMeta(metaSources, sources(st)); err != nil {
		return r, err
	}
	if st.Mail.PromisesOn {
		if r.promises, err = w.promisePass(ctx, c, st, cfg, rows, sentRows, now); err != nil {
			return r, err
		}
	}

	open, err = w.d.Items.OpenMail()
	if err != nil {
		return r, err
	}
	// Status.Waiting and the unmapped projects count the replies owed only.
	open = slices.DeleteFunc(open, func(it model.Item) bool { return it.MailKind == model.MailKindAwaiting })
	r.open = len(open)
	r.unmapped = []string{}
	for _, it := range open {
		if it.MailFrom == "" {
			continue
		}
		if _, ok := st.Mail.ProjectFor(it.MailFrom); ok {
			continue
		}
		if k := settings.MailKeyFor(it.MailFrom); !slices.Contains(r.unmapped, k) {
			r.unmapped = append(r.unmapped, k)
		}
	}
	sort.Strings(r.unmapped)
	w.addExcluded(newExcluded)
	return r, nil
}

func senderOf(cd candidate) string {
	if cd.d.SenderAddr != "" {
		return cd.d.SenderAddr
	}
	return cd.h.SenderAddr
}

// closing decides whether an open item's email was dealt with in Outlook:
// model.ReplyReplied, model.ReplyDropped, or "" to keep it open. An email
// still in this poll's Inbox rows is judged from its row; otherwise Outlook
// is asked where it is.
func (w *Watcher) closing(c Conn, cfg Config, it model.Item, byKey map[string]Header, sentAfter func(string, time.Time) bool) (string, error) {
	if it.MailKind == model.MailKindAwaiting {
		return "", nil // see awaitingClosing
	}
	if it.MailKind == model.MailKindPromise {
		// A promise closes when the user writes again in its conversation
		// (its own email was sent at CreatedAt, to the second).
		if sentAfter(it.MailConversation, it.CreatedAt.Add(time.Second)) {
			return model.ReplyReplied, nil
		}
		return "", nil
	}
	if sentAfter(it.MailConversation, it.CreatedAt) {
		return model.ReplyReplied, nil
	}
	if h, ok := byKey[it.MailKey]; ok {
		if h.Replied {
			return model.ReplyReplied, nil
		}
		if h.FlagComplete || (it.MailByCategory && !hasCategory(h.Categories, cfg.Category)) {
			return model.ReplyDropped, nil
		}
		return "", nil
	}
	if it.MailEntryID == "" || it.MailFoundBy != w.d.DeviceID {
		return "", nil // found on another computer, not in this Inbox: nothing to judge by here
	}
	s, err := c.State(it.MailEntryID)
	if errors.Is(err, ErrBlocked) {
		return "", err
	}
	if err != nil {
		return "", nil // Outlook could not say (offline, busy): keep it open, ask again next poll
	}
	if s.Replied {
		return model.ReplyReplied, nil
	}
	switch {
	case !s.Found, s.Folder == FolderDeleted, s.Folder == FolderArchive, s.FlagComplete:
		return model.ReplyDropped, nil
	case it.MailByCategory && !hasCategory(s.Categories, cfg.Category):
		return model.ReplyDropped, nil
	}
	return "", nil
}

func (w *Watcher) detailsFor(c Conn, h Header) (Details, error) {
	key := h.Key()
	w.mu.Lock()
	d, ok := w.details[key]
	w.mu.Unlock()
	if ok {
		return d, nil
	}
	d, err := c.Details(h.EntryID)
	if err != nil {
		return Details{}, err
	}
	w.mu.Lock()
	if len(w.details) >= maxDetails {
		clear(w.details)
	}
	w.details[key] = d
	w.mu.Unlock()
	return d, nil
}

// backlog reports whether this poll's finds are a backlog: the first poll
// ever, a source turned on since the last successful poll, or more than a
// working day of working time since it.
func (w *Watcher) backlog(st settings.Settings, cfg Config, now time.Time) (bool, error) {
	v, ok, err := w.d.GetMeta(metaLastPoll)
	if err != nil {
		return false, err
	}
	ms, perr := strconv.ParseInt(v, 10, 64)
	if !ok || perr != nil {
		return true, nil
	}
	prev, _, err := w.d.GetMeta(metaSources)
	if err != nil {
		return false, err
	}
	if left, _, err := w.d.GetMeta(metaLeftover); err != nil {
		return false, err
	} else if left == "1" {
		return true, nil
	}
	if (st.Mail.CategoryOn && !strings.Contains(prev, "c")) || (st.Mail.OutsideOn && !strings.Contains(prev, "o")) {
		return true, nil
	}
	return cfg.Hours.Between(time.UnixMilli(ms), now) > cfg.Hours.DayLength(), nil
}

func sources(st settings.Settings) string {
	s := ""
	if st.Mail.CategoryOn {
		s += "c"
	}
	if st.Mail.OutsideOn {
		s += "o"
	}
	return s
}

// addExcluded puts a poll's excluded emails at the front of the list,
// dropping older entries for the same email, keeping at most maxExcluded.
func (w *Watcher) addExcluded(found []Excluded) {
	w.mu.Lock()
	defer w.mu.Unlock()
	same := func(a, b Excluded) bool { return a.Sender == b.Sender && a.Subject == b.Subject && a.At.Equal(b.At) }
	rest := slices.DeleteFunc(slices.Clone(w.excluded), func(o Excluded) bool {
		return slices.ContainsFunc(found, func(f Excluded) bool { return same(f, o) })
	})
	w.excluded = append(found, rest...)
	if len(w.excluded) > maxExcluded {
		w.excluded = w.excluded[:maxExcluded]
	}
}
