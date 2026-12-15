// Package counter implements the D13 live-channel click-count wiring (v11
// LiveCounterService::hit, app/common/service/LiveCounterService.php) plus the
// two 16-domain buffer/flush contracts it plugs into: the CounterBuffer
// live_hits peek/incr and the shared ContentHitsFlusher(rolling=false) flush
// (v11 LiveHitsFlusher, app/common/buffer/flusher/LiveHitsFlusher.php).
//
// It does NOT re-implement the pure rules earlier slices already delivered:
//
//   - the persisted snapshot read and the asymmetric transforms — Roll (the
//     rolling echo) and Merge (the non-rolling flush merge, day/week/month
//     never reset) — live in server/service/live/hits;
//   - the single-condition visibility fold (status==1; missing ≡ off-shelf ≡
//     one 404) lives in server/service/live/visibility.
//
// This package only wires those rules to the buffer and the flush:
//
//   - Hit (POST /api/lives/{id}/hit): 300s hit-visible cache → visibility
//     resolve (404 when invisible/missing) → snapshot read → CounterBuffer
//     peek (BEFORE incr, v11 HitsRoller) → incr('live_hits', id, 'hits') →
//     hits.Roll echo of {hits, hits_day, hits_week, hits_month}.
//   - Flush (BufferFlushService::flush('live_hits') contract): drain the
//     buffered id→n chunks and hand them to the shared
//     ContentHitsFlusher(rolling=false) — a non-rolling merge that increments
//     all four counters unconditionally and drops ids that no longer exist
//     (UPDATE ... JOIN never re-inserts a deleted channel).
//
// The buffer, the hit-visible cache and the flush are expressed as interfaces
// so the 16-domain Valkey CounterBuffer / CacheKey and the shared
// ContentHitsFlusher adapter can be plugged in by the integrator without
// editing this package; MemoryBuffer / MemoryCache / SQLFlusher back tests and
// local development. The Service itself touches no database, cache or network.
package counter

import (
	"context"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/live/hits"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/visibility"
)

// BufferName is the CounterBuffer name registered for live hits (v11
// LiveHitsFlusher::__construct → 'live_hits').
const BufferName = "live_hits"

// BufferField is the single counter field under BufferName (v11
// CounterBuffer::incr('live_hits', id, 'hits')).
const BufferField = "hits"

// VisibleCacheTTL is the hit-visible cache TTL (v11
// LiveCounterService::CACHE_TTL = 300 seconds).
const VisibleCacheTTL = 300 * time.Second

// ErrNotFound is the 404 sentinel for a missing or off-shelf channel. It is
// aliased from the visibility slice so every caller observes the same error
// and machine code; v11 does not tell "not exists" apart from "off-shelf".
var ErrNotFound = visibility.ErrNotFound

// Code returns the v11 machine code for err ("not_found" for ErrNotFound, ""
// otherwise), delegating to the visibility slice.
func Code(err error) string { return visibility.Code(err) }

// Echo is the hit response body: the four counters after this hit (v11
// HitsRoller::roll — hits, hits_day, hits_week, hits_month). hits_at is
// deliberately not serialized.
type Echo struct {
	Hits      uint32 `json:"hits"`
	HitsDay   uint32 `json:"hits_day"`
	HitsWeek  uint32 `json:"hits_week"`
	HitsMonth uint32 `json:"hits_month"`
}

// echoFrom drops hits_at from a hits.Snapshot, keeping only the four counters.
func echoFrom(s hits.Snapshot) Echo {
	return Echo{Hits: s.Hits, HitsDay: s.HitsDay, HitsWeek: s.HitsWeek, HitsMonth: s.HitsMonth}
}

// Resolver resolves a channel's visibility for the hit gate (v11
// LiveCounterService::isVisible folding into visibility.Resolve): the channel
// status for a visible id, ErrNotFound for a missing or off-shelf id.
// visibility.Service satisfies it.
type Resolver interface {
	Resolve(ctx context.Context, id uint32) (visibility.Status, error)
}

// Snapshotter reads the persisted counter snapshot (v11 HitsRoller::snapshot).
// hits.Service satisfies it.
type Snapshotter interface {
	Snapshot(ctx context.Context, id uint32) (hits.Snapshot, error)
}

// Buffer is the CounterBuffer contract for the live_hits counter: Peek reads
// the buffered not-yet-flushed increment for a channel (0 on Valkey
// degradation, v11 CounterBuffer::peek), Incr adds one hit (a no-op on Valkey
// degradation, v11 CounterBuffer::incr), DrainAll returns and clears every
// pending id→n increment so a flush can persist them, and Restore merges
// previously drained chunks back into the buffer so a failed flush can be
// retried without losing or double-counting a hit. The production adapter is
// the 16-domain Valkey CounterBuffer; MemoryBuffer backs tests.
type Buffer interface {
	Peek(ctx context.Context, id uint32) uint32
	Incr(ctx context.Context, id uint32, by uint32)
	DrainAll(ctx context.Context) (map[uint32]uint32, error)
	// Restore returns previously drained chunks back into the pending buffer,
	// merging (adding, not overwriting) with any increments that landed after
	// DrainAll. It is the recovery half of a failed flush: because the flush
	// write is atomic, a failure left the persisted row unchanged, so a retry
	// applies each restored hit exactly once. It mirrors v11's RENAME flow
	// where a concurrent hit lands in a fresh buffer and is never lost.
	Restore(ctx context.Context, chunks map[uint32]uint32)
}

