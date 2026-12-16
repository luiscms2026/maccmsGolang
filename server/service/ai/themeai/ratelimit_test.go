package themeai

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeClock is a controllable Clock for deterministic window-boundary tests.
type fakeClock struct{ t time.Time }

func (c *fakeClock) Now() time.Time { return c.t }

func fixedTime(sec int) time.Time {
	return time.Date(2026, 12, 15, 10, 0, sec, 0, time.UTC)
}

// errRateStore is a Store that always fails, for fail-closed assertions.
type errRateStore struct{ err error }

func (e errRateStore) Consume(context.Context, string, string, int, int, time.Duration, time.Duration) (int, error) {
	return 0, e.err
}
func (e errRateStore) Get(context.Context, string) (int64, bool, error) {
	return 0, false, e.err
}

func TestConsumeMinuteLimitAndRetryAfter(t *testing.T) {
	ctx := context.Background()
	clock := &fakeClock{t: fixedTime(10)} // now % 60 == 10 → remaining 50s
	store := NewMemoryStore()
	r := NewRateLimiter(store, clock)

	for i := 0; i < minuteLimit; i++ {
		if err := r.Consume(ctx, 7); err != nil {
			t.Fatalf("consume %d: unexpected error %v", i+1, err)
		}
	}

	err := r.Consume(ctx, 7)
	if Code(err) != CodeTooManyRequests {
		t.Fatalf("6th consume code = %q, want %q (err=%v)", Code(err), CodeTooManyRequests, err)
	}
	if got := RetryAfterSeconds(err); got != 50 {
		t.Fatalf("Retry-After = %d, want 50", got)
	}

	// The rejected request must not write the hour bucket (v10 口径: 拒绝不占配额).
	m, h, perr := r.Peek(ctx, 7)
	if perr != nil {
		t.Fatalf("peek: %v", perr)
	}
	if m != minuteLimit || h != minuteLimit {
		t.Fatalf("peek = (%d, %d), want (%d, %d)", m, h, minuteLimit, minuteLimit)
	}
}

func TestConsumeHourLimit(t *testing.T) {
	ctx := context.Background()
	clock := &fakeClock{t: fixedTime(0)}
	store := NewMemoryStore()
	r := NewRateLimiter(store, clock)

	// 50 = 10 minute-windows × 5. Advance the clock past each minute window but
	// stay inside one hour.
	consumed := 0
	for window := 0; window < 10; window++ {
		clock.t = fixedTime(0).Add(time.Duration(window*61) * time.Second)
		for i := 0; i < minuteLimit; i++ {
			if err := r.Consume(ctx, 9); err != nil {
				t.Fatalf("consume %d: unexpected error %v", consumed+1, err)
			}
			consumed++
		}
	}
	if consumed != hourLimit {
		t.Fatalf("consumed = %d, want %d", consumed, hourLimit)
	}

	// Advance into a fresh minute window (minute bucket empty) so the hour
	// bucket is what trips.
	clock.t = fixedTime(0).Add(10 * 61 * time.Second)

	err := r.Consume(ctx, 9)
	if Code(err) != CodeTooManyRequests {
		t.Fatalf("51st consume code = %q, want too_many_requests (err=%v)", Code(err), err)
	}
	// Hour window: now = 610s past the hour; remaining = 3600 - 610.
	if got, want := RetryAfterSeconds(err), hourWindow-610; got != want {
		t.Fatalf("Retry-After = %d, want %d", got, want)
	}
}

func TestConsumeRejectsNonPositiveAdmin(t *testing.T) {
	ctx := context.Background()
	clock := &fakeClock{t: fixedTime(0)}
	store := NewMemoryStore()
	r := NewRateLimiter(store, clock)

	for _, id := range []int64{0, -1} {
		err := r.Consume(ctx, id)
		if Code(err) != CodeTooManyRequests {
			t.Fatalf("admin %d: code = %q, want too_many_requests (err=%v)", id, Code(err), err)
		}
		if got := RetryAfterSeconds(err); got != minuteWindow {
			t.Fatalf("admin %d: Retry-After = %d, want %d", id, got, minuteWindow)
		}
	}
	// Bucket 0 must stay untouched (an unidentified admin must not borrow it).
	if m, h, _ := r.Peek(ctx, 0); m != 0 || h != 0 {
		t.Fatalf("bucket 0 = (%d, %d), want (0, 0)", m, h)
	}
}

func TestConsumeFailsClosedOnStoreError(t *testing.T) {
	ctx := context.Background()
	r := NewRateLimiter(errRateStore{err: errors.New("valkey down")}, &fakeClock{t: fixedTime(0)})

	err := r.Consume(ctx, 3)
	if Code(err) != CodeDependencyUnavailable {
		t.Fatalf("code = %q, want dependency_unavailable (err=%v)", Code(err), err)
	}
	if got := RetryAfterSeconds(err); got != 3 {
		t.Fatalf("Retry-After = %d, want 3", got)
	}
}

func TestConsumeSharedBucketAcrossEntries(t *testing.T) {
	// The three enqueue endpoints all call Consume(adminID) with no entry
	// discriminator — the bucket is per-admin, shared structurally. Exhaust it
	// and confirm no "other endpoint" can slip through.
	ctx := context.Background()
	r := NewRateLimiter(NewMemoryStore(), &fakeClock{t: fixedTime(0)})

	for i := 0; i < minuteLimit; i++ {
		if err := r.Consume(ctx, 5); err != nil {
			t.Fatalf("consume %d: %v", i+1, err)
		}
	}
	if err := r.Consume(ctx, 5); Code(err) != CodeTooManyRequests {
		t.Fatalf("shared bucket not enforced: %v", err)
	}
}

func TestPeek(t *testing.T) {
	ctx := context.Background()
	r := NewRateLimiter(NewMemoryStore(), &fakeClock{t: fixedTime(0)})

	for i := 0; i < 3; i++ {
		if err := r.Consume(ctx, 2); err != nil {
			t.Fatalf("consume: %v", err)
		}
	}
	m, h, err := r.Peek(ctx, 2)
	if err != nil {
		t.Fatalf("peek: %v", err)
	}
	if m != 3 || h != 3 {
		t.Fatalf("peek = (%d, %d), want (3, 3)", m, h)
	}
}

func TestConsumeConcurrentNoOvershoot(t *testing.T) {
	ctx := context.Background()
	r := NewRateLimiter(NewMemoryStore(), &fakeClock{t: fixedTime(0)})

	const workers = 20
	var allowed int32
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			if err := r.Consume(ctx, 11); err == nil {
				atomic.AddInt32(&allowed, 1)
			} else if Code(err) != CodeTooManyRequests {
				t.Errorf("unexpected code %q", Code(err))
			}
		}()
	}
	wg.Wait()

	if allowed != minuteLimit {
		t.Fatalf("allowed = %d, want exactly %d (overshoot)", allowed, minuteLimit)
	}
	m, h, err := r.Peek(ctx, 11)
	if err != nil {
		t.Fatalf("peek: %v", err)
	}
	if m != minuteLimit || h != minuteLimit {
		t.Fatalf("peek = (%d, %d), want (%d, %d)", m, h, minuteLimit, minuteLimit)
	}
}
