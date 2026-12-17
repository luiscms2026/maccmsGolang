package quota

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// memoryStore is a Store backed by a map, reproducing the exact INCR +
// first-hit EXPIRE semantics (the first INCR sets the TTL; later INCRs keep the
// original TTL). It records INCR order and allows per-key error injection so the
// ordering (rate-limit before quota) and failure branches (fail-closed vs
// propagate) are observable.
type memoryStore struct {
	mu       sync.Mutex
	counts   map[string]int64
	ttls     map[string]time.Duration
	incrKeys []string
	incrErr  map[string]error
	peekErr  error
	ttlErr   error
}

func newMemoryStore() *memoryStore {
	return &memoryStore{
		counts:  make(map[string]int64),
		ttls:    make(map[string]time.Duration),
		incrErr: make(map[string]error),
	}
}

func (m *memoryStore) IncrementFixedWindow(_ context.Context, key string, ttl time.Duration) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.incrKeys = append(m.incrKeys, key)
	if err, ok := m.incrErr[key]; ok {
		return 0, err
	}
	m.counts[key]++
	if m.counts[key] == 1 {
		m.ttls[key] = ttl
	}
	return m.counts[key], nil
}

func (m *memoryStore) Peek(_ context.Context, key string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.peekErr != nil {
		return 0, m.peekErr
	}
	return m.counts[key], nil
}

func (m *memoryStore) TTL(_ context.Context, key string) (time.Duration, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ttlErr != nil {
		return 0, m.ttlErr
	}
	return m.ttls[key], nil
}

// snapshot returns the recorded counters, INCR order and TTLs for assertions.
func (m *memoryStore) snapshot() (incrKeys []string, counts map[string]int64, ttls map[string]time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	incrKeys = append([]string(nil), m.incrKeys...)
	counts = make(map[string]int64, len(m.counts))
	for k, v := range m.counts {
		counts[k] = v
	}
	ttls = make(map[string]time.Duration, len(m.ttls))
	for k, v := range m.ttls {
		ttls[k] = v
	}
	return incrKeys, counts, ttls
}

// mapArchive is an in-memory ArchiveReader for the past-day fallback tests: a
// fixed (appID, ymd) → UsageSnapshot map with an optional injected error.
type mapArchive struct {
	mu   sync.Mutex
	vals map[usageKey]UsageSnapshot
	err  error
}

type usageKey struct {
	appID uint64
	ymd   int
}

func newMapArchive() *mapArchive {
	return &mapArchive{vals: make(map[usageKey]UsageSnapshot)}
}

func (a *mapArchive) set(appID uint64, ymd int, s UsageSnapshot) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.vals[usageKey{appID: appID, ymd: ymd}] = s
}

func (a *mapArchive) Find(_ context.Context, appID uint64, ymd int) (*UsageSnapshot, bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.err != nil {
		return nil, false, a.err
	}
	s, ok := a.vals[usageKey{appID: appID, ymd: ymd}]
	if !ok {
		return nil, false, nil
	}
	return &s, true, nil
}

// shanghai returns a time in the fixed Asia/Shanghai zone (the service's day
// boundary), so injected clocks drive the Ymd deterministically.
func shanghai(y int, mo time.Month, d, h, mi, s int) time.Time {
	return time.Date(y, mo, d, h, mi, s, 0, siteLocation)
}

func fixedClock(y int, mo time.Month, d, h, mi, s int) func() time.Time {
	return func() time.Time { return shanghai(y, mo, d, h, mi, s) }
}

const testAppID uint64 = 42

func quotaKey(identity string) string { return counterKey(DomainQuota, identity) }
func rejectedKey(identity string) string {
	return counterKey(DomainRejected, identity)
}
func rateKey(identity string) string { return counterKey(DomainRateLimit, identity) }

func newService(t *testing.T, clock func() time.Time, store Store) (*OpenApiQuotaService, *memoryStore) {
	t.Helper()
	var ms *memoryStore
	if store == nil {
		ms = newMemoryStore()
		store = ms
	} else {
		ms = store.(*memoryStore)
	}
	svc := New(store, WithClock(clock))
	return svc, ms
}

