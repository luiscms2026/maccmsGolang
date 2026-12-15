// Package visibility implements the D13 live-channel on/off-shelf (上下架)
// visibility slice: the single-condition public-visibility predicate
// (live.status=1) and the id resolution that folds "missing" and "off-shelf"
// into one invisible result. It mirrors v11 LivePublicService::visibleQuery /
// detail (app/common/service/LivePublicService.php) and
// LiveCounterService::isVisible (app/common/service/LiveCounterService.php).
//
// v11 live visibility is a single condition: status=1. It deliberately does
// NOT depend on the owning category's status, on whether the channel has a
// category at all (cate_id=0 is still visible, issue #1388), or on is_locked
// (a marker that plays no part in visibility). The `live` table has no
// recycled_at column (no recycle bin, physical delete only), so there is no
// soft-delete condition either. These are exactly the three non-conditions the
// PHP code documents next to `where('status', 1)`.
//
// The package is self-contained and side-effect free. Persistence is expressed
// through the Store interface so a later GORM adapter can plug the `live` table
// without touching this package; until then tests run against an in-memory
// store with synthetic values. No database, cache or network is touched.
//
// Out of scope for this slice and left to the integrator: the list query
// (WHERE status=1 + ordering), the detail field assembly (urls by sort ASC),
// the 300s hit-visible Valkey cache and bumpDomain('live') invalidation, and
// the counter buffer/rolling (hits day/week/month) — those are the list/detail
// and counter slices, not visibility.
package visibility

import (
	"context"
	"errors"
	"sync"
)

// Status is the two-state on/off-shelf status of a live channel (live.status,
// tinyint: 0=停用/off-shelf, 1=启用/on-shelf). There is no draft/audit/recycle
// intermediate state in the live domain.
type Status int8

const (
	// StatusDisabled is 停用 (0): the channel is off-shelf and invisible on the
	// public API/SSR.
	StatusDisabled Status = 0
	// StatusEnabled is 启用 (1): the channel is on-shelf and publicly visible.
	StatusEnabled Status = 1
)

// Valid reports whether the status is one of the two defined states.
func (s Status) Valid() bool {
	return s == StatusDisabled || s == StatusEnabled
}

// String returns a stable name for the status, for error/debug output only.
func (s Status) String() string {
	switch s {
	case StatusDisabled:
		return "disabled"
	case StatusEnabled:
		return "enabled"
	default:
		return "invalid"
	}
}

// Visible reports whether a live channel is publicly visible: status==1. This
// is the ONLY condition v11 applies — LivePublicService::visibleQuery() is
// `Db::name('live')->where('status', 1)` — and it deliberately ignores
// cate_id, the owning category's status, is_locked and any (non-existent)
// recycled_at. Callers that carry a full live row simply pass its Status here.
func Visible(status Status) bool {
	return status == StatusEnabled
}

// CodeNotFound is the v11 machine code for the 404 raised by the public detail
// and hit endpoints (ErrorCode::NotFound → HTTP 404).
const CodeNotFound = "not_found"

// ErrNotFound mirrors v11 ErrorCode::NotFound (404): the public detail
// (`GET /api/lives/{id}`) and hit (`POST /api/lives/{id}/hit`) endpoints do
// not distinguish "does not exist" from "exists but off-shelf" — both are
// rejected with a single 404.
var ErrNotFound = errors.New("live_visibility: not_found")

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	default:
		return ""
	}
}

// Store is the persistence boundary for visibility resolution. A GORM adapter
// implements it in production against the `live` table; MemoryStore backs tests
// and local dev.
type Store interface {
	// FindStatus returns the live channel's status for id and whether a row
	// with that id exists. A missing row yields (0, false, nil); only a storage
	// failure yields a non-nil error. This mirrors v11
	// `Db::name('live')->where('id', $id)->field(['status'])->find()` and the
	// `$row !== null` check in LiveCounterService::isVisible.
	FindStatus(ctx context.Context, id uint32) (Status, bool, error)
}

// Service implements the D13 live on/off-shelf visibility slice.
type Service struct {
	store Store
}

// New returns a Service backed by the given store.
func New(store Store) *Service {
	return &Service{store: store}
}

// Visible reports whether the channel id is publicly visible: the row exists
// and its status is enabled. A missing row and an off-shelf row both report
// false with a nil error — exactly v11 LiveCounterService::isVisible, which
// folds "not found" and "disabled" into a single invisible result. A storage
// failure is passed through untouched.
func (s *Service) Visible(ctx context.Context, id uint32) (bool, error) {
	status, found, err := s.store.FindStatus(ctx, id)
	if err != nil {
		return false, err
	}
	return found && Visible(status), nil
}

// Resolve returns the status for a visible channel and ErrNotFound for a
// missing or off-shelf channel. The two failures are deliberately
// indistinguishable (both ErrNotFound), matching v11 LivePublicService::detail
// and LiveCounterService::hit, which 404 without telling "not exists" apart
// from "exists but disabled". A storage failure is passed through untouched.
func (s *Service) Resolve(ctx context.Context, id uint32) (Status, error) {
	status, found, err := s.store.FindStatus(ctx, id)
	if err != nil {
		return 0, err
	}
	if !found || !Visible(status) {
		return status, ErrNotFound
	}
	return status, nil
}

// MemoryStore is an in-memory Store for tests and local development only. It
// is not shared across processes and must not be used to persist real data.
type MemoryStore struct {
	mu     sync.RWMutex
	status map[uint32]Status
}

// NewMemoryStore returns an in-memory store seeded with the given id→status
// pairs. A nil seed yields an empty store.
func NewMemoryStore(seed map[uint32]Status) *MemoryStore {
	m := &MemoryStore{status: make(map[uint32]Status, len(seed))}
	for id, s := range seed {
		m.status[id] = s
	}
	return m
}

// FindStatus implements Store.
func (m *MemoryStore) FindStatus(_ context.Context, id uint32) (Status, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.status[id]
	return s, ok, nil
}
