package singleflight

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestFlightConcurrentSameWordSingleCompute is the D04 acceptance: N concurrent
// same-word cold queries run the underlying query exactly once (the winner),
// every waiter reuses the winner's result, and no waiter re-queries.
func TestFlightConcurrentSameWordSingleCompute(t *testing.T) {
	ctx := context.Background()
	s := newMemStore()
	f := NewFlight(s)

	const n = 32
	var computed int32
	computeStarted := make(chan struct{}, 1)
	release := make(chan struct{})

	cfg := Config{
		LockKey:       "search:flight:word",
		ResultKey:     "search:ids:word",
		OverloadAs429: true, // the search() path
		Compute: func(ctx context.Context) (string, error) {
			atomic.AddInt32(&computed, 1)
			select {
			case computeStarted <- struct{}{}:
			default:
			}
			<-release // the winner's slow UNION, unblocked once all waiters are in place
			return `[{"mid":1,"id":42}]`, nil
		},
	}

	var wg sync.WaitGroup
	results := make([]DoResult, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = f.Do(ctx, cfg)
		}(i)
	}

	// Wait for the winner to start computing (it now holds the lock).
	select {
	case <-computeStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("winner never started computing")
	}

	// Wait until every non-winner has completed its acquire decision (Type) so
	// no goroutine can still re-acquire after the winner releases: n-1 waiters
	// must each have observed "string" while the lock is held and committed to
	// the await path.
	deadline := time.Now().Add(5 * time.Second)
	for s.typeCalls.Load() < n-1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if s.typeCalls.Load() < n-1 {
		t.Fatalf("only %d of %d waiters reached await", s.typeCalls.Load(), n-1)
	}

	close(release)
	wg.Wait()

	if got := atomic.LoadInt32(&computed); got != 1 {
		t.Fatalf("underlying query ran %d times, want 1", got)
	}
	computedFlags := 0
	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("call %d error = %v", i, errs[i])
		}
		if results[i].Payload != `[{"mid":1,"id":42}]` {
			t.Fatalf("call %d payload = %q, want the winner's result", i, results[i].Payload)
		}
		if results[i].Computed {
			computedFlags++
		}
	}
	if computedFlags != 1 {
		t.Fatalf("Computed flags = %d, want exactly 1 winner", computedFlags)
	}
}

// TestFlightSearchOverload429 is the acceptance: when the lock is held and the
// winner never publishes (timeout), the search() path returns 429
// too_many_requests with a Retry-After and does NOT run the underlying query.
func TestFlightSearchOverload429(t *testing.T) {
	ctx := context.Background()
	s := newMemStore()
	f := NewFlight(s)
	l := New(s)

	// Simulate another process holding the lock without releasing it.
	state, token, err := l.Acquire(ctx, "search:flight:held", time.Minute)
	if err != nil || state != Acquired || token == "" {
		t.Fatalf("setup acquire = (%v, %q, %v), want (Acquired, token, nil)", state, token, err)
	}

	var computed int32
	cfg := Config{
		LockKey:       "search:flight:held",
		ResultKey:     "search:ids:held",
		Wait:          30 * time.Millisecond,
		Poll:          5 * time.Millisecond,
		RetryAfter:    time.Second,
		OverloadAs429: true,
		Compute: func(ctx context.Context) (string, error) {
			atomic.AddInt32(&computed, 1)
			return `[]`, nil
		},
	}

	start := time.Now()
	res, err := f.Do(ctx, cfg)
	elapsed := time.Since(start)

	if Code(err) != CodeTooManyRequests {
		t.Fatalf("Code(err) = %q, want %q (err=%v)", Code(err), CodeTooManyRequests, err)
	}
	if !errors.Is(err, ErrTooManyRequests) {
		t.Fatalf("errors.Is(err, ErrTooManyRequests) = false (err=%v)", err)
	}
	if res.Payload != "" {
		t.Fatalf("429 result payload = %q, want empty", res.Payload)
	}
	if got := RetryAfter(err); got != time.Second {
		t.Fatalf("RetryAfter(err) = %v, want 1s", got)
	}
	var se *Error
	if !errors.As(err, &se) || se.RetryAfterSeconds() != 1 {
		t.Fatalf("RetryAfterSeconds() = %d, want 1", se.RetryAfterSeconds())
	}
	if atomic.LoadInt32(&computed) != 0 {
		t.Fatalf("underlying query ran on the 429 path, want 0")
	}
	// The waiter must have actually waited the window, not failed instantly
	// (allow timer slop of a couple of poll intervals).
	if elapsed < cfg.Wait-2*cfg.Poll {
		t.Fatalf("429 returned after %v, want >= window %v", elapsed, cfg.Wait)
	}
}

