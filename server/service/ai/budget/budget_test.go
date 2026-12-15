package budget

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// fakeClock is a controllable Clock for deterministic day-boundary tests.
type fakeClock struct{ t time.Time }

func (c *fakeClock) Now() time.Time { return c.t }

// fixedConfig returns a ConfigProvider yielding cfg for every scope.
func fixedConfig(cfg Config) ConfigProvider {
	return func(string) Config { return cfg }
}

// defaultConfig is a representative wired config (v11 defaults).
func defaultConfig() Config {
	return Config{
		MaxOutputTokens:            1024,
		DailyCallLimit:             500,
		DailySpendLimitCents:       5000,
		CostPer1kOutputTokensCents: 0,
	}
}

// newSvc builds a Service over a MemoryStore with the given config and clock.
// A nil clock defaults to a fixed instant (2026-12-15 10:00 UTC = 18:00
// Shanghai, day key 20261215) so key assertions are deterministic.
func newSvc(cfg Config, clock Clock) (*Service, *MemoryStore) {
	store := NewMemoryStore()
	if clock == nil {
		clock = &fakeClock{t: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)}
	}
	return New(store, fixedConfig(cfg), clock), store
}

// errStore is a Store that always fails, for fail-closed assertions.
type errStore struct{ err error }

func (e errStore) IncrBy(context.Context, string, int64, time.Duration) (int64, error) {
	return 0, e.err
}
func (e errStore) Get(context.Context, string) (int64, bool, error) {
	return 0, false, e.err
}

var errValkeyDown = errors.New("valkey down")

func TestClampOutputTokens(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name      string
		scope     string
		cfg       Config
		requested int
		want      int
	}{
		{"above cap clamps", ScopeAI, defaultConfig(), 5000, 1024},
		{"below cap passes", ScopeAI, defaultConfig(), 500, 500},
		{"exactly cap passes", ScopeAI, defaultConfig(), 1024, 1024},
		{"zero clamps to one", ScopeAI, defaultConfig(), 0, 1},
		{"negative clamps to one", ScopeAI, defaultConfig(), -7, 1},
		{"ai_content uses max_tokens", ScopeAIContent, Config{MaxOutputTokens: 1024, MaxTokens: 1200}, 5000, 1200},
		{"ai_content ignores max_output_tokens", ScopeAIContent, Config{MaxOutputTokens: 4096, MaxTokens: 800}, 5000, 800},
		{"other scope falls back to max_tokens", ScopeAI, Config{MaxOutputTokens: 0, MaxTokens: 800}, 5000, 800},
		{"both zero defaults to one", ScopeAI, Config{}, 5000, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, _ := newSvc(c.cfg, nil)
			if got := s.ClampOutputTokens(ctx, c.scope, c.requested); got != c.want {
				t.Fatalf("ClampOutputTokens(%q, %d) = %d, want %d", c.scope, c.requested, got, c.want)
			}
		})
	}
}

func TestCostForOutputTokens(t *testing.T) {
	cases := []struct {
		name string
		rate int
		toks int
		want int
	}{
		{"exact thousand", 10, 1000, 10},
		{"partial rounds up", 10, 100, 1},
		{"one token rounds up", 1, 1, 1},
		{"zero tokens zero cost", 10, 0, 0},
		{"negative tokens zero cost", 10, -5, 0},
		{"zero rate zero cost", 0, 1000, 0},
		{"larger exact", 100, 1500, 150},
		{"larger rounds up", 100, 1501, 151},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, _ := newSvc(Config{CostPer1kOutputTokensCents: c.rate}, nil)
			if got := s.CostForOutputTokens(ScopeAI, c.toks); got != c.want {
				t.Fatalf("CostForOutputTokens(%d) = %d, want %d", c.toks, got, c.want)
			}
		})
	}
}

