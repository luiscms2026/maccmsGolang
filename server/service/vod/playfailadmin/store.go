package playfailadmin

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Store is the persistence boundary for the playfail-admin slice. The GORM
// adapter (gorm_store.go) implements it over the real `vod_play_fail` table;
// MemoryStore backs tests and local development. The service performs every
// validation and permission check before calling the store, so the store only
// sees normalized inputs.
//
// The methods must preserve the v11 SQL semantics:
//
//   - List applies the normalized filter, the order (count = fail_count DESC,
//     last_fail_at DESC, id DESC; time = last_fail_at DESC, id DESC) and the
//     1-based pagination, returning the page plus the filtered total. A NULL
//     last_fail_at sorts after any non-NULL value in DESC order (SQL NULL
//     ordering).
//   - CleanupCandidateIDs returns up to `limit` ids (id ascending) whose
//     status == StatusHandled AND last_fail_at < before — the candidate set
//     cleanup then deletes one-by-one.
//   - DeleteIfStatus is the v11 TOCTOU guard: it deletes the row with id only
//     when its status is still `status` (WHERE id=? AND status=1), returning
//     whether a row was actually deleted. false (no row matched) is the
//     `status_changed` outcome, not an error.
//   - DeleteByIDs deletes rows by id regardless of status (v11 deleteByIds).
//     Unknown ids are ignored.
//   - ClearBatch deletes up to `limit` rows (id ascending, any status) and
//     returns the number deleted (0 = the table is empty) for ClearAll's loop.
type Store interface {
	List(ctx context.Context, f Filter, o Order, page, perPage int) (Page, error)
	Find(ctx context.Context, id uint32) (*VodPlayFail, error)
	UpdateStatus(ctx context.Context, id uint32, status uint8) error
	CleanupCandidateIDs(ctx context.Context, before string, limit int) ([]uint32, error)
	DeleteIfStatus(ctx context.Context, id uint32, status uint8) (bool, error)
	DeleteByIDs(ctx context.Context, ids []uint32) (int, error)
	ClearBatch(ctx context.Context, limit int) (int, error)
}

// Seed is one synthetic vod_play_fail row handed to NewMemoryStore.
type Seed struct {
	ID          uint32
	VodID       uint32
	SID         uint8
	NID         uint16
	Flag        string
	VodName     string
	FailCount   uint32
	SwitchCount uint32
	FirstFailAt *string
	LastFailAt  *string
	LastFailIP  string
	Status      uint8
}

// MemoryStore is an in-memory Store for tests and local development only. It is
// not shared across processes and must not be used to persist real data. It
// reproduces the store contract's ordering, filtering and the DeleteIfStatus
// conditional-delete semantics in Go so the service is testable without a
// database.
type MemoryStore struct {
	mu     sync.Mutex
	rows   map[uint32]*memRow
	nextID uint32

	// beforeDelete, when non-nil, runs under mu before each DeleteIfStatus
	// applies its conditional delete. Tests use it to flip a candidate's status
	// back to 0, reproducing the v11 TOCTOU window (a concurrent status update
	// lands between CleanupCandidateIDs and the conditional DELETE).
	beforeDelete func(id uint32)

	// failDelete, when non-nil, runs under mu before each DeleteIfStatus and
	// may return an error for a specific id (the per-item fault-injection hook
	// for cleanup's error-isolation path).
	failDelete func(id uint32) error

	// failList/failFind/failUpdate/etc are generic fault hooks surfaced by the
	// named Set*Error helpers below.
	failList     error
	failFind     error
	failUpdate   error
	failCand     error
	failDeleteBy error
	failClear    error
}

// memRow is one in-memory row.
type memRow struct {
	row VodPlayFail
}

// NewMemoryStore returns an in-memory store seeded with the given rows. It
// assigns ascending ids when a seed leaves ID zero.
func NewMemoryStore(seed ...Seed) *MemoryStore {
	m := &MemoryStore{rows: make(map[uint32]*memRow)}
	for _, s := range seed {
		id := s.ID
		if id == 0 {
			m.nextID++
			id = m.nextID
		} else if id > m.nextID {
			m.nextID = id
		}
		m.rows[id] = &memRow{row: vodPlayFailFromSeed(s, id)}
	}
	return m
}

