// Package statrollupday implements the D15「统计、监控、审计与告警」slice: the
// stat:rollup-day command body that precomputes the day-granularity aggregate
// (stat_day) from the three raw analytics detail tables (stat_session /
// stat_pv / stat_event), mirroring v11 StatRollupDay +
// StatRollupService::rollupDay (app/common/command/StatRollupDay.php,
// app/common/service/analytics/StatRollupService.php).
//
// Core facts reproduced from v11:
//
//   - stat:rollup-day is the zero-required-argument day variant of
//     `stat:rollup --granularity=day`: it computes "the most recently completed
//     day" (yesterday) when --at is omitted, or the explicitly requested
//     "Y-m-d" bucket when --at is given. It never computes the in-progress
//     "today" bucket by default — a partially-filled day would drift with the
//     first-run time and is not the final value.
//   - The window is [bucket_date 00:00:00, bucket_date+1 day 00:00:00).
//   - Field semantics (the five base columns of the `stat_day` table,
//     migration 20260920000702):
//     pv_count = rows in stat_pv with created_at in the window;
//     session_count = rows in stat_session with started_at in the window;
//     uv_count = COUNT(DISTINCT NULLIF(visitor_id, ”)) over those sessions
//     (issue #1950: an empty visitor_id is not a visitor — a raw
//     COUNT(DISTINCT visitor_id) would count the empty string as one visitor,
//     and the pre-#1950 (ip_truncated, device_category) key would merge two
//     distinct visitors sharing one IP+device);
//     bounce_session_count = sessions in the window whose session_id appears in
//     at most one stat_pv row across ALL time (v11's correlated subquery
//     `(SELECT COUNT(*) FROM stat_pv p WHERE p.session_id = s.session_id) <= 1`);
//     event_counts = stat_event in the window grouped by event_name (only names
//     that actually occurred), stored as a JSON object.
//   - Idempotency: re-running the same bucket DELETEs the existing stat_day row
//     then INSERTs the freshly computed row inside one transaction (never a
//     conditional update), mirroring v11 StatRollupService and avoiding the
//     affected-rows trap. uk_bucket_date is the unique key that makes this
//     design work.
//   - After the write the analytics cache domain is bumped (v11
//     CacheKey::bumpDomain(AnalyticsReportService::CACHE_DOMAIN)). The bump is
//     an injected hook; a bump failure is a visible failure (fail-closed),
//     never a fake success.
//
// Out of scope for this slice (left to other tasks / the integrator):
//
//   - the v10 report half of v11 StatRollupService::rollupDay
//     (StatReportRollup::computeDayOverview / computeDayDims /
//     computeContentDay / computeBehavior): it writes the v10 report columns of
//     stat_day, stat_day_dim, stat_content_day, stat_path_day, stat_flow_day and
//     the `register` retention cohort, and reads the `user`, `payment_order` and
//     `content_unlock` tables of other domains plus the issue-#734 columns that
//     the Go stat_* schema does not yet carry. It is a separate concern with
//     missing prerequisites, deliberately not re-implemented here;
//   - the CLI option parsing (--at=Y-m-d) and the exit-code mapping (a non-nil
//     error → non-zero exit) — the 16 jobs domain / integrator concern;
//   - the scheduler registration (`stat:rollup-day` is not yet a
//     ScheduleRegistry entry — the integrator adds the stat_rollup_day entry and
//     the dispatch case in scheduleCommandRunner);
//   - the production analytics cache-domain bump adapter (the ops CacheKey
//     infrastructure is not delivered in this slice; the bump is an injected
//     hook the integrator wires);
//   - the stat_session.stat_pv.stat_event.stat_day DDL and the `visitor_id`
//     column on stat_session — those belong to the ops-domain schema tasks; this
//     adapter reads them, never creates them.
//
// The package is self-contained: persistence is expressed through the Store
// interface so a GORM adapter (gorm_store.go) plugs the real stat_session /
// stat_pv / stat_event / stat_day tables (created by migrations, not here)
// without editing this package. Tests run against an in-memory store and a
// SQLite double with synthetic data only; no database, cache, network or real
// data is involved.
package statrollupday

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Date layouts mirroring v11's date('Y-m-d') / date('Y-m-d H:i:s').
const (
	DateLayout     = "2006-01-02"
	DateTimeLayout = "2006-01-02 15:04:05"
)