func TestAssertDailyCallBudgetRejectsAfterLimit(t *testing.T) {
	ctx := context.Background()
	cfg := defaultConfig()
	cfg.DailyCallLimit = 3
	svc, store := newSvc(cfg, nil)

	for i := 0; i < 3; i++ {
		if err := svc.AssertDailyCallBudget(ctx, ScopeAI); err != nil {
			t.Fatalf("call %d: unexpected error %v", i+1, err)
		}
	}

	// The 4th attempt is rejected with 429 and still counts.
	err := svc.AssertDailyCallBudget(ctx, ScopeAI)
	if !errors.Is(err, ErrDailyQuotaExceeded) {
		t.Fatalf("4th call error = %v, want ErrDailyQuotaExceeded", err)
	}
	if Code(err) != CodeDailyQuotaExceeded {
		t.Fatalf("Code(4th) = %q, want %q", Code(err), CodeDailyQuotaExceeded)
	}

	// The rejected attempt still counted, so a 5th is also rejected.
	if err := svc.AssertDailyCallBudget(ctx, ScopeAI); !errors.Is(err, ErrDailyQuotaExceeded) {
		t.Fatalf("5th call error = %v, want ErrDailyQuotaExceeded", err)
	}

	// The counter reflects all 5 attempts (3 allowed + 2 rejected).
	if got, _, _ := store.Get(ctx, callKeyPrefix+ScopeAI+":20261215"); got != 5 {
		t.Fatalf("call counter = %d, want 5 (rejected attempts still count)", got)
	}
}

func TestAssertDailyCallBudgetFailClosedOnValkeyDown(t *testing.T) {
	ctx := context.Background()
	svc := New(errStore{err: errValkeyDown}, fixedConfig(defaultConfig()), nil)

	err := svc.AssertDailyCallBudget(ctx, ScopeAI)
	if !errors.Is(err, ErrDependencyUnavailable) {
		t.Fatalf("error = %v, want ErrDependencyUnavailable", err)
	}
	if Code(err) != CodeDependencyUnavailable {
		t.Fatalf("Code = %q, want %q", Code(err), CodeDependencyUnavailable)
	}
}

func TestSpendBudgetRemainingAndRecord(t *testing.T) {
	ctx := context.Background()
	cfg := defaultConfig()
	cfg.DailySpendLimitCents = 1000
	cfg.CostPer1kOutputTokensCents = 100
	svc, store := newSvc(cfg, nil)

	// No spend yet: remaining.
	ok, err := svc.HasSpendBudgetRemaining(ctx, ScopeAI)
	if err != nil || !ok {
		t.Fatalf("HasSpendBudgetRemaining before spend = (%v, %v), want (true, nil)", ok, err)
	}

	// HasSpendBudgetRemaining must not mutate the counter.
	if got, found, _ := store.Get(ctx, spendKeyPrefix+ScopeAI+":20261215"); found || got != 0 {
		t.Fatalf("HasSpendBudgetRemaining mutated the counter: got (%d, %v)", got, found)
	}

	// Cost from real tokens: 900 tokens * 100 / 1000 = 90 cents.
	cost := svc.CostForOutputTokens(ScopeAI, 900)
	if cost != 90 {
		t.Fatalf("CostForOutputTokens(900) = %d, want 90", cost)
	}
	if err := svc.RecordSpend(ctx, ScopeAI, cost); err != nil {
		t.Fatalf("RecordSpend: %v", err)
	}

	// 999 more => 1089 total; still below 1000? No: 90+999 = 1089 >= 1000.
	if err := svc.RecordSpend(ctx, ScopeAI, 999); err != nil {
		t.Fatalf("RecordSpend(999): %v", err)
	}
	ok, err = svc.HasSpendBudgetRemaining(ctx, ScopeAI)
	if err != nil || ok {
		t.Fatalf("HasSpendBudgetRemaining at 1089/1000 = (%v, %v), want (false, nil)", ok, err)
	}

	// Exactly at limit is "no remaining" (spent < limit is the check).
	svc2, _ := newSvc(Config{DailySpendLimitCents: 1000}, nil)
	if err := svc2.RecordSpend(ctx, ScopeAI, 1000); err != nil {
		t.Fatalf("RecordSpend(1000): %v", err)
	}
	if ok, _ := svc2.HasSpendBudgetRemaining(ctx, ScopeAI); ok {
		t.Fatal("at exactly the limit must report no remaining budget")
	}
}