// vodPlayFailFromSeed builds a VodPlayFail from a Seed with the given id.
func vodPlayFailFromSeed(s Seed, id uint32) VodPlayFail {
	return VodPlayFail{
		ID:          id,
		VodID:       s.VodID,
		SID:         s.SID,
		NID:         s.NID,
		Flag:        s.Flag,
		VodName:     s.VodName,
		FailCount:   s.FailCount,
		SwitchCount: s.SwitchCount,
		FirstFailAt: s.FirstFailAt,
		LastFailAt:  s.LastFailAt,
		LastFailIP:  s.LastFailIP,
		Status:      s.Status,
	}
}

// BeforeDeleteIfStatus installs the TOCTOU mutation hook for DeleteIfStatus.
// Pass nil to clear it.
func (m *MemoryStore) BeforeDeleteIfStatus(hook func(id uint32)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.beforeDelete = hook
}

// FailDeleteIfStatus installs the per-id error hook for DeleteIfStatus. Pass nil
// to clear it.
func (m *MemoryStore) FailDeleteIfStatus(hook func(id uint32) error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failDelete = hook
}

// List implements Store: filter, order and paginate in Go over a snapshot of
// the rows. The ordering and NULL handling match the SQL the GORM adapter
// issues.
func (m *MemoryStore) List(_ context.Context, f Filter, o Order, page, perPage int) (Page, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failList != nil {
		return Page{}, m.failList
	}

	rows := make([]VodPlayFail, 0, len(m.rows))
	for _, r := range m.rows {
		if matchFilter(r.row, f) {
			rows = append(rows, r.row)
		}
	}
	sortRows(rows, o)

	total := int64(len(rows))
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		return Page{Items: []Item{}, Total: total, Page: page, PerPage: perPage}, nil
	}
	start := (page - 1) * perPage
	if start > len(rows) {
		start = len(rows)
	}
	end := start + perPage
	if end > len(rows) {
		end = len(rows)
	}

	items := make([]Item, 0, end-start)
	for _, r := range rows[start:end] {
		items = append(items, toItem(r))
	}
	return Page{Items: items, Total: total, Page: page, PerPage: perPage}, nil
}

// Find implements Store: returns the row with id, or nil when absent.
func (m *MemoryStore) Find(_ context.Context, id uint32) (*VodPlayFail, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failFind != nil {
		return nil, m.failFind
	}
	r, ok := m.rows[id]
	if !ok {
		return nil, nil
	}
	cp := r.row
	return &cp, nil
}

// UpdateStatus implements Store: sets the status column of the row with id. The
// service has already confirmed the row exists.
func (m *MemoryStore) UpdateStatus(_ context.Context, id uint32, status uint8) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failUpdate != nil {
		return m.failUpdate
	}
	if r, ok := m.rows[id]; ok {
		r.row.Status = status
	}
	return nil
}

// CleanupCandidateIDs implements Store: ids (ascending) with status==1 and
// last_fail_at < before, capped at limit.
func (m *MemoryStore) CleanupCandidateIDs(_ context.Context, before string, limit int) ([]uint32, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failCand != nil {
		return nil, m.failCand
	}

	var ids []uint32
	for _, r := range m.rows {
		if r.row.Status != StatusHandled {
			continue
		}
		if r.row.LastFailAt == nil || !(*r.row.LastFailAt < before) {
			continue
		}
		ids = append(ids, r.row.ID)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	if limit > 0 && len(ids) > limit {
		ids = ids[:limit]
	}
	return ids, nil
}

// DeleteIfStatus implements Store: delete only when the row's status still
// equals `status` (the TOCTOU guard). Returns whether a row was deleted.
func (m *MemoryStore) DeleteIfStatus(_ context.Context, id uint32, status uint8) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.beforeDelete != nil {
		m.beforeDelete(id)
	}
	if m.failDelete != nil {
		if err := m.failDelete(id); err != nil {
			return false, err
		}
	}
	r, ok := m.rows[id]
	if !ok || r.row.Status != status {
		return false, nil
	}
	delete(m.rows, id)
	return true, nil
}