// Sentinel errors. They are returned wrapped (with %w) so callers can use
// errors.Is; Code maps them to a stable machine code for adapters and tests.
var (
	// ErrInvalidAt is returned when --at is not a valid "Y-m-d". It is a visible
	// failure (fail-closed): a malformed bucket must never be silently coerced
	// to yesterday or another day.
	ErrInvalidAt = errors.New("statrollupday: --at 格式非法，day 粒度需要 \"Y-m-d\" 形如 2026-09-20")
	// ErrStoreNotWired is returned when the Service has no Store (New(nil)). A
	// mis-wired processor must fail closed, never report a fake success.
	ErrStoreNotWired = errors.New("statrollupday: store not wired")
)

// Machine codes carried by this package's errors, for the command adapter's
// non-zero exit mapping. They are not v11 HTTP error codes — stat:rollup-day is
// a cron command, not an HTTP endpoint — so they stay internal.
const (
	CodeInvalidAt     = "stat_rollup_day_invalid_at"
	CodeStoreNotWired = "stat_rollup_day_store_not_wired"
)

// Code returns the machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrInvalidAt):
		return CodeInvalidAt
	case errors.Is(err, ErrStoreNotWired):
		return CodeStoreNotWired
	default:
		return ""
	}
}

// Metrics is the computed window aggregate (v11 StatRollupService::computeMetrics
// return shape). EventCounts is only populated with event names that actually
// occurred in the window.
type Metrics struct {
	PVCount            int
	UVCount            int
	SessionCount       int
	BounceSessionCount int
	EventCounts        map[string]int
}

// clone returns a defensive deep copy (the EventCounts map is not shared).
func (m Metrics) clone() Metrics {
	out := m
	if m.EventCounts != nil {
		out.EventCounts = make(map[string]int, len(m.EventCounts))
		for k, v := range m.EventCounts {
			out.EventCounts[k] = v
		}
	}
	return out
}

// Store is the persistence boundary for this slice. A GORM adapter implements
// it in production over the v11 stat_session / stat_pv / stat_event / stat_day
// tables (created by the ops domain's migrations); MemoryStore backs tests and
// local dev. A store failure is returned as an error so the caller can fail
// closed rather than fabricate a success count.
type Store interface {
	// ComputeMetrics aggregates the raw detail tables over the half-open window
	// [from, to) ("Y-m-d H:i:s" strings) into a Metrics (v11 computeMetrics).
	ComputeMetrics(ctx context.Context, from, to string) (Metrics, error)

	// UpsertDay replaces the stat_day row for bucketDate ("Y-m-d") in one
	// transaction: DELETE the existing row, then INSERT the new one (v11's
	// DELETE+INSERT idempotency design). computed_at/created_at/updated_at are
	// stamped by the store's own clock.
	UpsertDay(ctx context.Context, bucketDate string, m Metrics) error
}

// Result is the outcome of one stat:rollup-day run.
type Result struct {
	BucketDate         string // "Y-m-d"
	PVCount            int
	UVCount            int
	SessionCount       int
	BounceSessionCount int
	EventCount         int // number of distinct event names (len(event_counts))
}

// Output renders the v11 StatRollupDay command summary line (without the
// ThinkPHP <info> console tags — schedule_run.output is plain text):
// "已计算 day 聚合（bucket=%s）：pv=%d uv=%d session=%d bounce=%d events=%d".
func (r Result) Output() string {
	return fmt.Sprintf(
		"已计算 day 聚合（bucket=%s）：pv=%d uv=%d session=%d bounce=%d events=%d",
		r.BucketDate, r.PVCount, r.UVCount, r.SessionCount, r.BounceSessionCount, r.EventCount,
	)
}

