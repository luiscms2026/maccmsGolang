package typedupe

import (
	"context"
	"encoding/json"
	"sort"
	"sync"
	"time"
)

// contentRow is the in-memory stand-in for a content-table row
// (vod/art/actor/website/manga) touched by the clean slice: its table name,
// owning type (typeID) and derived parent (typeID1). MemoryStore uses it to
// model the type_id / type_id_1 re-pointing without a database.
type contentRow struct {
	table   string
	typeID  int32
	typeID1 int32
}

// backupRow is the in-memory stand-in for a type_clean_backup row.
type backupRow struct {
	id           int32
	adminID      int32
	deletedCount int
	payload      BackupPayload
	createdAt    time.Time
}

// MemoryStore is an in-memory Store and Cleaner. It is intended for tests and
// local development only; it is not shared across processes and must not be
// used to persist real data.
type MemoryStore struct {
	mu           sync.RWMutex
	byID         map[int32]*Type
	content      []contentRow
	i18n         []I18n
	backups      []backupRow
	nextBackupID int32
	now          func() time.Time
}

// NewMemoryStore returns an empty in-memory store. Seed it with AddType /
// AddI18n / AddContent before use. The clock defaults to time.Now and can be
// overridden via SetNow for deterministic backup created_at timestamps. Type
// ids are always supplied explicitly by the seeder; backup ids are a separate
// auto-increment sequence starting at 1 (mirroring the type_clean_backup
// table's own identity column, independent of the type table's).
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		byID:         make(map[int32]*Type),
		nextBackupID: 1,
		now:          time.Now,
	}
}

// SetNow overrides the clock used for backup created_at (test helper).
func (m *MemoryStore) SetNow(fn func() time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = fn
}

// AddType seeds (or overwrites) a type row, keeping the byID index in sync. It
// is a test/dev helper; the production GORM adapter reads and writes the real
// `type` table instead.
func (m *MemoryStore) AddType(t Type) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := cloneType(t)
	m.byID[cp.ID] = &cp
}

// AddI18n seeds a type_i18n row (test/dev helper).
func (m *MemoryStore) AddI18n(row I18n) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.i18n = append(m.i18n, cloneI18n(row))
}

// AddContent seeds a content row (test/dev helper).
func (m *MemoryStore) AddContent(table string, typeID, typeID1 int32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.content = append(m.content, contentRow{table: table, typeID: typeID, typeID1: typeID1})
}

// cloneType returns a defensive copy of t (including a fresh UnionIDs slice and
// a fresh Extend pointer value) so callers cannot mutate stored state through
// shared references.
func cloneType(t Type) Type {
	cp := t
	if t.UnionIDs != nil {
		cp.UnionIDs = append([]int32(nil), t.UnionIDs...)
	}
	if t.Extend != nil {
		e := *t.Extend
		cp.Extend = &e
	}
	if t.CreatedAt != nil {
		ts := *t.CreatedAt
		cp.CreatedAt = &ts
	}
	if t.UpdatedAt != nil {
		ts := *t.UpdatedAt
		cp.UpdatedAt = &ts
	}
	return cp
}

func cloneI18n(r I18n) I18n {
	cp := r
	if r.UpdatedAt != nil {
		ts := *r.UpdatedAt
		cp.UpdatedAt = &ts
	}
	return cp
}

// findLocked returns the type with the given id, or nil. Callers must hold the
// store lock.
func (m *MemoryStore) findLocked(id int32) *Type {
	if t, ok := m.byID[id]; ok {
		cp := *t
		return &cp
	}
	return nil
}

// DuplicateKeys implements Store. It returns keys sorted by (mid, pid, name)
// for determinism (v11 leaves the GROUP BY order unspecified).
func (m *MemoryStore) DuplicateKeys(_ context.Context) ([]DupKey, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	counts := make(map[DupKey]int)
	for _, t := range m.byID {
		counts[DupKey{Name: t.Name, Pid: t.Pid, Mid: t.Mid}]++
	}
	keys := make([]DupKey, 0, len(counts))
	for k, n := range counts {
		if n > 1 {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].Mid != keys[j].Mid {
			return keys[i].Mid < keys[j].Mid
		}
		if keys[i].Pid != keys[j].Pid {
			return keys[i].Pid < keys[j].Pid
		}
		return keys[i].Name < keys[j].Name
	})
	return keys, nil
}