// TestFlightSuggestSelfQuery is the acceptance: when the lock is held and the
// winner never publishes, the suggest()/locate() path self-queries once and
// returns a result (200) instead of 429, and does not publish to the result
// key (only the winner publishes).
func TestFlightSuggestSelfQuery(t *testing.T) {
	ctx := context.Background()
	s := newMemStore()
	f := NewFlight(s)
	l := New(s)

	state, token, err := l.Acquire(ctx, "search:flight:held2", time.Minute)
	if err != nil || state != Acquired || token == "" {
		t.Fatalf("setup acquire = (%v, %q, %v)", state, token, err)
	}

	var computed int32
	cfg := Config{
		LockKey:       "search:flight:held2",
		ResultKey:     "search:ids:held2",
		Wait:          30 * time.Millisecond,
		Poll:          5 * time.Millisecond,
		OverloadAs429: false, // suggest/locate: self-query, never 429
		Compute: func(ctx context.Context) (string, error) {
			atomic.AddInt32(&computed, 1)
			return `[{"mid":1,"id":7}]`, nil
		},
	}

	res, err := f.Do(ctx, cfg)
	if err != nil {
		t.Fatalf("suggest must not return 429 or any error: %v", err)
	}
	if res.Payload != `[{"mid":1,"id":7}]` {
		t.Fatalf("suggest payload = %q, want self-computed result", res.Payload)
	}
	if !res.Computed {
		t.Fatal("suggest must self-compute (Computed=true)")
	}
	if atomic.LoadInt32(&computed) != 1 {
		t.Fatalf("suggest computed %d times, want exactly 1", atomic.LoadInt32(&computed))
	}

	// The self-query must not publish to the result key (v11: only the winner
	// that actually holds a token writes it).
	if _, found, _ := s.Get(ctx, cfg.ResultKey); found {
		t.Fatal("self-computed suggest must not write the result key")
	}
}

// TestFlightDifferentWordsIndependent mirrors the v11 B case: a different word
// uses a different lock key, so it is not blocked by another word's holder and
// completes its own query.
func TestFlightDifferentWordsIndependent(t *testing.T) {
	ctx := context.Background()
	s := newMemStore()
	f := NewFlight(s)

	cfg := Config{
		OverloadAs429: true,
		Compute: func(ctx context.Context) (string, error) {
			return `[{"mid":1,"id":1}]`, nil
		},
	}

	// Word A's lock is held.
	l := New(s)
	if st, _, _ := l.Acquire(ctx, "search:flight:A", time.Minute); st != Acquired {
		t.Fatal("setup: failed to hold word A lock")
	}

	// Word B (different key) is not blocked.
	cfgB := cfg
	cfgB.LockKey = "search:flight:B"
	cfgB.ResultKey = "search:ids:B"
	resB, err := f.Do(ctx, cfgB)
	if err != nil {
		t.Fatalf("word B error = %v, want nil (independent lock)", err)
	}
	if !resB.Computed || resB.Payload != `[{"mid":1,"id":1}]` {
		t.Fatalf("word B result = (%+v), want a computed winner result", resB)
	}
}

