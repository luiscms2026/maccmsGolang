package taxonomy

import (
	"context"
	"strings"
	"sync"
)

// contentTableByMid maps a type mid to its content table, mirroring v11
// TypeService::CONTENT_TABLES. Mids without a mapping (3=topic, 9=role) have no
// content table, so their types never block deletion and their orphans have no
// derived-parent reset.
var contentTableByMid = map[int8]string{
	1:  "vod",
	2:  "art",
	8:  "actor",
	11: "website",
	12: "manga",
}

func ContentTables() map[int8]string {
	result := make(map[int8]string, len(contentTableByMid))
	for mid, table := range contentTableByMid {
		result[mid] = table
	}
	return result
}

// contentRow is the in-memory stand-in for a content-table row (vod/art/actor/
// website/manga) touched by the delete slice: its table name, owning type
// (typeID) and derived parent (typeID1). MemoryStore uses it to model
// TypeService::delete's content count and type_id_1 reset without a database.
type contentRow struct {
	table   string
	typeID  int32
	typeID1 int32
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data.
type MemoryStore struct {
	mu   sync.RWMutex
	byID map[int32]*Type
	// byEn is keyed by strings.ToLower(en), mirroring the case-insensitive
	// `utf8mb4_0900_ai_ci` collation of the `type.en` column.
	byEn map[string]*Type
	// vodParentByType records the last parent id synced to vod.type_id_1 for
	// a mid=1 type, standing in for the `vod` table side effect.
	vodParentByType map[int32]int32
	// content holds synthetic content rows for the delete slice, standing in
	// for the content tables.
	content []contentRow
	next    int32
}

// NewMemoryStore returns an in-memory store seeded with the given types. The
// next assigned id is max(seed ids)+1, or 1 for an empty seed.
func NewMemoryStore(seed ...Type) *MemoryStore {
	m := &MemoryStore{
		byID:            make(map[int32]*Type),
		byEn:            make(map[string]*Type),
		vodParentByType: make(map[int32]int32),
		next:            1,
	}
	for _, t := range seed {
		m.insert(t)
	}
	return m
}

// insert stores a defensive copy of t and advances the id counter.
func (m *MemoryStore) insert(t Type) {
	cp := t
	if cp.ID >= m.next {
		m.next = cp.ID + 1
	}
	m.byID[cp.ID] = &cp
	m.byEn[strings.ToLower(cp.En)] = &cp
}

// FindByEn implements Store.
func (m *MemoryStore) FindByEn(_ context.Context, en string) (*Type, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if t, ok := m.byEn[strings.ToLower(en)]; ok {
		cp := *t
		return &cp, nil
	}
	return nil, nil
}

// Find implements Store.
func (m *MemoryStore) Find(_ context.Context, id int32) (*Type, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if t, ok := m.byID[id]; ok {
		cp := *t
		return &cp, nil
	}
	return nil, nil
}

// HasChildren implements Store.
func (m *MemoryStore) HasChildren(_ context.Context, id int32) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, t := range m.byID {
		if t.Pid == id {
			return true, nil
		}
	}
	return false, nil
}

// Create implements Store. It assigns the next id and stores a defensive copy.
func (m *MemoryStore) Create(_ context.Context, t *Type) (*Type, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Re-check the parent under the write lock — the in-memory analogue of the
	// transaction + lock(true) row lock the GORM adapter owns. The service
	// validates the parent with an unlocked Find first; between that read and
	// this insert a concurrent Delete can remove the parent. Re-checking here
	// closes that check-then-insert window so a child is never left pointing at
	// a removed parent (no orphan).
	if t.Pid != 0 {
		parent, ok := m.byID[t.Pid]
		if !ok || parent.Pid != 0 || parent.Mid != t.Mid {
			return nil, ErrParentInvalid
		}
	}
	cp := *t
	cp.ID = m.next
	m.next++
	m.byID[cp.ID] = &cp
	m.byEn[strings.ToLower(cp.En)] = &cp
	return &cp, nil
}

// SyncVodParent implements Store. It records the derived parent for the vod
// rows whose type_id equals typeID.
func (m *MemoryStore) SyncVodParent(_ context.Context, typeID, parentID int32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.vodParentByType[typeID] = parentID
	return nil
}

// VodParent reports the synced vod.type_id_1 value recorded for typeID, if
// SyncVodParent has been called for it (test/dev helper).
func (m *MemoryStore) VodParent(typeID int32) (int32, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	pid, ok := m.vodParentByType[typeID]
	return pid, ok
}

// Update implements Store. It rewrites the row and keeps the byEn index in
// sync. It returns (nil, nil) when the row does not exist; the service never
// reaches this because it loads the row via Find first.
func (m *MemoryStore) Update(_ context.Context, t *Type) (*Type, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, ok := m.byID[t.ID]
	if !ok {
		return nil, nil
	}
	delete(m.byEn, strings.ToLower(existing.En))
	cp := *t
	m.byID[cp.ID] = &cp
	m.byEn[strings.ToLower(cp.En)] = &cp
	return &cp, nil
}