// DeleteByIDs implements Store: delete rows by id regardless of status.
func (m *MemoryStore) DeleteByIDs(_ context.Context, ids []uint32) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failDeleteBy != nil {
		return 0, m.failDeleteBy
	}
	deleted := 0
	for _, id := range ids {
		if _, ok := m.rows[id]; ok {
			delete(m.rows, id)
			deleted++
		}
	}
	return deleted, nil
}

// ClearBatch implements Store: delete up to limit rows (id ascending) and
// return the count (0 = empty).
func (m *MemoryStore) ClearBatch(_ context.Context, limit int) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failClear != nil {
		return 0, m.failClear
	}
	ids := make([]uint32, 0, len(m.rows))
	for id := range m.rows {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	if limit > 0 && len(ids) > limit {
		ids = ids[:limit]
	}
	for _, id := range ids {
		delete(m.rows, id)
	}
	return len(ids), nil
}

// Count returns the number of rows still held (test helper).
func (m *MemoryStore) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.rows)
}

// StatusOf returns the status of id, or -1 when the row is gone (test helper).
func (m *MemoryStore) StatusOf(id uint32) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[id]
	if !ok {
		return -1
	}
	return int(r.row.Status)
}

// matchFilter reports whether a row satisfies every non-nil filter predicate
// (v11 PlayFailFilter::applyToQuery in Go). The WD keyword is matched as a
// literal substring, equivalent to the escaped LIKE '%wd%' the GORM adapter
// issues. The substring match is exact byte equality; the production MySQL LIKE
// compares under the vod_name column collation (utf8mb4_0900_ai_ci, case- and
// accent-insensitive), so an ASCII-case-divergent keyword may match differently
// under MemoryStore than under the GORM adapter — the same collation nuance the
// dedupe slice already notes for the `name` column.
func matchFilter(r VodPlayFail, f Filter) bool {
	if f.VodID != nil && r.VodID != *f.VodID {
		return false
	}
	if f.SID != nil && uint32(r.SID) != *f.SID {
		return false
	}
	if f.Status != nil && r.Status != *f.Status {
		return false
	}
	if f.WD != nil && !strings.Contains(r.VodName, *f.WD) {
		return false
	}
	if f.FailCountMin != nil && r.FailCount < *f.FailCountMin {
		return false
	}
	if f.Flag != nil && r.Flag != *f.Flag {
		return false
	}
	if f.LastFailFrom != nil && (r.LastFailAt == nil || !(*r.LastFailAt >= *f.LastFailFrom)) {
		return false
	}
	if f.LastFailTo != nil && (r.LastFailAt == nil || !(*r.LastFailAt <= *f.LastFailTo)) {
		return false
	}
	return true
}

// sortRows orders rows by the v11 list order: count = fail_count DESC,
// last_fail_at DESC (NULL last), id DESC; time = last_fail_at DESC (NULL last),
// id DESC.
func sortRows(rows []VodPlayFail, o Order) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if o != OrderTime {
			if a.FailCount != b.FailCount {
				return a.FailCount > b.FailCount
			}
		}
		if c := cmpNullableDesc(a.LastFailAt, b.LastFailAt); c != 0 {
			return c < 0
		}
		return a.ID > b.ID
	})
}

// cmpNullableDesc compares two *string datetimes in descending order, with nil
// (NULL) sorting last. Returns -1/0/1.
func cmpNullableDesc(a, b *string) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1 // a (NULL) after b
	case b == nil:
		return -1 // a before b (NULL)
	case *a > *b:
		return -1
	case *a < *b:
		return 1
	default:
		return 0
	}
}

// toItem maps a row to its read response shape (v11 PlayFailAdminService::format).
func toItem(r VodPlayFail) Item {
	return Item{
		ID:          r.ID,
		VodID:       r.VodID,
		VodName:     r.VodName,
		SID:         r.SID,
		NID:         r.NID,
		Flag:        r.Flag,
		FailCount:   r.FailCount,
		SwitchCount: r.SwitchCount,
		FirstFailAt: r.FirstFailAt,
		LastFailAt:  r.LastFailAt,
		LastFailIP:  r.LastFailIP,
		Status:      r.Status,
	}
}

// errNotConfigured is returned by the nil-store fallback so a misconfigured
// Service never silently reports success.
var errNotConfigured = errors.New("vod/playfailadmin: store not configured")
