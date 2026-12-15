package singleflight

import (
	"context"
	"errors"
	"time"
)

// CodeTooManyRequests is the v11 ErrorCode::TooManyRequests machine string,
// mapped by the HTTP adapter to 429 with a Retry-After header.
const CodeTooManyRequests = "too_many_requests"

// Error is a structured single-flight failure. Code is the v11 machine string
// so the HTTP adapter maps it 1:1 (too_many_requests -> 429). RetryAfter is
// the Retry-After header value (the wait window) for the overload case and is
// zero for any other code.
type Error struct {
	Code       string
	RetryAfter time.Duration
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	return "singleflight: " + e.Code
}

// Is reports whether target is an Error with the same machine code, so
// errors.Is(err, ErrTooManyRequests) matches regardless of the per-call
// RetryAfter value.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t != nil && e != nil && t.Code != "" && t.Code == e.Code
}

// RetryAfterSeconds returns the Retry-After header value in whole seconds,
// mirroring v11 `(int) SEARCH_FLIGHT_WAIT_SECONDS` (truncation toward zero).
func (e *Error) RetryAfterSeconds() int {
	if e == nil {
		return 0
	}
	return int(e.RetryAfter / time.Second)
}

// ErrTooManyRequests is the sentinel for the 429 overload, comparable via
// errors.Is with any per-call Error carrying CodeTooManyRequests.
var ErrTooManyRequests = &Error{Code: CodeTooManyRequests}

// Code returns the v11 machine code of err, or "" when err is not a
// singleflight Error (possibly wrapped). It is the cheap assertion hook for
// tests and HTTP adapters.
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// RetryAfter returns the Retry-After duration carried by err, or 0 when err is
// not a singleflight Error carrying one.
func RetryAfter(err error) time.Duration {
	var e *Error
	if errors.As(err, &e) {
		return e.RetryAfter
	}
	return 0
}

// Config is the per-call configuration for Flight.Do. The zero values fall
// back to the v11 defaults (see applyDefaults).
type Config struct {
	// LockKey is the fully-prefixed lock key (v11 SEARCH_FLIGHT_LOCK_PREFIX +
	// searchKey). It is a fixed runtime signal key, not a domain-cache key.
	LockKey string
	// ResultKey is the fully-prefixed key where the winner publishes the
	// serialized result for waiters to read (v11 cacheKey make 'search' ids:).
	ResultKey string

	// LockTTL is the lock fallback TTL (SET NX EX). Zero -> DefaultLockTTL.
	LockTTL time.Duration
	// ResultTTL is the winner's published result TTL. Zero -> DefaultResultTTL.
	ResultTTL time.Duration
	// Wait is the waiter's poll window. Zero -> DefaultWait.
	Wait time.Duration
	// Poll is the await poll interval. Zero -> DefaultPoll.
	Poll time.Duration
	// RetryAfter is the Retry-After value surfaced on the 429 overload. Zero
	// -> Wait (mirroring v11's Retry-After = SEARCH_FLIGHT_WAIT_SECONDS).
	RetryAfter time.Duration

	// OverloadAs429 selects the wait-timeout behaviour. true (search, the
	// default) rejects with ErrTooManyRequests; false (suggest/locate) makes
	// the caller self-query once instead of throwing 429.
	OverloadAs429 bool

	// Compute is the underlying expensive query (Meili / seven-table UNION).
	// It returns the serialized result payload: the exact string the winner
	// publishes to ResultKey for waiters, and the payload Flight returns.
	Compute func(ctx context.Context) (string, error)
}

// applyDefaults fills zero-valued durations with the v11 defaults. Compute must
// be supplied by the caller; a nil Compute is a programming error that Do
// rejects up front.
func (c *Config) applyDefaults() {
	if c.LockTTL <= 0 {
		c.LockTTL = DefaultLockTTL
	}
	if c.ResultTTL <= 0 {
		c.ResultTTL = DefaultResultTTL
	}
	if c.Wait <= 0 {
		c.Wait = DefaultWait
	}
	if c.Poll <= 0 {
		c.Poll = DefaultPoll
	}
	if c.RetryAfter <= 0 {
		c.RetryAfter = c.Wait
	}
}

// DoResult is the outcome of one Flight.Do call.
type DoResult struct {
	// Payload is the serialized result: the winner's own result (also written
	// to ResultKey), a waiter's awaited copy of the winner's result, or a
	// self-computed result when a waiter timed out with OverloadAs429=false.
	Payload string
	// Computed reports whether this call ran the underlying query itself. It
	// is true for a winner and for a waiter that self-computed after a winner
	// failure/timeout with OverloadAs429=false, and false for a waiter that
	// reused the winner's result. It is the assertion hook for "the underlying
	// data source is queried exactly once across N concurrent cold queries".
	Computed bool
}

// Flight orchestrates one single-flight execution over a Lock and a result
// key, mirroring SearchService::resolveOrderedIds issue #1849.
type Flight struct {
	store Store
	lock  *Lock
}

// NewFlight returns a Flight backed by store (its own Lock wraps the same
// store).
func NewFlight(store Store) *Flight {
	return &Flight{store: store, lock: New(store)}
}

