// Package statrollup implements the D15「统计、监控、审计与告警」slice: the
// stat:rollup command body that pre-computes the raw analytics detail tables
// (stat_session / stat_pv / stat_event) into the stat_hour / stat_day
// aggregate tables, mirroring v11 StatRollup / StatRollupService
// (app/common/command/StatRollup.php,
// app/common/service/analytics/StatRollupService.php).
//
// Core facts reproduced from v11:
//
//   - `stat:rollup --granularity=hour|day [--at=]`: `--granularity` is a
//     required enum whitelist (hour / day). A missing or invalid value is
//     rejected (fail-closed) — there is no "guess a default granularity"
//     fallback, because the two granularities differ wildly in semantics and
//     cadence and a silent default would let the caller believe it ran the
//     other one.
//   - `--at` optionally pins the bucket to (re)compute, for back-filling
//     history and idempotency verification. Hour form "Y-m-d H:i" (or the
//     "Y-m-d H:i:s" variant), day form "Y-m-d". A malformed --at is rejected.
//     Omitted → the most recent fully-completed hour (floor(now, hour) - 1h) /
//     the previous day (yesterday) — never the in-progress bucket, which would
//     drift every time it is recomputed with partial data.
//   - Field semantics (identical for both granularities, only the window
//     differs): pv_count = rows of stat_pv in the half-open [from, to) window;
//     session_count = stat_session rows whose started_at falls in the window;
//     uv_count = COUNT(DISTINCT non-empty visitor_id) over those sessions
//     (issue #1950: an empty visitor_id is not a visitor); bounce_session_count
//     = those sessions whose session_id appears at most once in stat_pv across
//     the session's entire lifetime (not limited to the window); event_counts =
//     stat_event grouped by event_name within the window, containing only event
//     names that actually occurred.
//   - Idempotency: one bucket is written by "in one transaction DELETE the
//     existing bucket row, then INSERT the freshly computed row" — never a
//     conditional update, to avoid the affected-rows trap. The uk_bucket_start
//     / uk_bucket_date unique keys are the foundation of that design.
//   - After the write the analytics cache domain is bumped (v11
//     CacheKey::bumpDomain('analytics')). The bump is an injected hook; a bump
//     failure is a visible failure (fail-closed), never a fake success. The
//     already-committed aggregate row is not rolled back (v11 commits first).
//
// The package is self-contained: persistence is expressed through the Store
// interface so a GORM adapter (gorm_store.go) plugs the real stat_session /
// stat_pv / stat_event / stat_hour / stat_day tables (created by migrations,
// not here) without editing this package. Tests run against an in-memory store
// and a SQLite double with synthetic data only; no database, cache, network or
// real data is involved.
//
// Out of scope for this slice (left to the integrator and other slices):
//
//   - the scheduler registration (`stat:rollup-day` / `stat:rollup-hour` are
//     separate command slices; `stat:rollup` itself is a manual command and is
//     not a schedule entry). The schedule runner dispatch and the
//     ScheduleRegistry entries are the integrator's serial wiring;
//   - the v10 report columns of stat_day (new_reg / order_paid_* / ad_* /
//     retention_d1/d7/d30 / pv_web/h5/android/ios/other …), the stat_day_dim /
//     stat_hour_dim / stat_content_day / stat_flow_day / stat_path_day writes
//     and the register retention cohort — those belong to the v10 report
//     rollup (StatReportRollup equivalent), a separate concern that this slice
//     deliberately does not fabricate. This slice writes only the core metric
//     columns of stat_hour / stat_day (bucket, pv/uv/session/bounce, event
//     counts, computed/created/updated timestamps), which is complete and
//     correct for those tables' base schema;
//   - the production analytics cache-domain bump adapter (the ops CacheKey
//     infrastructure is the integrator's concern; the bump is an injected hook).
package statrollup

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Date layouts mirroring v11's date('Y-m-d') / date('Y-m-d H:i:s').
const (
	DateLayout     = "2006-01-02"
	DateTimeLayout = "2006-01-02 15:04:05"
)

// Granularity values accepted by --granularity (v11 StatRollup::GRANULARITIES).
const (
	GranularityHour = "hour"
	GranularityDay  = "day"
)