func TestAssertWithinLimitsQuotaExceededAfterFive(t *testing.T) {
	ctx := context.Background()
	svc, ms := newService(t, fixedClock(2026, 9, 20, 12, 0, 0), nil)

	for i := 0; i < 5; i++ {
		if err := svc.AssertWithinLimits(ctx, testAppID, 5, 1000, 60); err != nil {
			t.Fatalf("call %d = %v, want nil", i+1, err)
		}
	}
	err := svc.AssertWithinLimits(ctx, testAppID, 5, 1000, 60)
	if !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("6th call = %v, want ErrQuotaExceeded", err)
	}
	if Code(err) != CodeQuotaExceeded || HTTPStatus(err) != http.StatusTooManyRequests {
		t.Fatalf("code/status = %q/%d, want %q/429", Code(err), HTTPStatus(err), CodeQuotaExceeded)
	}

	// used counts the over-limit attempt itself (6), rejected counts it (1).
	snap, err := svc.UsageOn(ctx, testAppID, 20260920)
	if err != nil {
		t.Fatalf("UsageOn = %v", err)
	}
	if snap.Used != 6 || snap.Rejected != 1 {
		t.Fatalf("usage = %+v, want used=6 rejected=1", snap)
	}
	if snap.Date != "20260920" {
		t.Fatalf("date = %q, want 20260920", snap.Date)
	}

	// The quota counters were INCRed exactly 6 + 1 times, under the two domains.
	_, counts, _ := ms.snapshot()
	if got := counts[quotaKey(strconv.Itoa(int(testAppID))+":20260920")]; got != 6 {
		t.Fatalf("quota used = %d, want 6", got)
	}
	if got := counts[rejectedKey(strconv.Itoa(int(testAppID))+":20260920")]; got != 1 {
		t.Fatalf("quota rejected = %d, want 1", got)
	}
}

func TestAssertWithinLimitsRateLimitedNotCountedInQuota(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(t, fixedClock(2026, 9, 20, 12, 0, 0), nil)

	// rateMax=2: first two pass and count quota; the third is rate-limited and
	// must NOT touch the quota counter.
	for i := 0; i < 2; i++ {
		if err := svc.AssertWithinLimits(ctx, testAppID, 5, 2, 60); err != nil {
			t.Fatalf("call %d = %v, want nil", i+1, err)
		}
	}
	err := svc.AssertWithinLimits(ctx, testAppID, 5, 2, 60)
	var rl *RateLimitError
	if !errors.As(err, &rl) {
		t.Fatalf("3rd call = %v, want *RateLimitError", err)
	}
	if Code(err) != CodeTooManyRequests || HTTPStatus(err) != http.StatusTooManyRequests {
		t.Fatalf("code/status = %q/%d, want %q/429", Code(err), HTTPStatus(err), CodeTooManyRequests)
	}
	if rl.RetryAfter <= 0 {
		t.Fatalf("RetryAfter = %v, want > 0", rl.RetryAfter)
	}

	snap, err := svc.UsageOn(ctx, testAppID, 20260920)
	if err != nil {
		t.Fatalf("UsageOn = %v", err)
	}
	if snap.Used != 2 || snap.Rejected != 0 {
		t.Fatalf("usage = %+v, want used=2 rejected=0 (rate-limit rejection not counted)", snap)
	}
}

func TestAssertWithinLimitsDailyQuotaZeroUnlimited(t *testing.T) {
	ctx := context.Background()
	svc, ms := newService(t, fixedClock(2026, 9, 20, 12, 0, 0), nil)

	for i := 0; i < 10; i++ {
		if err := svc.AssertWithinLimits(ctx, testAppID, 0, 1000, 60); err != nil {
			t.Fatalf("call %d = %v, want nil (unlimited)", i+1, err)
		}
	}

	snap, err := svc.UsageOn(ctx, testAppID, 20260920)
	if err != nil {
		t.Fatalf("UsageOn = %v", err)
	}
	if snap.Used != 0 || snap.Rejected != 0 {
		t.Fatalf("usage = %+v, want 0/0 (daily_quota=0 skips quota entirely)", snap)
	}

	// No quota counter was ever INCRed (only the rate-limit counter).
	incrKeys, _, _ := ms.snapshot()
	for _, k := range incrKeys {
		if strings.HasPrefix(k, "ratelimit:openapi_quota") {
			t.Fatalf("quota counter INCRed (%q) for unlimited app", k)
		}
	}
}

