package mailwatch

import (
	"context"
	"time"
)

// RunPromiseQueue runs the promise worker now, on the caller's goroutine.
func (w *Watcher) RunPromiseQueue(ctx context.Context) { w.runPromiseQueue(ctx) }

// PromiseQueueKeys are the queued sent emails' keys, oldest first.
func (w *Watcher) PromiseQueueKeys() []string {
	w.queueMu.Lock()
	defer w.queueMu.Unlock()
	q, err := w.loadQueue()
	if err != nil {
		panic(err)
	}
	keys := []string{}
	for _, j := range q {
		keys = append(keys, j.Mail.Key())
	}
	return keys
}

// SetModelBusy marks the promise worker's model work as running (or not).
func (w *Watcher) SetModelBusy(b bool) { w.modelBusy.Store(b) }

// SetAITimeLeft changes the poll time a model call needs left; the returned
// func restores it.
func SetAITimeLeft(d time.Duration) (restore func()) {
	old := aiTimeLeft
	aiTimeLeft = d
	return func() { aiTimeLeft = old }
}