// Delete implements Deleter, mirroring v11 TypeService::delete's transaction
// body (TypeService.php:518). ids must already be normalized (non-empty,
// positive, de-duplicated) by Service.Delete.
//
// It runs under the store mutex — the in-memory analogue of the transaction +
// lock(true) row locks — and:
//   - fails with ErrNotFound when any id is missing;
//   - fails with ErrTypeHasContent when any type has a content row whose
//     type_id or type_id_1 equals it (in the table mapped by its mid);
//   - otherwise promotes the surviving children (pid in ids, id not in ids) to
//     top-level (pid=0) and resets their content rows' type_id_1 to 0, then
//     removes the deleted rows (and their en index entries).
func (m *MemoryStore) Delete(_ context.Context, ids []int32) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	idSet := make(map[int32]struct{}, len(ids))
	for _, id := range ids {
		idSet[id] = struct{}{}
		if _, ok := m.byID[id]; !ok {
			return ErrNotFound
		}
	}

	// Content check (type_id = id OR type_id_1 = id), per deleted row.
	for _, id := range ids {
		t := m.byID[id]
		table := contentTableByMid[t.Mid]
		if table == "" {
			continue
		}
		for _, c := range m.content {
			if c.table == table && (c.typeID == id || c.typeID1 == id) {
				return ErrTypeHasContent
			}
		}
	}

	// Orphan promotion: surviving children of the deleted set become top-level
	// and their content rows' derived parent is reset to 0 (= new pid).
	for _, child := range m.byID {
		if _, deleted := idSet[child.ID]; deleted {
			continue
		}
		if _, isChild := idSet[child.Pid]; !isChild {
			continue
		}
		table := contentTableByMid[child.Mid]
		if table != "" {
			for i := range m.content {
				if m.content[i].table == table && m.content[i].typeID == child.ID {
					m.content[i].typeID1 = 0
				}
			}
		}
		child.Pid = 0
	}

	// Delete the rows.
	for _, id := range ids {
		t := m.byID[id]
		delete(m.byID, id)
		delete(m.byEn, strings.ToLower(t.En))
	}
	return nil
}

// SeedContent adds a synthetic content row. It is a test/dev helper standing in
// for a row in one of the v11 content tables (vod/art/actor/website/manga);
// table must be one of contentTableByMid's values.
func (m *MemoryStore) SeedContent(table string, typeID, typeID1 int32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.content = append(m.content, contentRow{table: table, typeID: typeID, typeID1: typeID1})
}

// RemoveContent removes the first content row matching (table, typeID). It is a
// test/dev helper standing in for "moving content away" in the delete
// acceptance scenario.
func (m *MemoryStore) RemoveContent(table string, typeID int32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, c := range m.content {
		if c.table == table && c.typeID == typeID {
			m.content = append(m.content[:i], m.content[i+1:]...)
			return
		}
	}
}

// ContentTypeID1 reports the derived parent of the first content row matching
// (table, typeID), for test assertions. It returns (0, false) when no such row
// exists.
func (m *MemoryStore) ContentTypeID1(table string, typeID int32) (int32, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, c := range m.content {
		if c.table == table && c.typeID == typeID {
			return c.typeID1, true
		}
	}
	return 0, false
}

// MoveContent implements Mover, mirroring v11 TypeService::moveContent's
// transaction body (TypeService.php:644). table and ids come from
// Service.MoveContent (already normalized and mid-validated); targetID is a
// positive id not in ids with the same mid. It runs under the store mutex — the
// in-memory analogue of the transaction + row locks — re-reads the target under
// that lock (v11 LOCK IN SHARE MODE for mid=1) and rewrites every content row
// in table whose type_id or type_id_1 matches any source id to type_id =
// targetID and type_id_1 = the target's current pid. Replay is idempotent:
// after the rewrite no row still points at the sources, so a second identical
// call returns 0.
func (m *MemoryStore) MoveContent(_ context.Context, table string, ids []int32, targetID int32) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	target, ok := m.byID[targetID]
	if !ok {
		return 0, ErrNotFound
	}

	idSet := make(map[int32]struct{}, len(ids))
	for _, id := range ids {
		idSet[id] = struct{}{}
	}

	var moved int64
	for i := range m.content {
		c := &m.content[i]
		if c.table != table {
			continue
		}
		_, byType := idSet[c.typeID]
		_, byDerived := idSet[c.typeID1]
		if !byType && !byDerived {
			continue
		}
		c.typeID = targetID
		c.typeID1 = target.Pid
		moved++
	}
	return moved, nil
}

// Compile-time guarantees that MemoryStore satisfies both write capabilities,
// so Service.Delete and Service.MoveContent route to the real in-memory paths
// instead of ErrDeleteUnsupported / ErrMoveUnsupported.
var (
	_ Deleter = (*MemoryStore)(nil)
	_ Mover   = (*MemoryStore)(nil)
)