func TestAssertWithinLimitsOrderRateLimitFirst(t *testing.T) {
	ctx := context.Background()
	svc, ms := newService(t, fixedClock(2026, 9, 20, 12, 0, 0), nil)

	// rateMax=1 AND daily_quota=1: the second call would exceed both. It must
	// be rejected by the rate limiter (which runs first) and leave the quota
	// counter untouched at 1.
	if err := svc.AssertWithinLimits(ctx, testAppID, 1, 1, 60); err != nil {
		t.Fatalf("call 1 = %v, want nil", err)
	}
	err := svc.AssertWithinLimits(ctx, testAppID, 1, 1, 60)
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("call 2 = %v, want ErrRateLimited (rate limit runs first)", err)
	}

	incrKeys, counts, _ := ms.snapshot()
	// The last INCR is the rate-limit counter, never the quota counter.
	if len(incrKeys) != 3 {
		t.Fatalf("incr calls = %d, want 3 (rate-limit ×2 + quota ×1)", len(incrKeys))
	}
	if !strings.HasPrefix(incrKeys[len(incrKeys)-1], "ratelimit:openapi_call") {
		t.Fatalf("last INCR = %q, want the rate-limit counter", incrKeys[len(incrKeys)-1])
	}
	if got := counts[quotaKey(strconv.Itoa(int(testAppID))+":20260920")]; got != 1 {
		t.Fatalf("quota used = %d, want 1 (rate-limit rejection not counted)", got)
	}
}

func TestAssertWithinLimitsNoLimitConfigsSkipStore(t *testing.T) {
	ctx := context.Background()
	svc, ms := newService(t, fixedClock(2026, 9, 20, 12, 0, 0), nil)

	if err := svc.AssertWithinLimits(ctx, testAppID, 0, 0, 0); err != nil {
		t.Fatalf("AssertWithinLimits(0,0,0) = %v, want nil", err)
	}
	incrKeys, _, _ := ms.snapshot()
	if len(incrKeys) != 0 {
		t.Fatalf("incr calls = %d, want 0 (no-limit configs short-circuit)", len(incrKeys))
	}
}

func TestAssertWithinLimitsRateLimitFailClosed(t *testing.T) {
	ctx := context.Background()
	svc, ms := newService(t, fixedClock(2026, 9, 20, 12, 0, 0), nil)
	ms.incrErr[rateKey(strconv.Itoa(int(testAppID)))] = errors.New("valkey unavailable")

	err := svc.AssertWithinLimits(ctx, testAppID, 5, 100, 60)
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("AssertWithinLimits = %v, want ErrRateLimited (fail-closed)", err)
	}
	if got := RetryAfter(err); got != 60*time.Second {
		t.Fatalf("RetryAfter = %v, want 60s (whole window fallback)", got)
	}
	if Code(err) != CodeTooManyRequests || HTTPStatus(err) != http.StatusTooManyRequests {
		t.Fatalf("code/status = %q/%d, want %q/429", Code(err), HTTPStatus(err), CodeTooManyRequests)
	}
}

func TestAssertWithinLimitsQuotaIncrErrorPropagates(t *testing.T) {
	ctx := context.Background()
	svc, ms := newService(t, fixedClock(2026, 9, 20, 12, 0, 0), nil)
	sentinel := errors.New("valkey connection reset")
	ms.incrErr[quotaKey(strconv.Itoa(int(testAppID))+":20260920")] = sentinel

	err := svc.AssertWithinLimits(ctx, testAppID, 5, 1000, 60)
	if !errors.Is(err, sentinel) {
		t.Fatalf("AssertWithinLimits = %v, want the raw quota Store error (no downgrade)", err)
	}
	if Code(err) != "" || HTTPStatus(err) != http.StatusInternalServerError {
		t.Fatalf("code/status = %q/%d, want \"\"/500", Code(err), HTTPStatus(err))
	}
}