// Sentinel errors. They are returned wrapped (with %w) so callers can use
// errors.Is; Code maps them to a stable machine code for adapters and tests.
var (
	// ErrInvalidGranularity is returned when --granularity is missing or not
	// hour/day. It is a visible failure, never a silent default.
	ErrInvalidGranularity = errors.New("statrollup: granularity must be hour or day")
	// ErrInvalidAt is returned when --at is not a valid "Y-m-d H:i" /
	// "Y-m-d H:i:s" (hour) or "Y-m-d" (day). It is a visible failure, never a
	// silent fallback to the default bucket.
	ErrInvalidAt = errors.New("statrollup: invalid --at")
	// ErrStoreNotWired is returned when the Service has no Store (New(nil)).
	// A mis-wired processor must fail closed, never report a fake success.
	ErrStoreNotWired = errors.New("statrollup: store not wired")
)

// Machine codes carried by this package's errors, for the command adapter's
// non-zero exit mapping. They are not v11 HTTP error codes — stat:rollup is a
// cron command, not an HTTP endpoint — so they stay internal.
const (
	CodeInvalidGranularity = "stat_rollup_invalid_granularity"
	CodeInvalidAt          = "stat_rollup_invalid_at"
	CodeStoreNotWire       = "stat_rollup_store_not_wired"
)

// Code returns the machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrInvalidGranularity):
		return CodeInvalidGranularity
	case errors.Is(err, ErrInvalidAt):
		return CodeInvalidAt
	case errors.Is(err, ErrStoreNotWired):
		return CodeStoreNotWire
	default:
		return ""
	}
}

// Metrics is the pre-computed aggregate for one bucket, matching v11
// StatRollupService::computeMetrics.
type Metrics struct {
	// PvCount is the number of stat_pv rows in the window (independent of
	// whether the session_id resolves to a stat_session row — an orphan PV
	// still counts here, but not toward session/uv/bounce).
	PvCount int
	// UvCount is COUNT(DISTINCT non-empty visitor_id) over the in-window
	// sessions (issue #1950: an empty visitor_id is not counted).
	UvCount int
	// SessionCount is the number of stat_session rows whose started_at falls
	// in the window.
	SessionCount int
	// BounceSessionCount is the number of in-window sessions whose session_id
	// appears at most once in stat_pv across its entire lifetime (v11 "single
	// page session" bounce definition; a 0-PV session also bounces).
	BounceSessionCount int
	// EventCounts maps event_name → count for stat_event rows in the window,
	// containing only event names that actually occurred.
	EventCounts map[string]int
}

// HourResult is the outcome of one hour rollup (v11 rollupHour return shape).
type HourResult struct {
	// BucketStart is the window start ("Y-m-d H:00:00").
	BucketStart string
	Metrics
}

// DayResult is the outcome of one day rollup (v11 rollupDay return shape).
type DayResult struct {
	// BucketDate is the window start date ("Y-m-d").
	BucketDate string
	Metrics
}

// Service is the stat:rollup processor. Construct with New; the zero value is
// not usable (store must be non-nil).
type Service struct {
	store Store
	now   func() time.Time

	// bump invalidates the analytics cache domain after a successful rollup
	// (v11 CacheKey::bumpDomain('analytics')). It is optional: nil means the
	// bump is skipped (the ops CacheKey adapter is the integrator's concern).
	// A non-nil bump that fails makes the command fail closed.
	bump func(ctx context.Context) error
}

// Option configures a Service.
type Option func(*Service)

// WithClock overrides the time source (used to resolve the default bucket and
// by tests to freeze the wall clock).
func WithClock(now func() time.Time) Option {
	return func(s *Service) { s.now = now }
}

// WithBump overrides the analytics cache-domain invalidation hook. fn must be
// nil-safe to call after the aggregate row has committed; a returned error
// makes the command fail closed (v11 CacheKey::bumpDomain throws on Valkey
// failure, so StatRollup exits non-zero).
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

// RollupHour computes and persists one hour bucket, mirroring v11
// StatRollupService::rollupHour: resolve the bucket (--at or the previous
// complete hour), compute the metrics over [bucket, bucket+1h), DELETE+INSERT
// the stat_hour row (idempotent), then bump the analytics cache domain (when
// wired). Any error is returned so the command exits non-zero (fail-closed).
func (s *Service) RollupHour(ctx context.Context, at string) (HourResult, error) {
	if s.store == nil {
		return HourResult{}, ErrStoreNotWired
	}
	bucket, err := resolveHourBucket(s.now(), at)
	if err != nil {
		return HourResult{}, err
	}
	from := bucket
	to := shiftHours(bucket, 1)

	m, err := s.store.ComputeMetrics(ctx, from, to)
	if err != nil {
		return HourResult{}, err
	}
	if err := s.store.UpsertHour(ctx, bucket, m); err != nil {
		return HourResult{}, err
	}
	if err := s.bumpIfWired(ctx); err != nil {
		return HourResult{}, err
	}
	return HourResult{BucketStart: bucket, Metrics: m}, nil
}