// Service is the stat:rollup-day processor. Construct with New; the zero value
// is not usable (store must be non-nil).
type Service struct {
	store Store
	now   func() time.Time

	// bump invalidates the analytics cache domain after a successful write (v11
	// CacheKey::bumpDomain('analytics')). It is optional: nil means the bump is
	// skipped (the ops CacheKey adapter is the integrator's concern). A non-nil
	// bump that fails makes the command fail closed.
	bump func(ctx context.Context) error
}

// Option configures a Service.
type Option func(*Service)

// WithClock overrides the time source (used by tests to freeze "yesterday").
func WithClock(now func() time.Time) Option {
	return func(s *Service) { s.now = now }
}

// WithBump overrides the analytics cache-domain invalidation hook. fn must be
// nil-safe to call after the stat_day write has committed; a returned error
// makes the command fail closed (v11 CacheKey::bumpDomain throws on Valkey
// failure, so StatRollupDay exits non-zero).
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

// RollupDay computes and persists the day bucket, mirroring v11
// StatRollupService::rollupDay:
//
//  1. resolve the bucket date: at == "" means yesterday (v11 passes null to
//     resolveDayBucket); a non-empty at must round-trip as "Y-m-d", otherwise
//     ErrInvalidAt;
//  2. compute the five metrics over [bucket_date 00:00:00, bucket_date+1 day
//     00:00:00);
//  3. write stat_day (DELETE then INSERT in one transaction, idempotent);
//  4. bump the analytics cache domain (when wired); a bump failure is returned
//     as an error (fail-closed), matching v11 where bumpDomain throws.
func (s *Service) RollupDay(ctx context.Context, at string) (Result, error) {
	if s.store == nil {
		return Result{}, ErrStoreNotWired
	}

	bucketDate, err := resolveDayBucket(s.now(), at)
	if err != nil {
		return Result{}, err
	}

	from := bucketDate + " 00:00:00"
	to := nextDayStart(bucketDate)

	m, err := s.store.ComputeMetrics(ctx, from, to)
	if err != nil {
		return Result{}, err
	}

	if err := s.store.UpsertDay(ctx, bucketDate, m); err != nil {
		return Result{}, err
	}

	if s.bump != nil {
		if err := s.bump(ctx); err != nil {
			return Result{}, fmt.Errorf("statrollupday: invalidate analytics cache: %w", err)
		}
	}

	return Result{
		BucketDate:         bucketDate,
		PVCount:            m.PVCount,
		UVCount:            m.UVCount,
		SessionCount:       m.SessionCount,
		BounceSessionCount: m.BounceSessionCount,
		EventCount:         len(m.EventCounts),
	}, nil
}

// resolveDayBucket returns the target day bucket ("Y-m-d"): yesterday when at
// is empty, otherwise at itself after validating it round-trips as "Y-m-d"
// (v11 StatRollupService::resolveDayBucket). A malformed at returns
// ErrInvalidAt, never a silently-coerced day.
func resolveDayBucket(now time.Time, at string) (string, error) {
	if at == "" {
		return now.AddDate(0, 0, -1).Format(DateLayout), nil
	}
	parsed, err := time.ParseInLocation(DateLayout, at, time.Local)
	if err != nil {
		return "", fmt.Errorf("%w: %q", ErrInvalidAt, at)
	}
	if parsed.Format(DateLayout) != at {
		return "", fmt.Errorf("%w: %q", ErrInvalidAt, at)
	}
	return at, nil
}

// nextDayStart returns bucket_date+1 day's midnight ("Y-m-d 00:00:00"). The
// input is guaranteed to be a valid "Y-m-d" (resolveDayBucket round-trips it
// before returning), so the parse cannot fail; the error is ignored.
func nextDayStart(bucketDate string) string {
	d, _ := time.ParseInLocation(DateLayout, bucketDate, time.Local)
	return d.AddDate(0, 0, 1).Format(DateLayout) + " 00:00:00"
}