// TestFlightWaiter429WhenLockReleasedWithoutResult covers the winner-error
// branch: the winner released the lock without publishing a result, so waiters
// exit promptly (on !IsLocked) rather than spinning the full window.
func TestFlightWaiter429WhenLockReleasedWithoutResult(t *testing.T) {
	ctx := context.Background()
	s := newMemStore()
	f := NewFlight(s)
	l := New(s)

	state, token, err := l.Acquire(ctx, "search:flight:err", time.Minute)
	if err != nil || state != Acquired {
		t.Fatalf("setup acquire = (%v, %v)", state, err)
	}

	cfg := Config{
		LockKey:       "search:flight:err",
		ResultKey:     "search:ids:err",
		Wait:          time.Second,
		Poll:          5 * time.Millisecond,
		OverloadAs429: true,
		Compute: func(ctx context.Context) (string, error) {
			return "", errors.New("winner failed")
		},
	}

	var wg sync.WaitGroup
	wg.Add(1)
	var res DoResult
	var callErr error
	go func() {
		defer wg.Done()
		res, callErr = f.Do(ctx, cfg)
	}()

	// Let the waiter commit to await (its Type saw "string"), then release the
	// lock WITHOUT writing any result.
	deadline := time.Now().Add(2 * time.Second)
	for s.typeCalls.Load() < 1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if s.typeCalls.Load() < 1 {
		t.Fatal("waiter never attempted the lock")
	}

	start := time.Now()
	if err := l.Release(ctx, "search:flight:err", token); err != nil {
		t.Fatalf("release error = %v", err)
	}
	wg.Wait()
	elapsed := time.Since(start)

	if Code(callErr) != CodeTooManyRequests {
		t.Fatalf("waiter Code(err) = %q, want %q (err=%v)", Code(callErr), CodeTooManyRequests, callErr)
	}
	if res.Payload != "" {
		t.Fatalf("waiter payload = %q, want empty", res.Payload)
	}
	// The waiter must exit on lock-release, not wait the full window.
	if elapsed >= cfg.Wait {
		t.Fatalf("waiter waited %v, want prompt exit on lock release (window %v)", elapsed, cfg.Wait)
	}
}

// failingStore decorates a Store to fail every operation, simulating Valkey
// being down.
type failingStore struct{ Store }

func (f failingStore) SetNX(context.Context, string, string, time.Duration) (bool, error) {
	return false, errors.New("valkey down")
}

// TestFlightStoreUnavailableSelfCompute covers the degrade path: when Valkey is
// unavailable, the caller computes directly (no wait, no 429), matching v11
// acquire() returning false.
func TestFlightStoreUnavailableSelfCompute(t *testing.T) {
	ctx := context.Background()
	f := NewFlight(failingStore{Store: newMemStore()})

	var computed int32
	cfg := Config{
		LockKey:       "search:flight:down",
		ResultKey:     "search:ids:down",
		OverloadAs429: true,
		Compute: func(ctx context.Context) (string, error) {
			atomic.AddInt32(&computed, 1)
			return `[{"mid":1,"id":9}]`, nil
		},
	}

	res, err := f.Do(ctx, cfg)
	if err != nil {
		t.Fatalf("Valkey-down search must not error: %v", err)
	}
	if !res.Computed || res.Payload != `[{"mid":1,"id":9}]` {
		t.Fatalf("Valkey-down result = (%+v), want self-computed", res)
	}
	if atomic.LoadInt32(&computed) != 1 {
		t.Fatalf("Valkey-down compute ran %d times, want 1", atomic.LoadInt32(&computed))
	}
}

// TestFlightNilComputeRejected guards the programmer-error input.
func TestFlightNilComputeRejected(t *testing.T) {
	f := NewFlight(newMemStore())
	if _, err := f.Do(context.Background(), Config{LockKey: "k", ResultKey: "r"}); err == nil {
		t.Fatal("Do with nil Compute must error")
	}
}

// ctxHonoringStore rejects post-cancel Set/CompareAndDelete, simulating a real
// go-redis client bound to the caller's request context.
type ctxHonoringStore struct{ Store }