// RollupDay computes and persists one day bucket, mirroring v11
// StatRollupService::rollupDay: resolve the bucket (--at or yesterday),
// compute the metrics over [bucket 00:00:00, bucket+1d 00:00:00),
// DELETE+INSERT the stat_day row (idempotent), then bump the analytics cache
// domain (when wired). Any error is returned so the command exits non-zero
// (fail-closed).
func (s *Service) RollupDay(ctx context.Context, at string) (DayResult, error) {
	if s.store == nil {
		return DayResult{}, ErrStoreNotWired
	}
	bucket, err := resolveDayBucket(s.now(), at)
	if err != nil {
		return DayResult{}, err
	}
	from := bucket + " 00:00:00"
	to := shiftDays(bucket, 1) + " 00:00:00"

	m, err := s.store.ComputeMetrics(ctx, from, to)
	if err != nil {
		return DayResult{}, err
	}
	if err := s.store.UpsertDay(ctx, bucket, m); err != nil {
		return DayResult{}, err
	}
	if err := s.bumpIfWired(ctx); err != nil {
		return DayResult{}, err
	}
	return DayResult{BucketDate: bucket, Metrics: m}, nil
}

// bumpIfWired runs the analytics cache-domain invalidation hook when wired,
// wrapping a failure as a visible error (fail-closed).
func (s *Service) bumpIfWired(ctx context.Context) error {
	if s.bump == nil {
		return nil
	}
	if err := s.bump(ctx); err != nil {
		return fmt.Errorf("statrollup: invalidate analytics cache: %w", err)
	}
	return nil
}

// resolveHourBucket returns the hour bucket start ("Y-m-d H:00:00"). When at
// is empty it is the previous complete hour (floor(now, hour) - 1h); otherwise
// at is parsed as "Y-m-d H:i" or "Y-m-d H:i:s" and floored to the hour (v11
// $parsed->format('Y-m-d H:00:00')). A malformed at returns ErrInvalidAt.
func resolveHourBucket(now time.Time, at string) (string, error) {
	if at == "" {
		t := now.Add(-time.Hour)
		return floorHour(t).Format(DateTimeLayout), nil
	}
	for _, layout := range []string{"2006-01-02 15:04", "2006-01-02 15:04:05"} {
		if t, err := time.ParseInLocation(layout, at, time.Local); err == nil {
			return floorHour(t).Format(DateTimeLayout), nil
		}
	}
	return "", fmt.Errorf("%w: hour --at 需要 \"Y-m-d H:i\" 形如 2026-09-20 13:00，得到 %q", ErrInvalidAt, at)
}

// resolveDayBucket returns the day bucket ("Y-m-d"). When at is empty it is
// yesterday; otherwise at must round-trip as "Y-m-d" (v11
// resolveDayBucket). A malformed at returns ErrInvalidAt.
func resolveDayBucket(now time.Time, at string) (string, error) {
	if at == "" {
		return now.AddDate(0, 0, -1).Format(DateLayout), nil
	}
	parsed, err := time.ParseInLocation(DateLayout, at, time.Local)
	if err != nil || parsed.Format(DateLayout) != at {
		return "", fmt.Errorf("%w: day --at 需要 \"Y-m-d\" 形如 2026-09-20，得到 %q", ErrInvalidAt, at)
	}
	return at, nil
}

// floorHour floors t to the hour boundary in its own location (used to force
// the minute/second to 00, matching v11's format 'Y-m-d H:00:00').
func floorHour(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, t.Location())
}

// shiftHours returns dt shifted by h hours, rendered in DateTimeLayout.
func shiftHours(dt string, h int) string {
	t, err := time.ParseInLocation(DateTimeLayout, dt, time.Local)
	if err != nil {
		return dt
	}
	return t.Add(time.Duration(h) * time.Hour).Format(DateTimeLayout)
}

// shiftDays returns the date d days after date, rendered in DateLayout.
func shiftDays(date string, d int) string {
	t, err := time.ParseInLocation(DateLayout, date, time.Local)
	if err != nil {
		return date
	}
	return t.AddDate(0, 0, d).Format(DateLayout)
}
