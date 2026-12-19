// Package statprune implements the D15「统计、监控、审计与告警」slice: the
// stat:prune command body that physically removes the three raw analytics
// detail tables (stat_session / stat_pv / stat_event) older than the retention
// window, mirroring v11 StatPrune / StatPruneService
// (app/common/command/StatPrune.php,
// app/common/service/analytics/StatPruneService.php).
//
// Core facts reproduced from v11:
//
//   - stat:prune prunes the three raw detail tables named by 取舍 7: stat_session
//     by `ended_at` (the session has been over long enough), stat_pv and
//     stat_event by `created_at`. The aggregated tables (stat_hour / stat_day /
//     stat_retention) are long-term retention and are NEVER deleted here.
//   - The cutoff is `now - days*86400s` compared as `column < threshold`
//     (strictly less than). Rows at the cutoff boundary and inside the window
//     survive.
//   - The --days lower bound is 1, NOT 0 (取舍 7: the retention floor cannot be
//     0). 0 is an invalid input (ErrInvalidDays), handled identically to negative
//     and over-large values — NOT a "do not prune" sentinel. This is the
//     deliberate difference from notify:prune / open-app-log:prune, where
//     --days=0 means "skip": a 0 or negative days would move the cutoff to now
//     or the future and DELETE the whole table, so it must fail closed.
//   - The three deletes are independent (no cross-table transaction): the three
//     tables have no foreign-key / referential-integrity requirement, so one
//     table's failure must not roll back the others already committed.
//   - After the deletes the analytics cache domain is bumped (v11
//     `CacheKey::bumpDomain(AnalyticsReportService::CACHE_DOMAIN)`), matching the
//     rollup invalidation path. The bump is an injected hook; a bump failure is a
//     visible failure (fail-closed), never a fake success.
//
// The package is self-contained: persistence is expressed through the Store
// interface so a GORM adapter (gorm_store.go) plugs the real stat_session /
// stat_pv / stat_event tables (created by migrations, not here) without editing
// this package. Tests run against an in-memory store and a SQLite double with
// synthetic data only; no database, cache, network or real data is involved.
//
// Out of scope for this slice (left to the 16 jobs domain and the integrator):
//
//   - the CLI option parsing (--days=N, filter_var) and the exit-code mapping
//     (a non-nil error → non-zero exit);
//   - the scheduler registration (`stat:prune` is not yet a ScheduleRegistry
//     entry — the integrator adds the stat_prune entry and the dispatch case in
//     scheduleCommandRunner);
//   - the production analytics cache-domain bump adapter (the ops CacheKey
//     infrastructure is not delivered in this slice; the bump is an injected
//     hook the integrator wires).
package statprune

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Retention bounds and default, mirroring v11 StatPruneService::MIN_DAYS /
// MAX_DAYS / DEFAULT_DAYS.
const (
	// DefaultDays is the retention used when the command runs without an
	// explicit --days (v11 StatPruneService::DEFAULT_DAYS; stat:prune reads the
	// hard-coded constant, not config — unlike metric:prune).
	DefaultDays = 90
	// MinDays is the inclusive lower bound. It is 1, not 0: --days=0 is an
	// invalid input (取舍 7: 埋点明细保留期下限不可为 0).
	MinDays = 1
	// MaxDays is the inclusive upper bound.
	MaxDays = 3650
)

// DateTimeLayout is the v11 datetime text format used for the DELETE threshold
// (`date('Y-m-d H:i:s', ...)`).
const DateTimeLayout = "2006-01-02 15:04:05"

// Sentinel errors. They are returned wrapped (with %w) so callers can use
// errors.Is; Code maps them to a stable machine code for adapters and tests.
var (
	// ErrInvalidDays is returned when days is outside [1, 3650] (0, negative or
	// over-large). It is a visible failure, never a silent no-op — a 0 or
	// negative days would move the cutoff to now or the future and DELETE the
	// whole table.
	ErrInvalidDays = errors.New("statprune: days must be 1-3650 (floor cannot be 0)")
	// ErrStoreNotWired is returned when the Service has no Store (New(nil)).
	// A mis-wired processor must fail closed, never report a fake success.
	ErrStoreNotWired = errors.New("statprune: store not wired")
)

// Machine codes carried by this package's errors, for the command adapter's
// non-zero exit mapping. They are not v11 HTTP error codes — stat:prune is a
// cron command, not an HTTP endpoint — so they stay internal.
const (
	CodeInvalidDays  = "stat_prune_invalid_days"
	CodeStoreNotWire = "stat_prune_store_not_wired"
)