func TestRecordSpendIgnoresNonPositive(t *testing.T) {
	ctx := context.Background()
	svc, store := newSvc(defaultConfig(), nil)

	if err := svc.RecordSpend(ctx, ScopeAI, 0); err != nil {
		t.Fatalf("RecordSpend(0): %v", err)
	}
	if err := svc.RecordSpend(ctx, ScopeAI, -5); err != nil {
		t.Fatalf("RecordSpend(-5): %v", err)
	}
	if got, found, _ := store.Get(ctx, spendKeyPrefix+ScopeAI+":20261215"); found || got != 0 {
		t.Fatalf("non-positive spend must not write: got (%d, %v)", got, found)
	}

	if err := svc.RecordSpend(ctx, ScopeAI, 7); err != nil {
		t.Fatalf("RecordSpend(7): %v", err)
	}
	if got, _, _ := store.Get(ctx, spendKeyPrefix+ScopeAI+":20261215"); got != 7 {
		t.Fatalf("spend counter = %d, want 7", got)
	}
}

func TestRecordSpendFailClosedOnValkeyDown(t *testing.T) {
	ctx := context.Background()
	svc := New(errStore{err: errValkeyDown}, fixedConfig(defaultConfig()), nil)

	if err := svc.RecordSpend(ctx, ScopeAI, 1); !errors.Is(err, ErrDependencyUnavailable) {
		t.Fatalf("RecordSpend error = %v, want ErrDependencyUnavailable", err)
	}
	if _, err := svc.HasSpendBudgetRemaining(ctx, ScopeAI); !errors.Is(err, ErrDependencyUnavailable) {
		t.Fatalf("HasSpendBudgetRemaining error = %v, want ErrDependencyUnavailable", err)
	}
}

func TestDayBoundaryResetsCounters(t *testing.T) {
	ctx := context.Background()
	cfg := defaultConfig()
	cfg.DailyCallLimit = 1
	svc, _ := newSvc(cfg, nil)

	clk := &fakeClock{t: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)} // 18:00 Shanghai, still 20261215
	svc.clock = clk

	// First call of the day succeeds; second (same day) rejected.
	if err := svc.AssertDailyCallBudget(ctx, ScopeAI); err != nil {
		t.Fatalf("first call: %v", err)
	}
	if err := svc.AssertDailyCallBudget(ctx, ScopeAI); !errors.Is(err, ErrDailyQuotaExceeded) {
		t.Fatalf("second call same day = %v, want ErrDailyQuotaExceeded", err)
	}

	// Cross the Shanghai midnight (16:00 UTC = 00:00 next day): fresh key.
	clk.t = time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)
	if err := svc.AssertDailyCallBudget(ctx, ScopeAI); err != nil {
		t.Fatalf("first call next day: %v", err)
	}
}

func TestDayBoundaryUsesSiteTimezone(t *testing.T) {
	// 15:59:59 UTC is 23:59:59 in Shanghai (still 20261215); 16:00:00 UTC is
	// 00:00:00 20261216. The boundary must follow the site timezone, not UTC.
	svc, _ := newSvc(defaultConfig(), nil)
	clk := &fakeClock{t: time.Date(2026, 12, 15, 15, 59, 59, 0, time.UTC)}
	svc.clock = clk
	if got := svc.today(); got != "20261215" {
		t.Fatalf("today at 15:59:59 UTC = %q, want 20261215", got)
	}
	clk.t = time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)
	if got := svc.today(); got != "20261216" {
		t.Fatalf("today at 16:00:00 UTC = %q, want 20261216", got)
	}
}

func TestScopeIsolation(t *testing.T) {
	ctx := context.Background()
	cfg := defaultConfig()
	cfg.DailyCallLimit = 1
	svc, _ := newSvc(cfg, nil)

	// "ai" and "ai_content" keep independent counters.
	if err := svc.AssertDailyCallBudget(ctx, ScopeAI); err != nil {
		t.Fatalf("ai first call: %v", err)
	}
	if err := svc.AssertDailyCallBudget(ctx, ScopeAIContent); err != nil {
		t.Fatalf("ai_content first call: %v", err)
	}
	if err := svc.AssertDailyCallBudget(ctx, ScopeAI); !errors.Is(err, ErrDailyQuotaExceeded) {
		t.Fatalf("ai second call = %v, want ErrDailyQuotaExceeded", err)
	}
	if err := svc.AssertDailyCallBudget(ctx, ScopeAIContent); !errors.Is(err, ErrDailyQuotaExceeded) {
		t.Fatalf("ai_content second call = %v, want ErrDailyQuotaExceeded", err)
	}
}

