package imagefetch

import (
	"context"
	"fmt"
	"sync"
)

// FailureStore is the image_sync_failure ledger boundary (v11
// ImageSyncFailureRecorder over the image_sync_failure table). Record upserts
// one row keyed by (mid, rid, field) with attempts+1 — mirroring v11's
// `INSERT ... ON DUPLICATE KEY UPDATE attempts = attempts + 1`, so a repeated
// failure accumulates attempts instead of inserting a duplicate row. A GORM
// adapter implements it in production; MemoryFailureStore backs tests.
type FailureStore interface {
	Record(ctx context.Context, mid int, rid int64, field, url, reason string) error
	Clear(ctx context.Context, mid int, rid int64, field string) error
	Has(ctx context.Context, mid int, rid int64, field string) (bool, error)
}

// ImageSyncFailureRecorder wraps the image_sync_failure ledger with the v11
// ImageSyncFailureRecorder API: RecordFailure on a fetch failure, ClearFailure
// on success, HasFailure for the admin `pic=sync_failed` filter. The content
// field itself is never modified — v11 deliberately replaced the v10 `#err`
// URL marker with this ledger.
type ImageSyncFailureRecorder struct {
	store FailureStore
}

// NewImageSyncFailureRecorder returns a recorder over the given store. A nil
// store falls back to a no-op recorder (nothing recorded, nothing reported
// failed), matching this codebase's nil-dependency stance.
func NewImageSyncFailureRecorder(store FailureStore) *ImageSyncFailureRecorder {
	if store == nil {
		store = noopFailureStore{}
	}
	return &ImageSyncFailureRecorder{store: store}
}

// RecordFailure upserts the failure row for (mid, rid, field).
func (r *ImageSyncFailureRecorder) RecordFailure(ctx context.Context, mid int, rid int64, field, url, reason string) error {
	return r.store.Record(ctx, mid, rid, field, url, reason)
}

// ClearFailure deletes the failure row for (mid, rid, field).
func (r *ImageSyncFailureRecorder) ClearFailure(ctx context.Context, mid int, rid int64, field string) error {
	return r.store.Clear(ctx, mid, rid, field)
}

// HasFailure reports whether (mid, rid, field) has a recorded failure.
func (r *ImageSyncFailureRecorder) HasFailure(ctx context.Context, mid int, rid int64, field string) (bool, error) {
	return r.store.Has(ctx, mid, rid, field)
}

// noopFailureStore is the nil-store fallback: nothing recorded, nothing
// reported failed.
type noopFailureStore struct{}

func (noopFailureStore) Record(context.Context, int, int64, string, string, string) error {
	return nil
}
func (noopFailureStore) Clear(context.Context, int, int64, string) error { return nil }
func (noopFailureStore) Has(context.Context, int, int64, string) (bool, error) {
	return false, nil
}

// failureRow is the recorded state for one (mid, rid, field) key.
type failureRow struct {
	URL      string
	Reason   string
	Attempts int
}

// MemoryFailureStore is an in-memory FailureStore for tests and local dev. It
// tracks (mid, rid, field) → {url, reason, attempts} and mirrors the v11
// attempts+1 upsert semantics. It must not be used to persist real data.
type MemoryFailureStore struct {
	mu   sync.RWMutex
	rows map[string]failureRow
}

// NewMemoryFailureStore returns an empty in-memory failure store.
func NewMemoryFailureStore() *MemoryFailureStore {
	return &MemoryFailureStore{rows: make(map[string]failureRow)}
}

func failureKey(mid int, rid int64, field string) string {
	return fmt.Sprintf("%d|%d|%s", mid, rid, field)
}

// Record implements FailureStore with attempts+1 upsert semantics.
func (m *MemoryFailureStore) Record(_ context.Context, mid int, rid int64, field, url, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := failureKey(mid, rid, field)
	row := m.rows[k]
	row.URL = url
	row.Reason = reason
	row.Attempts++
	m.rows[k] = row
	return nil
}

// Clear implements FailureStore.
func (m *MemoryFailureStore) Clear(_ context.Context, mid int, rid int64, field string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.rows, failureKey(mid, rid, field))
	return nil
}

// Has implements FailureStore.
func (m *MemoryFailureStore) Has(_ context.Context, mid int, rid int64, field string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.rows[failureKey(mid, rid, field)]
	return ok, nil
}

// Get returns the recorded row for (mid, rid, field) and whether it exists
// (test helper).
func (m *MemoryFailureStore) Get(mid int, rid int64, field string) (failureRow, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	row, ok := m.rows[failureKey(mid, rid, field)]
	return row, ok
}

// Len returns the number of recorded failures (test helper).
func (m *MemoryFailureStore) Len() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.rows)
}