// VisibilityCache is the 300s hit-visible cache (v11 CacheKey make/get/put in
// LiveCounterService::isVisible). Get returns (value, found) so a cached
// "false" stays distinguishable from "not cached"; Set stores for
// VisibleCacheTTL. The production adapter is the 16-domain Valkey CacheKey;
// MemoryCache backs tests.
type VisibilityCache interface {
	Get(ctx context.Context, id uint32) (visible bool, found bool)
	Set(ctx context.Context, id uint32, visible bool)
}

// Flusher is the shared ContentHitsFlusher(rolling=false) contract for the
// live table: UpsertChunk persists each id→n buffered chunk with the
// non-rolling merge (all four counters + hits_at), skipping n==0 rows and
// dropping ids that no longer exist (UPDATE ... JOIN never re-inserts).
// SQLFlusher is the GORM adapter. UpsertChunk must be atomic: a non-nil error
// means nothing was persisted (the whole chunk is written in one transaction),
// which is what makes the Flush recovery — restore-then-retry — apply each hit
// exactly once instead of double-counting.
type Flusher interface {
	UpsertChunk(ctx context.Context, chunks map[uint32]uint32) error
}

// Service is the D13 live-channel click-count wiring: Hit runs the request
// path (visibility → snapshot → peek → incr → roll echo), Flush runs the
// buffer flush path (drain → upsert). It holds no database, cache or network
// state; every dependency is injected.
type Service struct {
	resolve  Resolver
	snapshot Snapshotter
	buffer   Buffer
	cache    VisibilityCache
	flusher  Flusher
	now      func() time.Time
}

// Option configures a Service.
type Option func(*Service)

// WithClock overrides the time source used for the roll echo and the flush
// merge (v11 time() / NOW()). It is a test hook; production uses time.Now.
func WithClock(now func() time.Time) Option {
	return func(s *Service) { s.now = now }
}

// New returns a Service wired with the given dependencies.
func New(resolve Resolver, snapshot Snapshotter, buffer Buffer, cache VisibilityCache, flusher Flusher, opts ...Option) *Service {
	s := &Service{
		resolve:  resolve,
		snapshot: snapshot,
		buffer:   buffer,
		cache:    cache,
		flusher:  flusher,
		now:      time.Now,
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Hit records one hit for a live channel and returns the four-counter echo.
//
// Order matters, exactly as in v11 LiveCounterService::hit: the visibility
// gate runs first (missing/off-shelf → ErrNotFound), then the persisted
// snapshot and the buffered increment are read BEFORE incr — reading them
// after incr would double-count the hit under a synchronous buffer driver.
//
// A buffer read/incr failure is already degraded inside the Buffer (v11
// CounterBuffer swallows Valkey failures and peeks 0), so the Buffer methods
// carry no error and Hit only fails on a visibility/not-found or a real
// storage error from the snapshot read.
func (s *Service) Hit(ctx context.Context, id uint32) (Echo, error) {
	visible, err := s.visible(ctx, id)
	if err != nil {
		return Echo{}, err
	}
	if !visible {
		return Echo{}, ErrNotFound
	}

	snap, err := s.snapshot.Snapshot(ctx, id)
	if err != nil {
		return Echo{}, err
	}

	pending := s.buffer.Peek(ctx, id)
	s.buffer.Incr(ctx, id, 1)

	return echoFrom(hits.Roll(snap, pending, s.now())), nil
}

// Flush drains the buffered live_hits increments and persists them through the
// shared ContentHitsFlusher(rolling=false). It is the live-domain slice of
// v11 BufferFlushService::flush('live_hits'); the full flush orchestration
// (lock, batching, crash recovery, buffer_flush_log) belongs to the 16-domain
// BufferFlushService and is not re-implemented here.
func (s *Service) Flush(ctx context.Context) error {
	chunks, err := s.buffer.DrainAll(ctx)
	if err != nil {
		return err
	}
	if len(chunks) == 0 {
		return nil
	}
	if err := s.flusher.UpsertChunk(ctx, chunks); err != nil {
		// Recovery (in-process slice of v11 BufferFlushService's crash point B):
		// DrainAll cleared the buffer before the write, so a failed write would
		// otherwise lose the drained increments. Restore merges them back into
		// the buffer — adding, not overwriting, so concurrent hits that landed
		// after DrainAll (e.g. from a second node) are preserved. UpsertChunk is
		// atomic (all-or-nothing), so the failed flush left the persisted row
		// unchanged and a retry applies each hit exactly once: no double count.
		s.buffer.Restore(ctx, chunks)
		return err
	}
	return nil
}

// visible applies the 300s hit-visible cache around the visibility resolve.
// It mirrors v11 LiveCounterService::isVisible: a cached hit skips the query,
// a cache miss resolves and stores the boolean (true AND false are both cached,
// which is why Get returns a found flag).
func (s *Service) visible(ctx context.Context, id uint32) (bool, error) {
	if v, ok := s.cache.Get(ctx, id); ok {
		return v, nil
	}
	_, err := s.resolve.Resolve(ctx, id)
	switch {
	case err == nil:
		s.cache.Set(ctx, id, true)
		return true, nil
	case errors.Is(err, ErrNotFound):
		s.cache.Set(ctx, id, false)
		return false, nil
	default:
		return false, err
	}
}

// Compile-time assertions that the delivered services satisfy the injected
// contracts, so the integrator can pass *visibility.Service / *hits.Service
// directly.
var (
	_ Resolver    = (*visibility.Service)(nil)
	_ Snapshotter = (*hits.Service)(nil)
)
