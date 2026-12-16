// Package relations write-back slice: Replace mirrors v11
// ContentRelationService::write() (app/common/service/ContentRelationService.php),
// the delete-then-insert whole-source replacement of content_relation rows.
//
// The package is self-contained: persistence is expressed through the Store
// interface so a later GORM adapter can plug the `content_relation` table
// (delete by src_mid/src_id, then insert with sort=index, inside the caller's
// write transaction) without touching this package. Tests run against the
// in-memory store with synthetic values only; no database, network or real data
// is involved.
//
// The UK (src_mid, src_id, dst_mid, dst_id, dst_name) is satisfied by
// construction: Normalize de-duplicates each batch by exactly that key (the
// "id:" / "name:" namespaces), and Replace deletes the source's existing rows
// before inserting, so a re-submitted batch never violates the unique index nor
// accumulates rows (idempotent).
package relations

import (
	"context"
	"sync"
)

// Store is the persistence boundary for the content_relation write-back slice.
// A GORM adapter implements it in production (delete-then-insert inside the
// caller's write transaction, mirroring v11 ContentRelationService::write);
// MemoryStore backs tests and local development.
type Store interface {
	// Replace atomically replaces every content_relation row for (srcMid,
	// srcID) with items in the given order. The first item gets sort=0, the
	// second sort=1, and so on. It must be atomic: on any error no row is
	// deleted or inserted.
	Replace(ctx context.Context, srcMid Mid, srcID uint32, items []Item) error
	// Read returns the persisted items for (srcMid, srcID), ordered by sort
	// ascending then id ascending (mirroring v11 ContentRelationService::read).
	Read(ctx context.Context, srcMid Mid, srcID uint32) ([]Item, error)
}

// Service implements the D03 content_relation write-back slice. Replace
// validates and de-duplicates the raw items with the same rules as Normalize
// (MaxRelations cap, allowed dst_mid set, dst_id row-existence via the
// injected Exists hook, dst_name trimming/length/comma) and then atomically
// replaces the source's rows, preserving the normalized order as `sort`.
type Service struct {
	store   Store
	allowed []Mid
	exists  Exists
}

// New returns a Service backed by store. allowed restricts the accepted
// dst_mid values (the per-content-type target set); see Normalize. exists is
// the row-existence hook for ID-form targets and may be nil (see Exists).
func New(store Store, allowed []Mid, exists Exists) *Service {
	return &Service{store: store, allowed: allowed, exists: exists}
}

// Replace validates and silently de-duplicates items via Normalize, then
// atomically replaces every content_relation row for (srcMid, srcID) with the
// result. On any validation error it returns the error unchanged and performs
// no write (the HTTP adapter maps every such error to a 422 validation
// failure). The normalized order becomes the `sort` order (first item sort=0).
// Re-running Replace with the same items is idempotent: delete-then-insert
// never accumulates rows, and an empty (or fully de-duplicated-away) result
// clears all of the source's relations.
func (s *Service) Replace(ctx context.Context, srcMid Mid, srcID uint32, items []Input) error {
	norm, err := Normalize(ctx, items, s.allowed, s.exists)
	if err != nil {
		return err
	}
	return s.store.Replace(ctx, srcMid, srcID, norm)
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. The UK (src_mid, src_id, dst_mid, dst_id, dst_name) is
// satisfied by construction (see the package comment) and is therefore not
// re-checked here.
type MemoryStore struct {
	mu   sync.RWMutex
	rows []memoryRow
}

// memoryRow is one persisted content_relation row kept by MemoryStore. srcMid
// and srcID are duplicated per row (rather than nested by key) so Read can be a
// simple ordered scan.
type memoryRow struct {
	srcMid Mid
	srcID  uint32
	item   Item
	sort   int
}

// NewMemoryStore returns an empty in-memory Store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{}
}

// Replace implements Store. It removes every existing row for (srcMid, srcID),
// then appends the new items with sort = slice index, so the store's slice
// order is already sort order for the source.
func (m *MemoryStore) Replace(_ context.Context, srcMid Mid, srcID uint32, items []Item) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]memoryRow, 0, len(m.rows)+len(items))
	for _, r := range m.rows {
		if r.srcMid == srcMid && r.srcID == srcID {
			continue
		}
		out = append(out, r)
	}
	for sort, it := range items {
		out = append(out, memoryRow{srcMid: srcMid, srcID: srcID, item: it, sort: sort})
	}
	m.rows = out
	return nil
}

// Read implements Store. Rows for (srcMid, srcID) are appended in sort order by
// Replace, so a linear scan already returns them sorted by sort ascending.
func (m *MemoryStore) Read(_ context.Context, srcMid Mid, srcID uint32) ([]Item, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []Item
	for _, r := range m.rows {
		if r.srcMid == srcMid && r.srcID == srcID {
			out = append(out, r.item)
		}
	}
	return out, nil
}
