// Package dictation tells background CPU work (the local AI model) that the
// user is dictating, so it never competes with the speech engine.
//
// Voice renews a short lease whenever a dictation starts the engine or
// transcribes a piece; the lease lapses on its own, so a capture box that
// closes mid-dictation never leaves the flag stuck.
package dictation

import (
	"context"
	"sync/atomic"
	"time"
)

// Lease is how long one Touch keeps a dictation "in progress". Continuous
// dictation transcribes a piece at least every few seconds while the user
// speaks, so this covers the pauses between pieces.
const Lease = 20 * time.Second

const pollEvery = 250 * time.Millisecond

var (
	until atomic.Int64 // lease end, unix nanoseconds
	clock atomic.Pointer[func() time.Time]
)

func now() time.Time {
	if f := clock.Load(); f != nil {
		return (*f)()
	}
	return time.Now()
}

// SetClock replaces the clock (tests); nil restores time.Now.
func SetClock(f func() time.Time) {
	if f == nil {
		clock.Store(nil)
		return
	}
	clock.Store(&f)
}

// Touch marks a dictation as in progress for the next Lease.
func Touch() { until.Store(now().Add(Lease).UnixNano()) }

// Active reports whether a dictation is in progress.
func Active() bool { return now().UnixNano() < until.Load() }

// Wait returns once no dictation is in progress, or ctx's error.
func Wait(ctx context.Context) error {
	if !Active() {
		return nil
	}
	t := time.NewTicker(pollEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			if !Active() {
				return nil
			}
		}
	}
}

// reset clears the lease (tests).
func reset() { until.Store(0) }