// Code returns the machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrInvalidDays):
		return CodeInvalidDays
	case errors.Is(err, ErrStoreNotWired):
		return CodeStoreNotWire
	default:
		return ""
	}
}

// Store is the persistence boundary for this slice. A GORM adapter implements
// it in production over the v11 stat_session / stat_pv / stat_event tables
// (created by the ops domain's migrations); MemoryStore backs tests and local
// dev. Each method performs one independent DELETE ... WHERE <column> < before
// and returns the number of rows removed; a store failure is returned as an
// error so the caller can fail closed rather than fabricate a success count.
type Store interface {
	// DeleteSessionsOlderThan deletes stat_session rows whose ended_at is
	// strictly before `before` and returns the number of rows removed (v11
	// `where('ended_at', '<', $threshold)->delete()` on stat_session).
	DeleteSessionsOlderThan(ctx context.Context, before time.Time) (int64, error)
	// DeletePvsOlderThan deletes stat_pv rows whose created_at is strictly
	// before `before` and returns the number of rows removed.
	DeletePvsOlderThan(ctx context.Context, before time.Time) (int64, error)
	// DeleteEventsOlderThan deletes stat_event rows whose created_at is
	// strictly before `before` and returns the number of rows removed.
	DeleteEventsOlderThan(ctx context.Context, before time.Time) (int64, error)
}

// Result is the outcome of one stat:prune run.
type Result struct {
	// Days is the retention actually applied (the validated explicit days, or
	// DefaultDays when none was given), rendered into the v11 summary line.
	Days int
	// Session is the number of stat_session rows deleted.
	Session int64
	// PV is the number of stat_pv rows deleted.
	PV int64
	// Event is the number of stat_event rows deleted.
	Event int64
}

// Output renders the v11 StatPrune command summary line
// ("已清理埋点明细（保留 %d 天）：stat_session=%d stat_pv=%d stat_event=%d").
// The scheduler run records this text into run.output regardless of size.
func (r Result) Output() string {
	return fmt.Sprintf(
		"已清理埋点明细（保留 %d 天）：stat_session=%d stat_pv=%d stat_event=%d",
		r.Days, r.Session, r.PV, r.Event,
	)
}

// Service is the stat:prune processor. Construct with New; the zero value is
// not usable (store must be non-nil).
type Service struct {
	store Store
	now   func() time.Time

	// bump invalidates the analytics cache domain after a successful prune
	// (v11 CacheKey::bumpDomain('analytics')). It is optional: nil means the
	// bump is skipped (the ops CacheKey adapter is the integrator's concern).
	// A non-nil bump that fails makes the command fail closed.
	bump func(ctx context.Context) error
}

// Option configures a Service.
type Option func(*Service)

// WithClock overrides the time source (used by tests to freeze the threshold).
func WithClock(now func() time.Time) Option {
	return func(s *Service) { s.now = now }
}

// WithBump overrides the analytics cache-domain invalidation hook. fn must be
// nil-safe to call after the deletes have committed; a returned error makes the
// command fail closed (v11 CacheKey::bumpDomain throws RedisCommandException on
// Valkey failure, so StatPrune exits non-zero).
func WithBump(fn func(ctx context.Context) error) Option {
	return func(s *Service) { s.bump = fn }
}