func (s ctxHonoringStore) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.Store.Set(ctx, key, value, ttl)
}

func (s ctxHonoringStore) CompareAndDelete(ctx context.Context, key, expected string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return s.Store.CompareAndDelete(ctx, key, expected)
}

// TestFlightWinnerReleasesAndPublishesAfterContextCancel guards cleanup after a
// request is cancelled while the winner is still computing: the lock must be
// released and the result published on a detached context, otherwise the next
// requests would wait the full lock TTL and fail with 429.
func TestFlightWinnerReleasesAndPublishesAfterContextCancel(t *testing.T) {
	base := newMemStore()
	f := NewFlight(ctxHonoringStore{Store: base})
	ctx, cancel := context.WithCancel(context.Background())
	cfg := Config{
		LockKey:       "search:flight:cancel",
		ResultKey:     "search:ids:cancel",
		OverloadAs429: true,
		Compute: func(ctx context.Context) (string, error) {
			cancel()
			return `[{"mid":1,"id":5}]`, nil
		},
	}

	res, err := f.Do(ctx, cfg)
	if err != nil {
		t.Fatalf("Do() err = %v, want nil after successful compute", err)
	}
	if !res.Computed || res.Payload != `[{"mid":1,"id":5}]` {
		t.Fatalf("Do() result = %+v, want computed payload", res)
	}
	bg := context.Background()
	if New(base).IsLocked(bg, cfg.LockKey) {
		t.Fatal("lock still held after cancelled winner finished; deferred release was skipped")
	}
	if _, found, err := base.Get(bg, cfg.ResultKey); err != nil || !found {
		t.Fatalf("result key found=%v err=%v, want published even when ctx was cancelled", found, err)
	}
}

// publishDuringGetStore simulates the await race: the first result-key Get
// misses, then the winner publishes and releases before the lock check.
type publishDuringGetStore struct {
	*memStore
	resultKey string
	payload   string
	fired     bool
}

func (s *publishDuringGetStore) Get(ctx context.Context, key string) (string, bool, error) {
	if key == s.resultKey && !s.fired {
		s.fired = true
		_ = s.memStore.Set(ctx, s.resultKey, s.payload, time.Minute)
		_, _ = s.memStore.Del(ctx, "search:flight:recheck")
		return "", false, nil
	}
	return s.memStore.Get(ctx, key)
}

// TestFlightWaiterRechecksResultWhenLockDisappears covers the race where the
// winner publishes and releases between the waiter's Get miss and IsLocked
// check: the waiter must re-read the result instead of returning a spurious 429.
func TestFlightWaiterRechecksResultWhenLockDisappears(t *testing.T) {
	base := newMemStore()
	store := &publishDuringGetStore{memStore: base, resultKey: "search:ids:recheck", payload: `[{"mid":1,"id":8}]`}
	f := NewFlight(store)

	if st, _, err := New(base).Acquire(context.Background(), "search:flight:recheck", time.Minute); err != nil || st != Acquired {
		t.Fatalf("setup acquire = (%v, %v)", st, err)
	}

	var computed int32
	cfg := Config{
		LockKey:       "search:flight:recheck",
		ResultKey:     "search:ids:recheck",
		Wait:          100 * time.Millisecond,
		Poll:          5 * time.Millisecond,
		OverloadAs429: true,
		Compute: func(ctx context.Context) (string, error) {
			atomic.AddInt32(&computed, 1)
			return `[]`, nil
		},
	}
	res, err := f.Do(context.Background(), cfg)
	if err != nil {
		t.Fatalf("waiter returned error %v, want winner result after recheck", err)
	}
	if res.Computed || res.Payload != store.payload {
		t.Fatalf("waiter result = %+v, want reused payload %q", res, store.payload)
	}
	if atomic.LoadInt32(&computed) != 0 {
		t.Fatalf("waiter computed %d times, want 0", atomic.LoadInt32(&computed))
	}
}