func TestAssertWithinLimitsRejectedIncrErrorPropagates(t *testing.T) {
	ctx := context.Background()
	svc, ms := newService(t, fixedClock(2026, 9, 20, 12, 0, 0), nil)
	// daily_quota=1: call 1 passes (quota 1), call 2 exceeds and must INCR the
	// rejected counter — which we make fail.
	if err := svc.AssertWithinLimits(ctx, testAppID, 1, 1000, 60); err != nil {
		t.Fatalf("call 1 = %v, want nil", err)
	}
	sentinel := errors.New("valkey write failed")
	ms.incrErr[rejectedKey(strconv.Itoa(int(testAppID))+":20260920")] = sentinel

	err := svc.AssertWithinLimits(ctx, testAppID, 1, 1000, 60)
	if !errors.Is(err, sentinel) {
		t.Fatalf("call 2 = %v, want the raw rejected-INCR error", err)
	}
}

func TestUsageOnAbsentDayReadsZero(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(t, fixedClock(2026, 9, 20, 12, 0, 0), nil)

	snap, err := svc.UsageOn(ctx, testAppID, 20260919)
	if err != nil {
		t.Fatalf("UsageOn = %v", err)
	}
	if snap.Used != 0 || snap.Rejected != 0 {
		t.Fatalf("usage = %+v, want 0/0 for a never-counted day", snap)
	}
}

func TestUsageOnPeekErrorPropagates(t *testing.T) {
	ctx := context.Background()
	svc, ms := newService(t, fixedClock(2026, 9, 20, 12, 0, 0), nil)
	sentinel := errors.New("valkey read failed")
	ms.peekErr = sentinel

	if _, err := svc.UsageOn(ctx, testAppID, 20260920); !errors.Is(err, sentinel) {
		t.Fatalf("UsageOn = %v, want the peek error", err)
	}
}

func TestUsageReportDaysAndValidation(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(t, fixedClock(2026, 9, 20, 12, 0, 0), nil)

	// Bounds: 0, negative and >max are rejected with validation_failed.
	for _, days := range []int{0, -1, 91} {
		_, err := svc.UsageReport(ctx, testAppID, days)
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("UsageReport(days=%d) = %v, want ErrValidationFailed", days, err)
		}
		if Code(err) != CodeValidationFailed || HTTPStatus(err) != http.StatusUnprocessableEntity {
			t.Fatalf("days=%d code/status = %q/%d, want %q/422", days, Code(err), HTTPStatus(err), CodeValidationFailed)
		}
	}

	// Valid bounds produce items without error.
	if items, err := svc.UsageReport(ctx, testAppID, 1); err != nil || len(items) != 1 {
		t.Fatalf("UsageReport(1) = %d items, %v; want 1, nil", len(items), err)
	}
	if items, err := svc.UsageReport(ctx, testAppID, 90); err != nil || len(items) != 90 {
		t.Fatalf("UsageReport(90) = %d items, %v; want 90, nil", len(items), err)
	}
}

func TestUsageReportNewestFirst(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(t, fixedClock(2026, 9, 20, 12, 0, 0), nil)

	// Two quota calls today (20260920); one rejected? daily_quota=1 → second
	// exceeds and is rejected.
	if err := svc.AssertWithinLimits(ctx, testAppID, 1, 1000, 60); err != nil {
		t.Fatalf("call 1 = %v", err)
	}
	if err := svc.AssertWithinLimits(ctx, testAppID, 1, 1000, 60); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("call 2 = %v, want ErrQuotaExceeded", err)
	}

	items, err := svc.UsageReport(ctx, testAppID, 3)
	if err != nil {
		t.Fatalf("UsageReport = %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("items = %d, want 3", len(items))
	}
	if items[0].Date != "20260920" {
		t.Fatalf("items[0].Date = %q, want today 20260920", items[0].Date)
	}
	if items[0].Used != 2 || items[0].Rejected != 1 {
		t.Fatalf("items[0] = %+v, want used=2 rejected=1", items[0])
	}
	if items[1].Date != "20260919" || items[2].Date != "20260918" {
		t.Fatalf("dates = %q,%q, want 20260919,20260918 (newest first)", items[1].Date, items[2].Date)
	}
}

