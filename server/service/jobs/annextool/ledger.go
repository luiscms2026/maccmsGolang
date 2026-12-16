package annextool

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

// Ledger is the annex-table persistence surface this package needs. It embeds
// the annex.Store contract (FindByID/Create/UpdateObject/Delete/
// ListUnreferenced) and adds the batch/scan queries the browse, batch-delete
// and verify/init/scan tools rely on. A GORM adapter implements it in
// production; MemoryLedger backs tests and local dev.
type Ledger interface {
	annex.Store

	// ListByIDs returns the rows matching ids, ordered by id ascending. Rows
	// that do not exist are omitted.
	ListByIDs(ctx context.Context, ids []int64) ([]annex.Record, error)
	// ListByPaths returns the rows matching any of paths, ordered by id
	// ascending. Rows that do not exist are omitted.
	ListByPaths(ctx context.Context, paths []string) ([]annex.Record, error)
	// ListAll returns every row ordered by id ascending (verify preview).
	ListAll(ctx context.Context) ([]annex.Record, error)
	// Paths returns the set of existing paths (init/scan preview dedupe).
	Paths(ctx context.Context) (map[string]struct{}, error)
	// ExistsDiskPath reports whether a row exists for disk+path (init/scan
	// execute re-check).
	ExistsDiskPath(ctx context.Context, disk, path string) (bool, error)
}

// MemoryLedger is an in-memory Ledger for tests and local dev. It holds annex
// rows in a map and assigns ids. It must not be used to persist real data.
type MemoryLedger struct {
	mu   sync.RWMutex
	byID map[int64]*annex.Record
	next int64
}

// NewMemoryLedger returns an in-memory ledger seeded with the given rows. The
// next assigned id is max(seed ids)+1, or 1 for an empty seed.
func NewMemoryLedger(seed ...annex.Record) *MemoryLedger {
	m := &MemoryLedger{byID: make(map[int64]*annex.Record), next: 1}
	for _, r := range seed {
		m.insert(r)
	}
	return m
}

func (m *MemoryLedger) insert(r annex.Record) {
	cp := r
	if cp.ID >= m.next {
		m.next = cp.ID + 1
	}
	m.byID[cp.ID] = &cp
}

func cloneRecord(r *annex.Record) *annex.Record {
	cp := *r
	return &cp
}

// FindByID implements annex.Store.
func (m *MemoryLedger) FindByID(_ context.Context, id int64) (*annex.Record, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if r, ok := m.byID[id]; ok {
		return cloneRecord(r), nil
	}
	return nil, nil
}

// Create implements annex.Store.
func (m *MemoryLedger) Create(_ context.Context, rec *annex.Record) (*annex.Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *rec
	cp.ID = m.next
	m.next++
	m.byID[cp.ID] = &cp
	return cloneRecord(&cp), nil
}

// UpdateObject implements annex.Store.
func (m *MemoryLedger) UpdateObject(_ context.Context, id int64, path, hash string, size int64, mime, ext string) (*annex.Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.byID[id]
	if !ok {
		return nil, annex.ErrNotFound
	}
	r.Path = path
	r.Hash = hash
	r.Size = size
	r.MIME = mime
	r.Ext = ext
	return cloneRecord(r), nil
}

// Delete implements annex.Store.
func (m *MemoryLedger) Delete(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.byID, id)
	return nil
}

// ListUnreferenced implements annex.Store.
func (m *MemoryLedger) ListUnreferenced(_ context.Context, before time.Time) ([]annex.Record, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []annex.Record
	for _, r := range m.byID {
		if r.MID == annex.MidNone && r.CreatedAt.Before(before) {
			out = append(out, *cloneRecord(r))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// ListByIDs implements Ledger.
func (m *MemoryLedger) ListByIDs(_ context.Context, ids []int64) ([]annex.Record, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []annex.Record
	for _, id := range ids {
		if r, ok := m.byID[id]; ok {
			out = append(out, *cloneRecord(r))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// ListByPaths implements Ledger.
func (m *MemoryLedger) ListByPaths(_ context.Context, paths []string) ([]annex.Record, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	want := make(map[string]struct{}, len(paths))
	for _, p := range paths {
		want[p] = struct{}{}
	}
	var out []annex.Record
	for _, r := range m.byID {
		if _, ok := want[r.Path]; ok {
			out = append(out, *cloneRecord(r))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// ListAll implements Ledger.
func (m *MemoryLedger) ListAll(_ context.Context) ([]annex.Record, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]annex.Record, 0, len(m.byID))
	for _, r := range m.byID {
		out = append(out, *cloneRecord(r))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Paths implements Ledger.
func (m *MemoryLedger) Paths(_ context.Context) (map[string]struct{}, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]struct{}, len(m.byID))
	for _, r := range m.byID {
		out[r.Path] = struct{}{}
	}
	return out, nil
}

// ExistsDiskPath implements Ledger.
func (m *MemoryLedger) ExistsDiskPath(_ context.Context, disk, path string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, r := range m.byID {
		if r.Disk == disk && r.Path == path {
			return true, nil
		}
	}
	return false, nil
}

// RowCount returns the number of rows currently held (test helper).
func (m *MemoryLedger) RowCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.byID)
}

// IDs returns the held row ids in ascending order (test helper).
func (m *MemoryLedger) IDs() []int64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ids := make([]int64, 0, len(m.byID))
	for id := range m.byID {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}