// New builds a Service backed by store. Defaults: clock = time.Now, no cache
// bump (nil).
func New(store Store, opts ...Option) *Service {
	s := &Service{store: store, now: time.Now}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Run orchestrates the full stat:prune command body, mirroring v11
// StatPrune::execute:
//
//  1. resolve the retention days: an explicit days (non-nil) wins; nil falls
//     back to DefaultDays (v11 StatPruneService::DEFAULT_DAYS, not config);
//  2. prune the three detail tables (stat_session by ended_at, stat_pv /
//     stat_event by created_at). The three deletes are independent (no
//     cross-table transaction); a failure in any is returned as an error so
//     the command exits non-zero rather than faking a success.
func (s *Service) Run(ctx context.Context, days *int) (Result, error) {
	d := DefaultDays
	if days != nil {
		d = *days
	}
	return s.Prune(ctx, d)
}

// Prune deletes stat_session / stat_pv / stat_event rows older than `days`
// days, mirroring v11 StatPruneService::prune():
//
//   - days < 1 or days > MaxDays: return ErrInvalidDays before any store call
//     (fail-closed: no DELETE on invalid input);
//   - otherwise: DELETE stat_session WHERE ended_at < now - days*86400s, then
//     stat_pv WHERE created_at < threshold, then stat_event WHERE created_at <
//     threshold — three independent deletes with no shared transaction;
//   - then bump the analytics cache domain (when wired); a bump failure is
//     returned as an error (fail-closed), matching v11 where bumpDomain throws.
func (s *Service) Prune(ctx context.Context, days int) (Result, error) {
	if s.store == nil {
		return Result{}, ErrStoreNotWired
	}
	if err := validateDays(days); err != nil {
		return Result{}, err
	}
	before := s.threshold(days)

	session, err := s.store.DeleteSessionsOlderThan(ctx, before)
	if err != nil {
		return Result{}, err
	}
	pv, err := s.store.DeletePvsOlderThan(ctx, before)
	if err != nil {
		return Result{}, err
	}
	event, err := s.store.DeleteEventsOlderThan(ctx, before)
	if err != nil {
		return Result{}, err
	}

	if s.bump != nil {
		if err := s.bump(ctx); err != nil {
			return Result{}, fmt.Errorf("statprune: invalidate analytics cache: %w", err)
		}
	}

	return Result{Days: days, Session: session, PV: pv, Event: event}, nil
}

// threshold returns the v11 DELETE threshold: now - days*86400 seconds, exactly
// mirroring PHP `date('Y-m-d H:i:s', time() - $days * 86400)` (fixed
// 86400-second days, not calendar days).
func (s *Service) threshold(days int) time.Time {
	return s.now().Add(-time.Duration(days) * 86400 * time.Second)
}

// validateDays checks the retention bound (v11 StatPruneService::prune).
func validateDays(days int) error {
	if days < MinDays || days > MaxDays {
		return fmt.Errorf("%w: %d", ErrInvalidDays, days)
	}
	return nil
}

// MemoryStore is an in-memory Store for tests and local dev only; it is not
// shared across processes and must not be used to persist real data. It
// faithfully emulates the DELETE ... WHERE <column> < before semantics the GORM
// adapter provides: a row is removed when its time is strictly before the
// threshold, and nothing is removed when the threshold is in the future or
// equal.
type MemoryStore struct {
	mu       sync.Mutex
	sessions []time.Time // ended_at
	pvs      []time.Time // created_at
	events   []time.Time // created_at
}

// NewMemoryStore returns an empty MemoryStore.
func NewMemoryStore() *MemoryStore { return &MemoryStore{} }

// SeedSession inserts one synthetic stat_session row whose ended_at is t.
func (m *MemoryStore) SeedSession(t time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions = append(m.sessions, t)
}

// SeedPV inserts one synthetic stat_pv row whose created_at is t.
func (m *MemoryStore) SeedPV(t time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pvs = append(m.pvs, t)
}

// SeedEvent inserts one synthetic stat_event row whose created_at is t.
func (m *MemoryStore) SeedEvent(t time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, t)
}

// SessionCount returns the number of retained stat_session rows (test helper).
func (m *MemoryStore) SessionCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions)
}

// PVCount returns the number of retained stat_pv rows (test helper).
func (m *MemoryStore) PVCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.pvs)
}

// EventCount returns the number of retained stat_event rows (test helper).
func (m *MemoryStore) EventCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.events)
}

// DeleteSessionsOlderThan implements Store.
func (m *MemoryStore) DeleteSessionsOlderThan(_ context.Context, before time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	kept := m.sessions[:0]
	var deleted int64
	for _, t := range m.sessions {
		if t.Before(before) {
			deleted++
			continue
		}
		kept = append(kept, t)
	}
	m.sessions = kept
	return deleted, nil
}

// DeletePvsOlderThan implements Store.
func (m *MemoryStore) DeletePvsOlderThan(_ context.Context, before time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	kept := m.pvs[:0]
	var deleted int64
	for _, t := range m.pvs {
		if t.Before(before) {
			deleted++
			continue
		}
		kept = append(kept, t)
	}
	m.pvs = kept
	return deleted, nil
}

// DeleteEventsOlderThan implements Store.
func (m *MemoryStore) DeleteEventsOlderThan(_ context.Context, before time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	kept := m.events[:0]
	var deleted int64
	for _, t := range m.events {
		if t.Before(before) {
			deleted++
			continue
		}
		kept = append(kept, t)
	}
	m.events = kept
	return deleted, nil
}
