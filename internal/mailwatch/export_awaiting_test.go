package mailwatch

import "time"

// ChaseAt is chaseAt, for tests.
func ChaseAt(sent time.Time, days int, hours WorkHours) time.Time { return chaseAt(sent, days, hours) }

// NewestCreates runs newestCreates on nCaps promises and nAsks awaiting
// items and returns how many of each it kept and its over count.
func NewestCreates(nCaps, nAsks int) (caps, asks, over int) {
	c, a, over := newestCreates(make([]PromiseCapture, nCaps), make([]AwaitingCapture, nAsks))
	return len(c), len(a), over
}