func TestEmptyScopeDefaultsToAI(t *testing.T) {
	ctx := context.Background()
	cfg := defaultConfig()
	cfg.DailyCallLimit = 1
	svc, _ := newSvc(cfg, nil)

	if err := svc.AssertDailyCallBudget(ctx, ""); err != nil {
		t.Fatalf("empty-scope first call: %v", err)
	}
	if err := svc.AssertDailyCallBudget(ctx, ScopeAI); !errors.Is(err, ErrDailyQuotaExceeded) {
		t.Fatalf("explicit ai second call = %v, want shared counter with empty scope", err)
	}
}

func TestRecordSpendConcurrentAccumulation(t *testing.T) {
	ctx := context.Background()
	cfg := defaultConfig()
	svc, store := newSvc(cfg, nil)

	const n = 100
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func() {
			defer wg.Done()
			if err := svc.RecordSpend(ctx, ScopeAI, 1); err != nil {
				t.Errorf("RecordSpend: %v", err)
			}
		}()
	}
	wg.Wait()

	got, _, err := store.Get(ctx, spendKeyPrefix+ScopeAI+":20261215")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got != n {
		t.Fatalf("concurrent spend = %d, want %d (no lost increments)", got, n)
	}
}

func TestMemoryStoreFirstHitExpire(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	base := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	store.SetNow(func() time.Time { return base })

	ttl := 100 * time.Second
	if _, err := store.IncrBy(ctx, "k", 1, ttl); err != nil {
		t.Fatalf("first IncrBy: %v", err)
	}
	firstExpiry, ok := store.expireAtOf("k")
	if !ok {
		t.Fatal("first hit must set a TTL")
	}
	if want := base.Add(ttl); !firstExpiry.Equal(want) {
		t.Fatalf("first expiry = %v, want %v", firstExpiry, want)
	}

	// Second hit on the same key must NOT reset the TTL.
	store.SetNow(func() time.Time { return base.Add(30 * time.Second) })
	if _, err := store.IncrBy(ctx, "k", 1, ttl); err != nil {
		t.Fatalf("second IncrBy: %v", err)
	}
	secondExpiry, ok := store.expireAtOf("k")
	if !ok || !secondExpiry.Equal(firstExpiry) {
		t.Fatalf("second hit reset the TTL: got %v (ok=%v), want unchanged %v", secondExpiry, ok, firstExpiry)
	}

	// A fresh key gets its own TTL.
	store.SetNow(func() time.Time { return base.Add(60 * time.Second) })
	if _, err := store.IncrBy(ctx, "other", 5, ttl); err != nil {
		t.Fatalf("other IncrBy: %v", err)
	}
	otherExpiry, ok := store.expireAtOf("other")
	if !ok {
		t.Fatal("fresh key must set a TTL")
	}
	if want := base.Add(60*time.Second + ttl); !otherExpiry.Equal(want) {
		t.Fatalf("fresh key TTL = %v, want %v", otherExpiry, want)
	}
}

func TestMemoryStoreGetMissing(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()

	v, found, err := store.Get(ctx, "missing")
	if err != nil || found || v != 0 {
		t.Fatalf("Get(missing) = (%d, %v, %v), want (0, false, nil)", v, found, err)
	}
}

func TestNilConfigFailsClosed(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := New(store, nil, nil)

	if got := svc.ClampOutputTokens(ctx, ScopeAI, 5000); got != 1 {
		t.Fatalf("nil config clamp = %d, want 1 (fail closed)", got)
	}
	if err := svc.AssertDailyCallBudget(ctx, ScopeAI); !errors.Is(err, ErrDailyQuotaExceeded) {
		t.Fatalf("nil config call budget = %v, want ErrDailyQuotaExceeded", err)
	}
	if ok, err := svc.HasSpendBudgetRemaining(ctx, ScopeAI); err != nil || ok {
		t.Fatalf("nil config spend remaining = (%v, %v), want (false, nil)", ok, err)
	}
}
