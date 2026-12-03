package mailwatch

import (
	"context"
	"encoding/json"
	"log"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"awesome-reminder/internal/model"
	"awesome-reminder/internal/promise"
	"awesome-reminder/internal/settings"
)

const (
	// metaPromiseQueue holds the sent emails waiting for the model: a JSON
	// array of PromiseJob, oldest first, one per email key.
	metaPromiseQueue = "mail.promise_queue"
	// maxQueue caps the queue; beyond it the oldest are decided by the rules
	// alone.
	maxQueue = 50
	// maxJobText bounds a job's own text, in characters.
	maxJobText = 4000
	// promiseModelTimeout bounds the model's check of one email.
	promiseModelTimeout = 3 * time.Minute
	// maxTries is how many model failures a job gets before the rules
	// decide it.
	maxTries = 3
	// maxWorkerDelivers bounds the delivery checks per promise the worker
	// creates; the rest of the later emails only note "You wrote to <Name>
	// since".
	maxWorkerDelivers = 2
)

// PromiseJob is one sent email to a client waiting for the model to read it
// for promises, outside the Outlook poll. It holds all the worker needs, so
// Outlook is not asked again.
type PromiseJob struct {
	Mail    SentMail  `json:"mail"`
	To      Recipient `json:"to"`      // the client the email went to
	ToAddrs []string  `json:"toAddrs"` // every To address, lowercase
	Text    string    `json:"text"`    // what the user wrote (StripQuoted), at most maxJobText characters
	Tag     string    `json:"tag"`     // the mapped project, "" for inbox
	CatchUp bool      `json:"catchUp"` // found by a catch-up: quiet, overdue ones dropped
	// Tries counts the model's failures on this email.
	Tries int `json:"tries,omitempty"`
	// WroteSince is the latest later email a poll read to the same person
	// in another conversation, for the promise once it exists.
	WroteSince *time.Time `json:"wroteSince,omitempty"`
}

// sentRead is a sent email a poll read: its conversation, time and every
// recipient.
type sentRead struct {
	conv string
	on   time.Time
	to   []string
}

// laterTo reports whether an email (conversation, sent time, recipients)
// is a later one to the job's person in another conversation: what "You
// wrote to <Name> since" notes on its promise.
func (j PromiseJob) laterTo(conv string, on time.Time, to []string) bool {
	if conv == j.Mail.ConversationID || !on.After(j.Mail.SentOn) {
		return false
	}
	return slices.ContainsFunc(to, func(a string) bool {
		return slices.ContainsFunc(j.ToAddrs, func(b string) bool { return strings.EqualFold(a, b) })
	})
}

// clientOf returns the first To recipient who is a client, and every To
// address.
func clientOf(cfg Config, d SentDetails, catDomains []string) (*Recipient, []string) {
	var client *Recipient
	var toAddrs []string
	for i, rc := range d.Recipients {
		if !rc.To {
			continue
		}
		toAddrs = append(toAddrs, rc.Addr)
		if client == nil && cfg.isClientRecipient(rc, catDomains) {
			client = &d.Recipients[i]
		}
	}
	return client, toAddrs
}

// promiseJob is the job for one sent email; false when no To recipient is a
// client.
func promiseJob(cfg Config, st settings.Settings, s SentMail, d SentDetails, catDomains []string, catchUp bool) (PromiseJob, bool) {
	client, toAddrs := clientOf(cfg, d, catDomains)
	if client == nil {
		return PromiseJob{}, false
	}
	tag, _ := st.Mail.ProjectFor(client.Addr)
	return PromiseJob{Mail: s, To: *client, ToAddrs: toAddrs, Text: clipChars(promise.StripQuoted(d.Body), maxJobText),
		Tag: tag, CatchUp: catchUp}, true
}

// capture picks the job's promise among cands. In a catch-up a promise due
// more than a working day ago is dropped: it is likely done, or too old to
// nag about.
func (j PromiseJob) capture(cands []promise.Candidate, hours WorkHours, now time.Time) (PromiseCapture, bool) {
	cand, ok := promise.Pick(cands)
	if !ok {
		return PromiseCapture{}, false
	}
	if j.CatchUp && now.After(cand.Due) && hours.Between(cand.Due, now) > hours.DayLength() {
		return PromiseCapture{}, false
	}
	return PromiseCapture{Mail: j.Mail, To: j.To, ToAddrs: j.ToAddrs, Sentence: cand.Sentence, What: cand.What, Due: cand.Due, Tag: j.Tag}, true
}