// Do runs cfg.Compute under the single-flight lock.
//
//   - Winner (acquired the lock): computes, publishes the payload to ResultKey,
//     then releases. A Compute error propagates and the lock is still released.
//   - Waiter (another holder): polls ResultKey (await). When it sees the
//     winner's payload it returns it without computing. When the lock
//     disappears without a result (winner errored) or the wait window elapses:
//     OverloadAs429=true -> ErrTooManyRequests (with RetryAfter);
//     OverloadAs429=false -> self-compute once (no error, Computed=true).
//   - Unavailable (Valkey down / dirty key): self-compute directly without
//     waiting and without publishing to ResultKey (a Valkey failure must not
//     turn every request into a 429 or a 5-second stall).
func (f *Flight) Do(ctx context.Context, cfg Config) (DoResult, error) {
	if cfg.Compute == nil {
		return DoResult{}, errors.New("singleflight: Config.Compute is nil")
	}
	cfg.applyDefaults()

	state, token, _ := f.lock.Acquire(ctx, cfg.LockKey, cfg.LockTTL)
	switch state {
	case Acquired:
		return f.runWinner(ctx, cfg, token)
	case HeldByOther:
		return f.runWaiter(ctx, cfg)
	default: // Unavailable
		return f.selfCompute(ctx, cfg)
	}
}

// runWinner computes, publishes the result, then releases (the deferred
// release runs after the result write, so waiters always observe the result
// before the lock disappears).
func (f *Flight) runWinner(ctx context.Context, cfg Config, token string) (DoResult, error) {
	defer func() {
		// Release is cleanup: a request-cancelled ctx must not skip it,
		// otherwise the lock lingers for the whole fallback TTL and makes
		// every following request wait and fail with 429.
		rctx, cancel := detachedContext(ctx)
		defer cancel()
		_ = f.lock.Release(rctx, cfg.LockKey, token)
	}()

	payload, err := cfg.Compute(ctx)
	if err != nil {
		return DoResult{}, err
	}

	// Publish before the deferred release. A write failure is non-fatal: the
	// winner already has the answer and waiters will fall back to self-compute
	// (or 429) exactly as v11's "write failure -> miss" degradation. Use a
	// detached context so a cancellation racing with a successful compute does
	// not drop the result the waiters are polling for.
	pctx, cancel := detachedContext(ctx)
	_ = f.store.Set(pctx, cfg.ResultKey, payload, cfg.ResultTTL)
	cancel()
	return DoResult{Payload: payload, Computed: true}, nil
}

// detachedContext returns a copy of ctx that is not cancelled with it, bounded
// by a short timeout, for post-compute cleanup (result publish and lock
// release) on the shared Valkey store.
func detachedContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
}

// runWaiter polls the winner's published result; on timeout/winner-failure it
// either overloads (429) or self-computes, per OverloadAs429.
func (f *Flight) runWaiter(ctx context.Context, cfg Config) (DoResult, error) {
	payload, found := f.await(ctx, cfg)
	if found {
		return DoResult{Payload: payload, Computed: false}, nil
	}
	if cfg.OverloadAs429 {
		return DoResult{}, &Error{Code: CodeTooManyRequests, RetryAfter: cfg.RetryAfter}
	}
	return f.selfCompute(ctx, cfg)
}

// selfCompute computes once without holding the lock and without publishing to
// the result key (v11: only the winner, whose acquire returned a token,
// publishes; a Valkey-unavailable or waiter self-query does not).
func (f *Flight) selfCompute(ctx context.Context, cfg Config) (DoResult, error) {
	payload, err := cfg.Compute(ctx)
	if err != nil {
		return DoResult{}, err
	}
	return DoResult{Payload: payload, Computed: true}, nil
}

// await polls ResultKey until it holds a value, the lock disappears (winner
// finished without publishing — e.g. it errored), or the wait window elapses.
// It returns the published payload and whether one was found.
func (f *Flight) await(ctx context.Context, cfg Config) (string, bool) {
	deadline := time.Now().Add(cfg.Wait)
	for {
		sleep(ctx, cfg.Poll)

		payload, found, err := f.store.Get(ctx, cfg.ResultKey)
		if err == nil && found {
			return payload, true
		}

		// Lock gone with no result: the winner errored; stop waiting (v11
		// await returns null on !isLocked). A Valkey failure makes IsLocked
		// false, so this also exits quickly instead of spinning.
		if !f.lock.IsLocked(ctx, cfg.LockKey) {
			// Close the race where the winner published the result and
			// released the lock between the Get above and this IsLocked
			// check: re-read the result once before treating it as a
			// winner failure, otherwise a successful winner would still
			// cause spurious 429/self-compute.
			payload, found, err := f.store.Get(ctx, cfg.ResultKey)
			if err == nil && found {
				return payload, true
			}
			return "", false
		}
		if !time.Now().Before(deadline) {
			return "", false
		}
	}
}

// sleep blocks for d or until ctx is cancelled, whichever comes first. It is
// the await poll interval, made context-aware so a cancelled request does not
// hold a goroutine for the whole window.
func sleep(ctx context.Context, d time.Duration) {
	if d <= 0 {
		return
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
