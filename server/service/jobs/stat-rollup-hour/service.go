package statrolluphour

import (
	"context"
	"time"
)

// Bumper is the optional analytics report cache invalidation boundary. v11
// StatRollupService::rollupHour calls CacheKey::bumpDomain('analytics') after
// the DB commit, and a bump failure propagates as a command failure (exit 1),
// never a swallowed error. A nil Bumper means "no analytics report cache to
// invalidate yet" — the integrator wires the production Valkey adapter when
// the read path exists; the rollup's own DB write is unaffected.
type Bumper interface {
	BumpDomain(ctx context.Context, domain string) error
}

// Service implements StatRollupService::rollupHour. It holds no database
// handle; the only I/O goes through the injected Store (GORM adapter in
// production, MemoryStore in tests), so the slice stays dependency-free and
// the DELETE+INSERT transaction is owned by the store.
type Service struct {
	store Store
	bump  Bumper
	now   func() time.Time
}

// Option configures a Service.
type Option func(*Service)

// WithClock overrides the time source (used by tests to freeze the default
// bucket).
func WithClock(now func() time.Time) Option {
	return func(s *Service) { s.now = now }
}

// WithBumper sets the analytics cache-domain bumper. A nil bumper (default)
// skips invalidation.
func WithBumper(b Bumper) Option {
	return func(s *Service) { s.bump = b }
}

// New returns a Service backed by store. now defaults to time.Now.
func New(store Store, opts ...Option) *Service {
	s := &Service{store: store, now: time.Now}
	for _, o := range opts {
		o(s)
	}
	return s
}

// RollupHour is the stat:rollup-hour entry point: resolve the hour bucket
// (--at, or the last fully-completed hour when empty), compute the window
// metrics and hour dims, persist them in one DELETE+INSERT transaction, then
// invalidate the analytics cache domain. It returns an error for a fail-closed
// precondition (nil store), an invalid --at, a store failure or a bumper
// failure — never a fake success. The result carries the same shape as v11
// rollupHour so callers/tests can assert the computed numbers.
func (s *Service) RollupHour(ctx context.Context, at string) (Result, error) {
	if s.store == nil {
		return Result{}, ErrStoreNotWired
	}

	bucketStart, err := resolveHourBucket(s.now(), at)
	if err != nil {
		return Result{}, err
	}
	from := bucketStart
	to := bucketEnd(bucketStart)

	metrics, err := s.store.Metrics(ctx, from, to)
	if err != nil {
		return Result{}, err
	}
	dims, err := s.store.HourDims(ctx, from, to)
	if err != nil {
		return Result{}, err
	}
	if err := s.store.UpsertHour(ctx, bucketStart, metrics, dims); err != nil {
		return Result{}, err
	}

	// v11 issue #1824: invalidate the analytics report cache after the
	// aggregate tables are committed, so the dashboard stops serving the
	// pre-rollup result. A bump failure is a command failure (fail-closed),
	// matching v11 where RedisCommandException propagates to exit 1.
	if s.bump != nil {
		if err := s.bump.BumpDomain(ctx, CacheDomain); err != nil {
			return Result{}, err
		}
	}

	return Result{BucketStart: bucketStart, Metrics: metrics}, nil
}

// resolveHourBucket returns the canonical hour bucket_start ("Y-m-d H:00:00"):
// the last fully-completed hour when at is empty (v11
// date('Y-m-d H:00:00', strtotime('-1 hour'))), otherwise at truncated to the
// hour after validating it round-trips as "Y-m-d H:i" or "Y-m-d H:i:s".
// A malformed at returns ErrInvalidReference.
func resolveHourBucket(now time.Time, at string) (string, error) {
	if at == "" {
		return truncateToHour(now).Add(-time.Hour).Format(DateTimeLayout), nil
	}
	for _, layout := range []string{HourLayout, DateTimeLayout} {
		if t, err := time.ParseInLocation(layout, at, time.Local); err == nil {
			return truncateToHour(t).Format(DateTimeLayout), nil
		}
	}
	return "", ErrInvalidReference
}

// truncateToHour drops the minute/second/… fields, keeping the local wall-clock
// hour (v11 ->format('Y-m-d H:00:00')).
func truncateToHour(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, t.Location())
}

// bucketEnd returns the exclusive upper bound of the hour window: bucket_start
// + 1 hour (v11 strtotime($bucketStart) + 3600). bucket_start is always on the
// hour, so this cannot fail; the fallback keeps the half-open window safe.
func bucketEnd(bucketStart string) string {
	t, err := time.ParseInLocation(DateTimeLayout, bucketStart, time.Local)
	if err != nil {
		return bucketStart
	}
	return t.Add(time.Hour).Format(DateTimeLayout)
}
