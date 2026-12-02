package mailwatch

import "context"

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