// FindGroup implements Store. It returns defensive copies ordered by id asc.
func (m *MemoryStore) FindGroup(_ context.Context, name string, pid int32, mid int8) ([]*Type, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	rows := make([]*Type, 0)
	for _, t := range m.byID {
		if t.Name == name && t.Pid == pid && t.Mid == mid {
			cp := *t
			rows = append(rows, &cp)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	return rows, nil
}

// ContentCount implements Store.
func (m *MemoryStore) ContentCount(_ context.Context, mid int8, id int32) (int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	table := contentTableByMid[mid]
	if table == "" {
		return 0, nil
	}
	n := 0
	for _, c := range m.content {
		if c.table == table && (c.typeID == id || c.typeID1 == id) {
			n++
		}
	}
	return n, nil
}

// ChildCount implements Store.
func (m *MemoryStore) ChildCount(_ context.Context, id int32) (int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	n := 0
	for _, t := range m.byID {
		if t.Pid == id {
			n++
		}
	}
	return n, nil
}

// Clean implements Cleaner, mirroring v11 TypeDuplicateService::clean's
// transaction body (TypeDuplicateService.php:84). actions are already
// validated by Service.Clean for the pure bounds (non-empty, <=100, positive
// keep/delete ids, <=100 delete ids each); the store performs the remaining
// per-action checks under its mutex — the in-memory analogue of the single
// transaction with lock(true) row reads — and then applies the re-pointing,
// deletion and backup insert.
//
// For each action, in order (matching v11's error precedence):
//   - read the keep row (locked): missing → ErrNotFound;
//   - de-duplicate delete ids; empty or keep among them → ErrValidationFailed;
//   - read every delete row (locked): any missing → ErrNotFound;
//   - any delete row with a different name/pid/mid than the keep row →
//     ErrValidationFailed (different group);
//   - re-point content (type_id → keep, counted; type_id_1 → keep, uncounted,
//     mirroring v11), child categories (pid → keep) and other categories'
//     union_ids (delID → keepID, deduped);
//   - snapshot the deleted type + i18n rows, delete the i18n then the type
//     rows, and insert one type_clean_backup row.
func (m *MemoryStore) Clean(_ context.Context, actions []CleanAction, adminID int32) (CleanOutcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Work on private copies so the whole clean is all-or-nothing: any failure
	// (missing row, different group, ...) in a later action must roll back the
	// mutations of every earlier action, mirroring v11's single Db::transaction.
	// The real state is only replaced when every action succeeds.
	byID := make(map[int32]*Type, len(m.byID))
	for id, t := range m.byID {
		cp := cloneType(*t)
		byID[id] = &cp
	}
	content := append([]contentRow(nil), m.content...)
	i18n := append([]I18n(nil), m.i18n...)

	var (
		contentN  int
		childrenN int
		unionN    int
		deleted   []int32
		backTypes []Type
		backI18n  []I18n
	)

	for _, action := range actions {
		keep, ok := byID[action.KeepID]
		if !ok {
			return CleanOutcome{}, ErrNotFound
		}

		ids := dedupe(action.DeleteIDs)
		if len(ids) == 0 || contains(ids, action.KeepID) {
			return CleanOutcome{}, ErrValidationFailed
		}

		dels := make([]*Type, 0, len(ids))
		for _, id := range ids {
			d, ok := byID[id]
			if !ok {
				return CleanOutcome{}, ErrNotFound
			}
			dels = append(dels, d)
		}

		for _, d := range dels {
			if d.Name != keep.Name || d.Pid != keep.Pid || d.Mid != keep.Mid {
				return CleanOutcome{}, ErrValidationFailed
			}
		}

		for _, d := range dels {
			delID := d.ID
			table := contentTableByMid[d.Mid]
			if table != "" {
				for i := range content {
					c := &content[i]
					if c.table == table && c.typeID == delID {
						c.typeID = keep.ID
						contentN++
					}
				}
				for i := range content {
					c := &content[i]
					if c.table == table && c.typeID1 == delID {
						c.typeID1 = keep.ID
					}
				}
			}

			for _, child := range byID {
				if child.Pid == delID {
					child.Pid = keep.ID
					childrenN++
				}
			}

			unionN += repointUnionIn(byID, delID, keep.ID)

			backTypes = append(backTypes, cloneType(*d))
			for _, r := range i18n {
				if r.TypeID == delID {
					backI18n = append(backI18n, cloneI18n(r))
				}
			}

			// Delete i18n then the type row, mirroring v11's order.
			i18n = removeI18nByType(i18n, delID)
			delete(byID, delID)
			deleted = append(deleted, delID)
		}
	}

	// Commit: swap the working copies in and record the backup.
	m.byID = byID
	m.content = content
	m.i18n = i18n

	backup := backupRow{
		id:           m.nextBackupID,
		adminID:      adminID,
		deletedCount: len(deleted),
		payload: BackupPayload{
			Types:   backTypes,
			I18n:    backI18n,
			Actions: cloneActions(actions),
			Repointed: BackupRepointed{
				Content:  contentN,
				Children: childrenN,
				UnionIDs: unionN,
			},
		},
		createdAt: m.now(),
	}
	m.backups = append(m.backups, backup)
	backupID := backup.id
	m.nextBackupID++

	return CleanOutcome{
		Deleted:           len(deleted),
		RepointedContent:  contentN,
		RepointedChildren: childrenN,
		BackupID:          backupID,
		DeletedIDs:        deleted,
	}, nil
}

// repointUnionIn rewrites every type in byID whose union_ids contains delID,
// replacing delID with keepID (deduped, order preserved), and returns the
// number of rows changed. byID is the working copy being mutated.
func repointUnionIn(byID map[int32]*Type, delID, keepID int32) int {
	n := 0
	for _, t := range byID {
		if t.UnionIDs == nil {
			continue
		}
		if !contains(t.UnionIDs, delID) {
			continue
		}
		t.UnionIDs = repointUnionIDs(t.UnionIDs, delID, keepID)
		n++
	}
	return n
}

// removeI18nByType returns a fresh slice without the rows whose TypeID == id.
func removeI18nByType(rows []I18n, id int32) []I18n {
	out := rows[:0]
	for _, r := range rows {
		if r.TypeID != id {
			out = append(out, r)
		}
	}
	return out
}

// cloneActions deep-copies the submitted actions into the backup payload so the
// stored snapshot is immune to later caller mutation.
func cloneActions(actions []CleanAction) []CleanAction {
	out := make([]CleanAction, len(actions))
	for i, a := range actions {
		out[i] = CleanAction{
			KeepID:    a.KeepID,
			DeleteIDs: append([]int32(nil), a.DeleteIDs...),
		}
	}
	return out
}

// Backups returns the stored backup rows (test/dev helper). The payload is the
// structured BackupPayload; the production GORM adapter marshals the same shape
// into the `payload` JSON column.
func (m *MemoryStore) Backups() []backupRow {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]backupRow, len(m.backups))
	copy(out, m.backups)
	return out
}