// TestUsageReportArchiveFallback locks the P1-2 fix (v11
// usageOnWithArchiveFallback): today is always live Valkey; past days read the
// open_app_quota_daily archive first and only fall back to the live peek when no
// row is archived.
func TestUsageReportArchiveFallback(t *testing.T) {
	ctx := context.Background()
	clock := fixedClock(2026, 9, 20, 12, 0, 0)
	ms := newMemoryStore()
	svc := New(ms, WithClock(clock))

	// Live counters: today (20260920) has used=2/rejected=1; yesterday
	// (20260919) live peek would read 0/0 because Valkey has expired/never
	// counted it, but the archive holds 5/2 for that day.
	if err := svc.AssertWithinLimits(ctx, testAppID, 1, 1000, 60); err != nil {
		t.Fatalf("call 1 = %v", err)
	}
	if err := svc.AssertWithinLimits(ctx, testAppID, 1, 1000, 60); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("call 2 = %v", err)
	}

	arch := newMapArchive()
	arch.set(testAppID, 20260919, UsageSnapshot{Date: "20260919", Used: 5, Rejected: 2})
	// 20260918 archived too.
	arch.set(testAppID, 20260918, UsageSnapshot{Date: "20260918", Used: 9, Rejected: 0})
	svc.archive = arch

	items, err := svc.UsageReport(ctx, testAppID, 3)
	if err != nil {
		t.Fatalf("UsageReport = %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("items = %d, want 3", len(items))
	}
	// Today: live Valkey (2/1), never the archive.
	if items[0].Used != 2 || items[0].Rejected != 1 {
		t.Fatalf("items[0] (today) = %+v, want live 2/1", items[0])
	}
	// Yesterday: archive wins over the empty live peek.
	if items[1].Used != 5 || items[1].Rejected != 2 {
		t.Fatalf("items[1] (yesterday) = %+v, want archived 5/2", items[1])
	}
	// Day before: archive 9/0.
	if items[2].Used != 9 || items[2].Rejected != 0 {
		t.Fatalf("items[2] = %+v, want archived 9/0", items[2])
	}
}

// TestUsageReportArchiveFallbackToLiveWhenNotArchived verifies the fall-back:
// a past day with no archive row reads the live peek (not an error, not 0).
func TestUsageReportArchiveFallbackToLiveWhenNotArchived(t *testing.T) {
	ctx := context.Background()
	clock := fixedClock(2026, 9, 20, 12, 0, 0)
	ms := newMemoryStore()
	svc := New(ms, WithClock(clock), WithArchive(newMapArchive()))

	// Seed live usage for yesterday (20260919) directly via the store so the
	// archive miss must fall back to it.
	ms.counts[quotaKey(strconv.Itoa(int(testAppID))+":20260919")] = 3
	ms.counts[rejectedKey(strconv.Itoa(int(testAppID))+":20260919")] = 1

	items, err := svc.UsageReport(ctx, testAppID, 2)
	if err != nil {
		t.Fatalf("UsageReport = %v", err)
	}
	if items[1].Date != "20260919" || items[1].Used != 3 || items[1].Rejected != 1 {
		t.Fatalf("items[1] = %+v, want live 3/1 (archive miss falls back to live)", items[1])
	}
}

