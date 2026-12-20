package themedisplaysyncannex

import (
	"context"
	"sort"
	"sync"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

// Store is the persistence boundary over the `annex` ledger this command needs:
// the disk+path lookup, the mid list, the claim/release reference writes
// (v11 AnnexService::claimReference / ::releaseReference) and a transaction
// boundary for the whole pass. A GORM adapter implements it in production
// (gorm_store.go); MemoryStore backs tests and local development.
type Store interface {
	// FindByDiskPath returns the row with the given disk and path, or nil when
	// none (v11 `where('disk',...)->where('path',...)->find()`).
	FindByDiskPath(ctx context.Context, disk, path string) (*annex.Record, error)
	// ListByMID returns at most MaxReferences+1 rows with the given MID, ordered
	// by id ascending (v11 `where('mid',...)->order('id')->limit(MAX+1)`). The
	// caller treats a full MaxReferences+1 result as a safety-cap breach.
	ListByMID(ctx context.Context, mid int32) ([]annex.Record, error)
	// ClaimReference sets mid/rid on the row, but only while the row is still
	// unreferenced (MID==0 && RID==0, stored as SQL NULL). It reports whether it
	// actually claimed — an already-referenced row (by any domain) is left
	// untouched, matching v11 claimReference's "一个附件只记一处域引用".
	ClaimReference(ctx context.Context, id int64, mid int32, rid int64) (bool, error)
	// ReleaseReference clears mid/rid on the row, but only when the row currently
	// holds exactly (mid, rid). It reports whether it actually released.
	ReleaseReference(ctx context.Context, id int64, mid int32, rid int64) (bool, error)
	// WithinTx runs fn against this store atomically. For the GORM adapter this
	// is a database transaction (a fn error rolls the whole pass back); for
	// MemoryStore it runs fn directly.
	WithinTx(ctx context.Context, fn func(Store) error) error
}

// MemoryStore is an in-memory Store for tests and local development only. It is
// not shared across processes and must not be used to persist real data.
type MemoryStore struct {
	mu   sync.RWMutex
	rows map[int64]*annex.Record
	next int64

	failFind  error
	failList  error
	failClaim error
	failRel   error
}

// NewMemoryStore returns an in-memory store seeded with the given rows. The next
// assigned id is max(seed ids)+1, or 1 for an empty seed.
func NewMemoryStore(seed ...annex.Record) *MemoryStore {
	m := &MemoryStore{rows: make(map[int64]*annex.Record), next: 1}
	for _, r := range seed {
		m.insert(r)
	}
	return m
}

func (m *MemoryStore) insert(r annex.Record) {
	cp := r
	if cp.ID >= m.next {
		m.next = cp.ID + 1
	}
	m.rows[cp.ID] = &cp
}

// FindByDiskPath implements Store.
func (m *MemoryStore) FindByDiskPath(_ context.Context, disk, path string) (*annex.Record, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.failFind != nil {
		return nil, m.failFind
	}
	for _, r := range m.rows {
		if r.Disk == disk && r.Path == path {
			return cloneRecord(r), nil
		}
	}
	return nil, nil
}

// ListByMID implements Store: at most MaxReferences+1 rows with the given MID,
// ordered by id ascending (mirroring v11's limit so a runaway ledger is bounded
// and detected rather than fully loaded).
func (m *MemoryStore) ListByMID(_ context.Context, mid int32) ([]annex.Record, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.failList != nil {
		return nil, m.failList
	}
	var out []annex.Record
	for _, r := range m.rows {
		if r.MID == mid {
			out = append(out, *cloneRecord(r))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if len(out) > MaxReferences+1 {
		out = out[:MaxReferences+1]
	}
	return out, nil
}

// ClaimReference implements Store: sets mid/rid only while the row is still
// unreferenced (MID==0 && RID==0), matching v11 claimReference.
func (m *MemoryStore) ClaimReference(_ context.Context, id int64, mid int32, rid int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failClaim != nil {
		return false, m.failClaim
	}
	r, ok := m.rows[id]
	if !ok {
		return false, nil
	}
	if r.MID != 0 || r.RID != 0 {
		return false, nil
	}
	r.MID = mid
	r.RID = rid
	return true, nil
}

// ReleaseReference implements Store: clears mid/rid only when the row currently
// holds exactly (mid, rid), matching v11 releaseReference.
func (m *MemoryStore) ReleaseReference(_ context.Context, id int64, mid int32, rid int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failRel != nil {
		return false, m.failRel
	}
	r, ok := m.rows[id]
	if !ok {
		return false, nil
	}
	if r.MID != mid || r.RID != rid {
		return false, nil
	}
	r.MID = 0
	r.RID = 0
	return true, nil
}

// WithinTx implements Store. MemoryStore is not shared across processes and its
// individual writes are already atomic, so it runs fn directly; rollback-on-error
// is exercised against the GORM adapter in gorm_store_test.go.
func (m *MemoryStore) WithinTx(_ context.Context, fn func(Store) error) error {
	return fn(m)
}

// FailFind makes FindByDiskPath return err without a result.
func (m *MemoryStore) FailFind(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failFind = err
}

// FailList makes ListByMID return err without a result.
func (m *MemoryStore) FailList(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failList = err
}

// FailClaim makes ClaimReference return (false, err).
func (m *MemoryStore) FailClaim(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failClaim = err
}

// FailRelease makes ReleaseReference return (false, err).
func (m *MemoryStore) FailRelease(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failRel = err
}

// Row returns the stored row for id and whether it exists. It is a test helper.
func (m *MemoryStore) Row(id int64) (*annex.Record, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r, ok := m.rows[id]
	if !ok {
		return nil, false
	}
	return cloneRecord(r), true
}

// Count returns the number of rows held. It is a test helper.
func (m *MemoryStore) Count() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.rows)
}

func cloneRecord(r *annex.Record) *annex.Record {
	cp := *r
	return &cp
}