// Type returns the type with the given id, or nil (test/dev helper).
func (m *MemoryStore) Type(id int32) *Type {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.findLocked(id)
}

// Types returns all live types ordered by id ascending (test/dev helper).
func (m *MemoryStore) Types() []*Type {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*Type, 0, len(m.byID))
	for _, t := range m.byID {
		cp := *t
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// I18n returns all live i18n rows (test/dev helper).
func (m *MemoryStore) I18n() []I18n {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]I18n, len(m.i18n))
	copy(out, m.i18n)
	return out
}

// ContentRows returns all live content rows (test/dev helper).
func (m *MemoryStore) ContentRows() []contentRow {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]contentRow(nil), m.content...)
}

// MarshalPayload serializes a BackupPayload the way the production GORM adapter
// would into the `payload` JSON column (JSON_UNESCAPED_UNICODE analogue: Go's
// json.Marshal already emits UTF-8 without escaping). Exposed for tests that
// want to assert the exact wire shape.
func MarshalPayload(p BackupPayload) ([]byte, error) {
	return json.Marshal(p)
}

// Compile-time guarantees that MemoryStore satisfies both capabilities, so
// Service.Preview and Service.Clean route to the real in-memory paths instead
// of a capability gap.
var (
	_ Store   = (*MemoryStore)(nil)
	_ Cleaner = (*MemoryStore)(nil)
)