func clipChars(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// loadQueue reads the queue; queueMu must be held. An unreadable queue is
// empty: its emails were never marked read, so the next poll queues them
// again.
func (w *Watcher) loadQueue() ([]PromiseJob, error) {
	v, _, err := w.d.GetMeta(metaPromiseQueue)
	if err != nil || v == "" {
		return nil, err
	}
	var q []PromiseJob
	if err := json.Unmarshal([]byte(v), &q); err != nil {
		log.Printf("mailwatch: promise queue unreadable; starting it again")
		return nil, nil
	}
	return q, nil
}

// saveQueue writes the queue; queueMu must be held.
func (w *Watcher) saveQueue(q []PromiseJob) error {
	if len(q) == 0 {
		return w.d.SetMeta(metaPromiseQueue, "")
	}
	b, err := json.Marshal(q)
	if err != nil {
		return err
	}
	return w.d.SetMeta(metaPromiseQueue, string(b))
}

func queued(q []PromiseJob, key string) bool {
	return slices.ContainsFunc(q, func(j PromiseJob) bool { return j.Mail.Key() == key })
}

func withoutJob(q []PromiseJob, key string) []PromiseJob {
	return slices.DeleteFunc(q, func(j PromiseJob) bool { return j.Mail.Key() == key })
}

// queuedKeys are the keys of the queued emails.
func (w *Watcher) queuedKeys() (map[string]bool, error) {
	w.queueMu.Lock()
	defer w.queueMu.Unlock()
	q, err := w.loadQueue()
	if err != nil {
		return nil, err
	}
	keys := make(map[string]bool, len(q))
	for _, j := range q {
		keys[j.Mail.Key()] = true
	}
	return keys, nil
}

// clearQueue empties the queue (promises switched off). Its emails are not
// marked read.
func (w *Watcher) clearQueue() error {
	w.queueMu.Lock()
	defer w.queueMu.Unlock()
	q, err := w.loadQueue()
	if err != nil || len(q) == 0 {
		return err
	}
	return w.saveQueue(nil)
}

// finish stores the decision on one email: the promise item when there is
// one, the awaiting item when there is one (aok), then the email marked
// read, then the job removed, in that order, so a crash at worst repeats a
// creation that CreatePromise and CreateAwaiting de-duplicate. asked reports
// a new awaiting item. queueMu must be held.
func (w *Watcher) finish(j PromiseJob, cp PromiseCapture, ok bool, ac AwaitingCapture, aok, quiet bool, now time.Time) (it model.Item, created, asked bool, err error) {
	if ok {
		if it, created, err = w.d.Items.CreatePromise(cp, quiet); err != nil {
			return it, false, false, err
		}
	}
	if aok {
		if _, asked, err = w.d.Items.CreateAwaiting(ac); err != nil {
			return it, created, false, err
		}
	}
	if err := w.d.Items.MarkSentSeen(j.Mail.Key(), now); err != nil {
		return it, created, asked, err
	}
	q, err := w.loadQueue()
	if err != nil {
		return it, created, asked, err
	}
	return it, created, asked, w.saveQueue(withoutJob(q, j.Mail.Key()))
}

// awaitingOf is the job's awaiting item when chasing is on (asks: the
// model's; none when the rules decided, so the flag alone counts).
func (j PromiseJob) awaitingOf(st settings.Settings, asks []promise.Ask, hours WorkHours, now time.Time) (AwaitingCapture, bool) {
	if !st.Mail.ChaseOn {
		return AwaitingCapture{}, false
	}
	return j.awaiting(asks, hours, st.Mail.ChaseDays, now)
}

// enqueue adds this poll's jobs (an email already queued is not added
// again). Over maxQueue, the oldest are decided by the rules alone now (an
// ask from the flag only). It returns the promises and the awaiting items
// created that way.
func (w *Watcher) enqueue(jobs []PromiseJob, st settings.Settings, now time.Time) (created, asks int, err error) {
	if len(jobs) == 0 {
		return 0, 0, nil
	}
	w.queueMu.Lock()
	defer w.queueMu.Unlock()
	q, err := w.loadQueue()
	if err != nil {
		return 0, 0, err
	}
	for _, j := range jobs {
		if !queued(q, j.Mail.Key()) {
			q = append(q, j)
		}
	}
	if err := w.saveQueue(q); err != nil {
		return 0, 0, err
	}
	opts := promiseOptions(st, w.d.Loc)
	hours := WorkHoursFrom(st, w.d.Loc)
	for len(q) > maxQueue {
		j := q[0]
		cands, _ := promise.Detect(context.Background(), nil, j.Mail.Subject, j.Text, j.Mail.SentOn, opts)
		cp, ok := j.capture(cands, hours, now)
		ac, aok := j.awaitingOf(st, nil, hours, now)
		it, made, asked, err := w.finish(j, cp, ok, ac, aok, j.CatchUp, now)
		if err != nil {
			return created, asks, err
		}
		if asked {
			asks++
		}
		if made {
			created++
			// Inside the poll: no delivery check, the note only.
			if err := w.noteLater(context.Background(), it, j, q[1:], false); err != nil {
				return created, asks, err
			}
		}
		if q, err = w.loadQueue(); err != nil {
			return created, asks, err
		}
	}
	return created, asks, nil
}

// noteQueued notes on each queued job the latest email a poll read to the
// same person, in another conversation and sent later (its promise does not
// exist yet, so the poll cannot note it there).
func (w *Watcher) noteQueued(reads []sentRead) error {
	if len(reads) == 0 {
		return nil
	}
	w.queueMu.Lock()
	defer w.queueMu.Unlock()
	q, err := w.loadQueue()
	if err != nil || len(q) == 0 {
		return err
	}
	changed := false
	for i := range q {
		for _, r := range reads {
			if q[i].laterTo(r.conv, r.on, r.to) && (q[i].WroteSince == nil || r.on.After(*q[i].WroteSince)) {
				on := r.on
				q[i].WroteSince = &on
				changed = true
			}
		}
	}
	if !changed {
		return nil
	}
	return w.saveQueue(q)
}

// noteLater does for a promise the worker just created what the poll does
// for one that already existed: a later email to the same person in another
// conversation (noted on the job by a poll, or among others: the jobs still
// queued and those decided earlier in this run) closes it as Replied when
// the model says it delivers (deliver, AI usable), and otherwise is noted
// as "You wrote to <Name> since".
func (w *Watcher) noteLater(ctx context.Context, it model.Item, j PromiseJob, others []PromiseJob, deliver bool) error {
	var later []PromiseJob
	since := j.WroteSince
	for _, o := range others {
		if o.Mail.Key() == j.Mail.Key() || !j.laterTo(o.Mail.ConversationID, o.Mail.SentOn, o.ToAddrs) {
			continue
		}
		later = append(later, o)
		if since == nil || o.Mail.SentOn.After(*since) {
			on := o.Mail.SentOn
			since = &on
		}
	}
	if deliver && len(later) > 0 && w.aiUsable() {
		sort.SliceStable(later, func(a, b int) bool { return later[a].Mail.SentOn.After(later[b].Mail.SentOn) }) // newest first
		for i, o := range later {
			if i == maxWorkerDelivers || ctx.Err() != nil {
				break
			}
			var ok bool
			var err error
			w.onModel(func() {
				dctx, cancel := context.WithTimeout(ctx, promiseModelTimeout)
				ok, err = w.d.AI.Delivers(dctx, whatOf(it), o.Text)
				cancel()
			})
			if err != nil {
				if ctx.Err() == nil {
					log.Printf("mailwatch: promise queue: delivery check failed")
				}
				break
			}
			if ok {
				closed, err := w.d.Items.CloseMail(it.ID, model.ReplyReplied)
				if closed && w.d.OnClosed != nil {
					w.d.OnClosed(it.ID)
				}
				return err
			}
		}
	}
	if since == nil {
		return nil
	}
	return w.d.Items.SetWroteSince(it.ID, *since)
}

// onModel runs fn, a model call, with modelBusy set: the poll then skips
// its own delivery check instead of waiting behind the worker's.
func (w *Watcher) onModel(fn func()) {
	w.modelBusy.Store(true)
	defer w.modelBusy.Store(false)
	fn()
}

// countTry adds one model failure to the queued job and returns its count.
func (w *Watcher) countTry(key string) (int, error) {
	w.queueMu.Lock()
	defer w.queueMu.Unlock()
	q, err := w.loadQueue()
	if err != nil {
		return 0, err
	}
	for i := range q {
		if q[i].Mail.Key() == key {
			q[i].Tries++
			return q[i].Tries, w.saveQueue(q)
		}
	}
	return 0, nil // cleared meanwhile
}

// dropQueued marks a queued email read and removes it from the queue (it was
// followed up in its conversation: no promise is made of it).
func (w *Watcher) dropQueued(key string, now time.Time) error {
	w.queueMu.Lock()
	defer w.queueMu.Unlock()
	if err := w.d.Items.MarkSentSeen(key, now); err != nil {
		return err
	}
	q, err := w.loadQueue()
	if err != nil {
		return err
	}
	return w.saveQueue(withoutJob(q, key))
}

func (w *Watcher) aiUsable() bool { return w.d.AI != nil && w.d.AI.Usable() }

// startPromiseQueue runs the worker on its own goroutine when the queue has
// jobs. Run waits for it before returning.
func (w *Watcher) startPromiseQueue(ctx context.Context) {
	keys, err := w.queuedKeys()
	if err != nil || len(keys) == 0 || ctx.Err() != nil {
		return
	}
	w.queueWG.Add(1)
	go func() {
		defer w.queueWG.Done()
		w.runPromiseQueue(ctx)
	}()
}

// runPromiseQueue decides the queued emails, oldest first, with the model
// when AI is usable (each email within promiseModelTimeout) and with the
// rules when it is not. On a model error the job's tries go up and the run
// stops: the next poll starts it again. After maxTries failures, or on a
// failure for an email over a working day old, the rules decide the job and
// the run goes on. A run that starts with more than burstLimit jobs creates
// quietly, with one card. One run at a time; a second call while one runs
// returns at once. It never touches Outlook.
func (w *Watcher) runPromiseQueue(ctx context.Context) {
	if !w.queueRun.TryLock() {
		return
	}
	defer w.queueRun.Unlock()
	start := time.Now()
	decided, created, quiet, asksMade := 0, 0, 0, 0
	failed := false
	burst := false
	var done []PromiseJob // decided in this run
	for first := true; ctx.Err() == nil; first = false {
		st, err := w.d.Settings()
		if err != nil {
			log.Printf("mailwatch: promise queue: settings unreadable")
			break
		}
		if !st.Mail.PromisesOn {
			break // the next poll clears the queue
		}
		w.queueMu.Lock()
		q, err := w.loadQueue()
		w.queueMu.Unlock()
		if err != nil {
			log.Printf("mailwatch: promise queue unreadable")
			break
		}
		if len(q) == 0 {
			break
		}
		if first {
			burst = len(q) > burstLimit // a backlog: quiet, one card
		}
		j := q[0]
		opts := promiseOptions(st, w.d.Loc)
		hours := WorkHoursFrom(st, w.d.Loc)
		var cands []promise.Candidate
		var asks []promise.Ask // the model's; the rules give none (the flag alone counts)
		if w.aiUsable() {
			w.onModel(func() {
				mctx, cancel := context.WithTimeout(ctx, promiseModelTimeout)
				cands, asks, err = promise.DetectAllAsks(mctx, w.d.AI, j.Mail.Subject, j.Text, j.Mail.SentOn, opts)
				cancel()
			})
			if err != nil {
				if ctx.Err() != nil {
					break // the watcher stopped: the job stays queued
				}
				if w.aiUsable() {
					tries, err := w.countTry(j.Mail.Key())
					if err != nil {
						log.Printf("mailwatch: promise queue: saving failed")
						break
					}
					old := hours.Between(j.Mail.SentOn, w.d.Now()) > hours.DayLength()
					if tries < maxTries && !old {
						failed = true
						break
					}
					if old {
						log.Printf("mailwatch: promise queue: model failed on an email over a working day old, decided by rules")
					} else {
						log.Printf("mailwatch: promise queue: model failed %d times, decided by rules", maxTries)
					}
				}
				// The rules decide: too many failures, an old email, or AI
				// switched off or removed during the check.
				cands, _ = promise.Detect(ctx, nil, j.Mail.Subject, j.Text, j.Mail.SentOn, opts)
				asks = nil
			}
		} else {
			cands, _ = promise.Detect(ctx, nil, j.Mail.Subject, j.Text, j.Mail.SentOn, opts)
		}
		cp, ok := j.capture(cands, hours, w.d.Now())
		ac, aok := j.awaitingOf(st, asks, hours, w.d.Now())
		w.queueMu.Lock()
		cur, err := w.loadQueue()
		var it model.Item
		var made, asked, did bool
		if i := slices.IndexFunc(cur, func(o PromiseJob) bool { return o.Mail.Key() == j.Mail.Key() }); err == nil && i >= 0 {
			j = cur[i] // with the notes polls made meanwhile; not cleared or followed up
			it, made, asked, err = w.finish(j, cp, ok, ac, aok, j.CatchUp || burst, w.d.Now())
			did = err == nil
		}
		w.queueMu.Unlock()
		if err != nil {
			log.Printf("mailwatch: promise queue: saving failed")
			break
		}
		if !did {
			continue
		}
		decided++
		if asked {
			asksMade++ // no card: the chase alert is its only one
		}
		if made {
			created++
			if j.CatchUp || burst {
				quiet++
			}
			if err := w.noteLater(ctx, it, j, append(slices.Clone(cur), done...), true); err != nil {
				log.Printf("mailwatch: promise queue: saving failed")
				break
			}
		}
		done = append(done, j)
	}
	if !failed && decided == 0 {
		return
	}
	w.queueMu.Lock()
	q, _ := w.loadQueue()
	w.queueMu.Unlock()
	if failed {
		log.Printf("mailwatch: promise queue: model check failed (%d left)", len(q))
	}
	// "asks" follows "left" so the line's start stays as it was.
	log.Printf("mailwatch: promise queue: decided %d, created %d, left %d, asks %d, %dms", decided, created, len(q), asksMade, time.Since(start).Milliseconds())
	if quiet > 0 && w.d.OnPromises != nil {
		w.d.OnPromises(quiet)
	}
}
