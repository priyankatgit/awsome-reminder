package dictation

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestLease(t *testing.T) {
	var mu sync.Mutex
	at := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	SetClock(func() time.Time { mu.Lock(); defer mu.Unlock(); return at })
	t.Cleanup(func() { SetClock(nil); reset() })
	advance := func(d time.Duration) { mu.Lock(); at = at.Add(d); mu.Unlock() }

	if Active() {
		t.Fatal("active before any Touch")
	}
	if err := Wait(context.Background()); err != nil {
		t.Fatalf("Wait while idle: %v", err)
	}
	Touch()
	if !Active() {
		t.Fatal("not active after Touch")
	}
	advance(Lease - time.Second)
	if !Active() {
		t.Fatal("lease ended early")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := Wait(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Wait while active = %v, want deadline", err)
	}

	done := make(chan error, 1)
	go func() { done <- Wait(context.Background()) }()
	advance(2 * time.Second)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Wait did not return after the lease lapsed")
	}
	if Active() {
		t.Fatal("active after the lease")
	}
}
