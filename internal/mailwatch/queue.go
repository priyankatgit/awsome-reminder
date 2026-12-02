package mailwatch

import (
	"context"
	"encoding/json"
	"log"
	"slices"
	"time"
	"unicode/utf8"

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
// one (quiet for a catch-up), then the email marked read, then the job
// removed, in that order, so a crash at worst repeats a creation that
// CreatePromise de-duplicates. queueMu must be held.
func (w *Watcher) finish(j PromiseJob, cp PromiseCapture, ok bool, now time.Time) (created bool, err error) {
	if ok {
		if _, created, err = w.d.Items.CreatePromise(cp, j.CatchUp); err != nil {
			return false, err
		}
	}
	if err := w.d.Items.MarkSentSeen(j.Mail.Key(), now); err != nil {
		return created, err
	}
	q, err := w.loadQueue()
	if err != nil {
		return created, err
	}
	return created, w.saveQueue(withoutJob(q, j.Mail.Key()))
}

// enqueue adds this poll's jobs (an email already queued is not added
// again). Over maxQueue, the oldest are decided by the rules alone now. It
// returns the promises created that way.
func (w *Watcher) enqueue(jobs []PromiseJob, st settings.Settings, now time.Time) (created int, err error) {
	if len(jobs) == 0 {
		return 0, nil
	}
	w.queueMu.Lock()
	defer w.queueMu.Unlock()
	q, err := w.loadQueue()
	if err != nil {
		return 0, err
	}
	for _, j := range jobs {
		if !queued(q, j.Mail.Key()) {
			q = append(q, j)
		}
	}
	if err := w.saveQueue(q); err != nil {
		return 0, err
	}
	opts := promiseOptions(st, w.d.Loc)
	hours := WorkHoursFrom(st, w.d.Loc)
	for len(q) > maxQueue {
		j := q[0]
		cands, _ := promise.Detect(context.Background(), nil, j.Mail.Subject, j.Text, j.Mail.SentOn, opts)
		cp, ok := j.capture(cands, hours, now)
		made, err := w.finish(j, cp, ok, now)
		if err != nil {
			return created, err
		}
		if made {
			created++
		}
		if q, err = w.loadQueue(); err != nil {
			return created, err
		}
	}
	return created, nil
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
// rules when it is not. On a model error the job stays queued and the run
// stops: the next poll starts it again. One run at a time; a second call
// while one runs returns at once. It never touches Outlook.
func (w *Watcher) runPromiseQueue(ctx context.Context) {
	if !w.queueRun.TryLock() {
		return
	}
	defer w.queueRun.Unlock()
	start := time.Now()
	decided, created, quiet := 0, 0, 0
	failed := false
	for ctx.Err() == nil {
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
		j := q[0]
		opts := promiseOptions(st, w.d.Loc)
		var cands []promise.Candidate
		if w.aiUsable() {
			mctx, cancel := context.WithTimeout(ctx, promiseModelTimeout)
			cands, err = promise.DetectAll(mctx, w.d.AI, j.Mail.Subject, j.Text, j.Mail.SentOn, opts)
			cancel()
			if err != nil {
				if ctx.Err() != nil {
					break // the watcher stopped: the job stays queued
				}
				if w.aiUsable() {
					failed = true
					break
				}
				// AI was switched off or removed during the check: the rules decide.
				cands, _ = promise.Detect(ctx, nil, j.Mail.Subject, j.Text, j.Mail.SentOn, opts)
			}
		} else {
			cands, _ = promise.Detect(ctx, nil, j.Mail.Subject, j.Text, j.Mail.SentOn, opts)
		}
		cp, ok := j.capture(cands, WorkHoursFrom(st, w.d.Loc), w.d.Now())
		w.queueMu.Lock()
		cur, err := w.loadQueue()
		var made bool
		if err == nil && queued(cur, j.Mail.Key()) { // not cleared or followed up meanwhile
			decided++
			made, err = w.finish(j, cp, ok, w.d.Now())
		}
		w.queueMu.Unlock()
		if err != nil {
			log.Printf("mailwatch: promise queue: saving failed")
			break
		}
		if made {
			created++
			if j.CatchUp {
				quiet++
			}
		}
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
	log.Printf("mailwatch: promise queue: decided %d, created %d, left %d, %dms", decided, created, len(q), time.Since(start).Milliseconds())
	if quiet > 0 && w.d.OnPromises != nil {
		w.d.OnPromises(quiet)
	}
}