// TestUsageReportArchiveReadErrorPropagates verifies a DB outage is not masked
// by a live-peek fallback (v11 lets the Db::find exception surface).
func TestUsageReportArchiveReadErrorPropagates(t *testing.T) {
	ctx := context.Background()
	ms := newMemoryStore()
	arch := newMapArchive()
	arch.err = errors.New("db connection reset")
	svc := New(ms, WithClock(fixedClock(2026, 9, 20, 12, 0, 0)), WithArchive(arch))

	// Two days → offset 1 (yesterday) consults the archive, which errors.
	_, err := svc.UsageReport(ctx, testAppID, 2)
	if !errors.Is(err, arch.err) {
		t.Fatalf("UsageReport = %v, want the archive read error", err)
	}
}

func TestDayBoundaryResetsCounter(t *testing.T) {
	ctx := context.Background()
	// A mutable clock lets us cross midnight without sleeping.
	now := shanghai(2026, 9, 20, 23, 59, 59)
	svc, _ := newService(t, func() time.Time { return now }, nil)

	if err := svc.AssertWithinLimits(ctx, testAppID, 5, 1000, 60); err != nil {
		t.Fatalf("day 1 call = %v", err)
	}
	snap, err := svc.UsageOn(ctx, testAppID, 20260920)
	if err != nil {
		t.Fatalf("UsageOn(20260920) = %v", err)
	}
	if snap.Used != 1 {
		t.Fatalf("day 1 used = %d, want 1", snap.Used)
	}

	// Cross into the next natural day (Asia/Shanghai).
	now = shanghai(2026, 9, 21, 0, 0, 1)
	if err := svc.AssertWithinLimits(ctx, testAppID, 5, 1000, 60); err != nil {
		t.Fatalf("day 2 call = %v", err)
	}
	snap, err = svc.UsageOn(ctx, testAppID, 20260921)
	if err != nil {
		t.Fatalf("UsageOn(20260921) = %v", err)
	}
	if snap.Used != 1 {
		t.Fatalf("day 2 used = %d, want 1 (new day key)", snap.Used)
	}
	// Day 1 is untouched.
	snap, err = svc.UsageOn(ctx, testAppID, 20260920)
	if err != nil {
		t.Fatalf("UsageOn(20260920) = %v", err)
	}
	if snap.Used != 1 {
		t.Fatalf("day 1 used after day 2 = %d, want 1", snap.Used)
	}
}

func TestRateLimitRetryAfterUsesRemainingTTL(t *testing.T) {
	ctx := context.Background()
	svc, ms := newService(t, fixedClock(2026, 9, 20, 12, 0, 0), nil)

	// windowSec=60, rateMax=1: first passes, second is over the window.
	if err := svc.AssertWithinLimits(ctx, testAppID, 5, 1, 60); err != nil {
		t.Fatalf("call 1 = %v", err)
	}
	err := svc.AssertWithinLimits(ctx, testAppID, 5, 1, 60)
	var rl *RateLimitError
	if !errors.As(err, &rl) {
		t.Fatalf("call 2 = %v, want *RateLimitError", err)
	}
	// The memory store records the whole 60s window on the first INCR and never
	// resets it, so the remaining TTL is the full window.
	if rl.RetryAfter != 60*time.Second {
		t.Fatalf("RetryAfter = %v, want 60s", rl.RetryAfter)
	}

	// A TTL read failure falls back to the whole window, never a zero/negative.
	ms.ttlErr = errors.New("ttl read failed")
	err = svc.AssertWithinLimits(ctx, testAppID, 5, 1, 60)
	if !errors.As(err, &rl) || rl.RetryAfter != 60*time.Second {
		t.Fatalf("call 3 with ttl failure = %v (%v), want RetryAfter 60s fallback", err, rl)
	}
}

func TestFixedWindowTTLSetOnce(t *testing.T) {
	ctx := context.Background()
	svc, ms := newService(t, fixedClock(2026, 9, 20, 12, 0, 0), nil)

	// Three quota INCRs on the same key: the TTL is set by the first hit and
	// never reset by later hits (single INCR + first-hit EXPIRE semantics).
	for i := 0; i < 3; i++ {
		if err := svc.AssertWithinLimits(ctx, testAppID, 10, 1000, 60); err != nil {
			t.Fatalf("call %d = %v", i+1, err)
		}
	}
	_, _, ttls := ms.snapshot()
	qk := quotaKey(strconv.Itoa(int(testAppID)) + ":20260920")
	if got := ttls[qk]; got != QuotaKeyTTL {
		t.Fatalf("quota key TTL = %v, want %v (set once on first INCR)", got, QuotaKeyTTL)
	}
}