// sessionRow is a stat_session row as far as this slice needs it: the session
// identity, the anonymous visitor_id (issue #1950 UV), and the started_at
// timestamp that places the session in a bucket.
type sessionRow struct {
	sessionID string
	visitorID string
	startedAt string
}

type pvRow struct {
	sessionID string
	createdAt string
}

type eventRow struct {
	eventName string
	createdAt string
}

// MemoryStore is an in-memory Store for tests and local development only; it is
// not shared across processes and must not be used to persist real data. It
// faithfully emulates the window aggregation and the DELETE+INSERT upsert
// semantics the GORM adapter provides.
type MemoryStore struct {
	mu       sync.Mutex
	pvs      []pvRow
	sessions []sessionRow
	events   []eventRow
	days     map[string]Metrics
}

// NewMemoryStore returns an empty MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{days: make(map[string]Metrics)}
}

// SeedSession inserts one synthetic stat_session row. startedAt must be in
// "2006-01-02 15:04:05" layout so the window comparison is correct; visitorID
// is the issue-#1950 anonymous visitor id (an empty string is not a visitor).
func (m *MemoryStore) SeedSession(sessionID, visitorID, startedAt string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions = append(m.sessions, sessionRow{
		sessionID: sessionID,
		visitorID: visitorID,
		startedAt: startedAt,
	})
}

// SeedPV inserts one synthetic stat_pv row.
func (m *MemoryStore) SeedPV(sessionID, createdAt string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pvs = append(m.pvs, pvRow{sessionID: sessionID, createdAt: createdAt})
}

// SeedEvent inserts one synthetic stat_event row.
func (m *MemoryStore) SeedEvent(eventName, createdAt string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, eventRow{eventName: eventName, createdAt: createdAt})
}

// Day returns the persisted stat_day metrics for bucketDate (test helper).
func (m *MemoryStore) Day(bucketDate string) (Metrics, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.days[bucketDate]
	return d.clone(), ok
}

// DayCount returns the number of persisted stat_day rows (test helper).
func (m *MemoryStore) DayCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.days)
}

// ComputeMetrics implements Store: it reproduces the four SQL aggregations over
// the seeded rows. UV follows issue #1950 (COUNT(DISTINCT non-empty
// visitor_id)): an empty visitor_id never counts as a visitor.
func (m *MemoryStore) ComputeMetrics(_ context.Context, from, to string) (Metrics, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := Metrics{EventCounts: make(map[string]int)}

	for _, p := range m.pvs {
		if p.createdAt >= from && p.createdAt < to {
			out.PVCount++
		}
	}

	uv := make(map[string]struct{})
	for _, s := range m.sessions {
		if s.startedAt < from || s.startedAt >= to {
			continue
		}
		out.SessionCount++
		if s.visitorID != "" {
			uv[s.visitorID] = struct{}{}
		}
		if m.lifetimePVCount(s.sessionID) <= 1 {
			out.BounceSessionCount++
		}
	}
	out.UVCount = len(uv)

	for _, e := range m.events {
		if e.createdAt >= from && e.createdAt < to {
			out.EventCounts[e.eventName]++
		}
	}

	return out, nil
}

// lifetimePVCount returns the number of stat_pv rows for sessionID across the
// session's entire lifetime (not limited to any window), matching v11's
// correlated subquery for the bounce definition.
func (m *MemoryStore) lifetimePVCount(sessionID string) int {
	n := 0
	for _, p := range m.pvs {
		if p.sessionID == sessionID {
			n++
		}
	}
	return n
}

// UpsertDay implements Store: delete the existing stat_day row for bucketDate,
// then insert the new one (the v11 DELETE+INSERT idempotency design).
func (m *MemoryStore) UpsertDay(_ context.Context, bucketDate string, metrics Metrics) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.days[bucketDate] = metrics.clone()
	return nil
}