// TestLuaScriptIsSingleIncrWithFirstExpire locks the spec §A3「单条 Lua INCR +
// 首次 EXPIRE 固定窗口」at the script level: the production script must be one
// INCR guarded by a count==1 EXPIRE (no read-then-write GET).
func TestLuaScriptIsSingleIncrWithFirstExpire(t *testing.T) {
	s := incrFixedWindowLua
	if !strings.Contains(s, "redis.call('INCR'") {
		t.Fatalf("script must INCR: %q", s)
	}
	if !strings.Contains(s, "redis.call('EXPIRE'") {
		t.Fatalf("script must EXPIRE: %q", s)
	}
	if !strings.Contains(s, "count == 1") {
		t.Fatalf("script must EXPIRE only on the first hit (count == 1): %q", s)
	}
	if strings.Contains(s, "GET") {
		t.Fatalf("script must not GET (no read-then-write): %q", s)
	}
}

func TestCodeAndHTTPStatusAndRetryAfter(t *testing.T) {
	cases := []struct {
		name      string
		err       error
		code      string
		status    int
		retryZero bool
	}{
		{"quota_exceeded", ErrQuotaExceeded, CodeQuotaExceeded, http.StatusTooManyRequests, true},
		{"rate_limited", &RateLimitError{RetryAfter: 3 * time.Second}, CodeTooManyRequests, http.StatusTooManyRequests, false},
		{"rate_limited_sentinel", ErrRateLimited, CodeTooManyRequests, http.StatusTooManyRequests, true},
		{"validation", ErrValidationFailed, CodeValidationFailed, http.StatusUnprocessableEntity, true},
		{"unknown", errors.New("random"), "", http.StatusInternalServerError, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Code(tc.err); got != tc.code {
				t.Fatalf("Code = %q, want %q", got, tc.code)
			}
			if got := HTTPStatus(tc.err); got != tc.status {
				t.Fatalf("HTTPStatus = %d, want %d", got, tc.status)
			}
			if tc.retryZero {
				if got := RetryAfter(tc.err); got != 0 {
					t.Fatalf("RetryAfter = %v, want 0", got)
				}
			} else if got := RetryAfter(tc.err); got != 3*time.Second {
				t.Fatalf("RetryAfter = %v, want 3s", got)
			}
		})
	}
}

// TestValkeyClearedRestartsFromZero documents the 可用性优先 fact (spec §G4:
// Valkey 清空后计数从 0 重来): a fresh store reads 0/0 and re-accumulates, and
// the counter key is re-created with a fresh first-hit TTL.
func TestValkeyClearedRestartsFromZero(t *testing.T) {
	ctx := context.Background()
	clock := fixedClock(2026, 9, 20, 12, 0, 0)
	svc, _ := newService(t, clock, nil)

	if err := svc.AssertWithinLimits(ctx, testAppID, 5, 1000, 60); err != nil {
		t.Fatalf("call = %v", err)
	}

	// "Valkey restarts": replace the store with a brand-new empty one.
	fresh := newMemoryStore()
	svc2 := New(fresh, WithClock(clock))
	snap, err := svc2.UsageOn(ctx, testAppID, 20260920)
	if err != nil {
		t.Fatalf("UsageOn after restart = %v", err)
	}
	if snap.Used != 0 || snap.Rejected != 0 {
		t.Fatalf("usage after restart = %+v, want 0/0 (counters cleared)", snap)
	}
	// And the quota is available again in full.
	for i := 0; i < 5; i++ {
		if err := svc2.AssertWithinLimits(ctx, testAppID, 5, 1000, 60); err != nil {
			t.Fatalf("post-restart call %d = %v, want nil", i+1, err)
		}
	}
}
