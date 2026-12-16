package recordread

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/records"
)

// Store is the persistence boundary for the record read/clear/delete slice. A
// GORM adapter implements it in production over the `user_record` table;
// MemoryStore backs tests and local dev.
//
// The three read methods (List / PlayRows / ReadChapters) must be side-effect
// free; Delete and Clear are the only mutating operations. Every method
// receives a fully-resolved filter from the Service (the Service owns the
// type/mid whitelist decisions), so the Store never re-derives business rules.
type Store interface {
	// List returns a page of rows matching f plus the total matching count.
	// Rows are ordered created_at DESC, id DESC (v11 list order).
	List(ctx context.Context, f ListFilter) (ListResult, error)
	// PlayRows returns the newest type=4 rows for userID (optionally filtered
	// by mid), ordered created_at DESC, id DESC, limited to at most limit rows.
	PlayRows(ctx context.Context, userID uint32, mid *uint8, limit int) ([]Row, error)
	// ReadChapters returns the distinct positive nids (ascending) for
	// (userID, mid, type=4, rid, sid), plus the most-recently-touched row's nid
	// and created_at.
	ReadChapters(ctx context.Context, q ReadChaptersQuery) (ChaptersResult, error)
	// Delete removes the single row id owned by userID and returns the number
	// of rows removed (0 when it does not exist or is not owned).
	Delete(ctx context.Context, userID uint32, id int64) (int64, error)
	// Clear removes every row matching (userID, type[, mid]) and returns the
	// number of rows removed.
	Clear(ctx context.Context, q ClearQuery) (int64, error)
}

// ListFilter is the fully-resolved list filter handed to Store.List.
type ListFilter struct {
	UserID uint32
	Mid    *uint8
	Rid    *uint32
	// Types is the resolved type filter; empty means no type restriction.
	Types        []uint8
	HideFinished bool
	Page         int
	PerPage      int
}

// ListResult is Store.List's answer.
type ListResult struct {
	Rows  []Row
	Total int64
}

// ChaptersResult is Store.ReadChapters' answer.
type ChaptersResult struct {
	// Nids are the distinct positive nids, ascending.
	Nids []uint16
	// LastNid is the nid of the most-recently-touched row (0 when none).
	LastNid uint16
	// LastReadAt is the created_at of the most-recently-touched row (nil when
	// none).
	LastReadAt *time.Time
}

// MemoryStore is an in-memory Store for tests and local development only; it
// is not shared across processes and must not be used to persist real data. It
// mirrors the ordering and filter semantics of the production GORM adapter
// under one mutex.
type MemoryStore struct {
	mu     sync.Mutex
	rows   map[int64]Row
	nextID int64

	failList         error
	failPlayRows     error
	failReadChapters error
	failDelete       error
	failClear        error
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{rows: make(map[int64]Row)}
}

// Seed inserts a row. A non-positive ID is assigned the next auto-increment id.
// It returns the stored id. Seed is a test/local-dev helper; it does not
// enforce the uk_user_obj unique key (that is the write side's invariant).
func (m *MemoryStore) Seed(row Row) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if row.ID <= 0 {
		m.nextID++
		row.ID = m.nextID
	} else if row.ID > m.nextID {
		m.nextID = row.ID
	}
	m.rows[row.ID] = row
	return row.ID
}

// Count returns the number of stored rows. It is a test/local-dev helper.
func (m *MemoryStore) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.rows)
}

// Get returns the stored row for id and whether it exists. Test/local-dev helper.
func (m *MemoryStore) Get(id int64) (Row, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[id]
	return r, ok
}

// Snapshot returns a copy of every stored row keyed by id, for asserting that
// read paths leave the store untouched. It is a test/local-dev helper.
func (m *MemoryStore) Snapshot() map[int64]Row {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[int64]Row, len(m.rows))
	for id, r := range m.rows {
		out[id] = r
	}
	return out
}

// FailList / FailPlayRows / FailReadChapters / FailDelete / FailClear make the
// named operation return err until cleared with err == nil. They are the
// fault-injection hooks proving the service propagates a storage failure
// instead of swallowing it.
func (m *MemoryStore) FailList(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failList = err
}

func (m *MemoryStore) FailPlayRows(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failPlayRows = err
}

func (m *MemoryStore) FailReadChapters(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failReadChapters = err
}

func (m *MemoryStore) FailDelete(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failDelete = err
}

func (m *MemoryStore) FailClear(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failClear = err
}

// List implements Store. It filters by user/mid/rid/types/hide-finished, orders
// created_at DESC, id DESC, then paginates, returning the page and the total
// matching count.
func (m *MemoryStore) List(_ context.Context, f ListFilter) (ListResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failList != nil {
		return ListResult{}, m.failList
	}

	var matched []Row
	for _, r := range m.rows {
		if r.UserID != f.UserID {
			continue
		}
		if f.Mid != nil && r.Mid != *f.Mid {
			continue
		}
		if f.Rid != nil && r.Rid != *f.Rid {
			continue
		}
		if len(f.Types) > 0 && !containsType(f.Types, r.Type) {
			continue
		}
		if f.HideFinished && finished(r) {
			continue
		}
		matched = append(matched, r)
	}

	sortRowsNewestFirst(matched)

	total := int64(len(matched))
	page, perPage := f.Page, f.PerPage
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 1
	}
	offset := (page - 1) * perPage
	if offset >= len(matched) {
		return ListResult{Rows: []Row{}, Total: total}, nil
	}
	end := offset + perPage
	if end > len(matched) {
		end = len(matched)
	}
	return ListResult{Rows: matched[offset:end], Total: total}, nil
}

// PlayRows implements Store: the newest type=4 rows for userID, ordered
// created_at DESC, id DESC, capped at limit rows.
func (m *MemoryStore) PlayRows(_ context.Context, userID uint32, mid *uint8, limit int) ([]Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failPlayRows != nil {
		return nil, m.failPlayRows
	}

	var matched []Row
	for _, r := range m.rows {
		if r.UserID != userID || r.Type != records.TypePlay {
			continue
		}
		if mid != nil && r.Mid != *mid {
			continue
		}
		matched = append(matched, r)
	}
	sortRowsNewestFirst(matched)
	if limit >= 0 && len(matched) > limit {
		matched = matched[:limit]
	}
	return matched, nil
}

// ReadChapters implements Store: distinct positive nids (ascending) plus the
// most-recently-touched row for (userID, mid, type=4, rid, sid).
func (m *MemoryStore) ReadChapters(_ context.Context, q ReadChaptersQuery) (ChaptersResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failReadChapters != nil {
		return ChaptersResult{}, m.failReadChapters
	}

	nidSet := make(map[uint16]struct{})
	var last *Row
	for _, r := range m.rows {
		if r.UserID != q.UserID || r.Mid != q.Mid || r.Type != records.TypePlay ||
			r.Rid != q.Rid || r.Sid != q.Sid {
			continue
		}
		if r.Nid <= 0 {
			continue
		}
		nidSet[r.Nid] = struct{}{}
		if last == nil || rowNewer(r, *last) {
			c := r
			last = &c
		}
	}

	nids := make([]uint16, 0, len(nidSet))
	for n := range nidSet {
		nids = append(nids, n)
	}
	sort.Slice(nids, func(i, j int) bool { return nids[i] < nids[j] })

	res := ChaptersResult{Nids: nids}
	if last != nil {
		res.LastNid = last.Nid
		t := last.CreatedAt
		res.LastReadAt = &t
	}
	return res, nil
}

// Delete implements Store: remove id if owned by userID, otherwise a no-op.
func (m *MemoryStore) Delete(_ context.Context, userID uint32, id int64) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failDelete != nil {
		return 0, m.failDelete
	}
	r, ok := m.rows[id]
	if !ok || r.UserID != userID {
		return 0, nil
	}
	delete(m.rows, id)
	return 1, nil
}

// Clear implements Store: remove every row matching (userID, type[, mid]).
func (m *MemoryStore) Clear(_ context.Context, q ClearQuery) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failClear != nil {
		return 0, m.failClear
	}
	var n int64
	for id, r := range m.rows {
		if r.UserID != q.UserID || r.Type != q.Type {
			continue
		}
		if q.Mid != nil && r.Mid != *q.Mid {
			continue
		}
		delete(m.rows, id)
		n++
	}
	return n, nil
}

// sortRowsNewestFirst orders rows created_at DESC, id DESC (v11 list order).
func sortRowsNewestFirst(rows []Row) {
	sort.SliceStable(rows, func(i, j int) bool {
		if !rows[i].CreatedAt.Equal(rows[j].CreatedAt) {
			return rows[i].CreatedAt.After(rows[j].CreatedAt)
		}
		return rows[i].ID > rows[j].ID
	})
}

// rowNewer reports whether a sorts after b for the read-chapters "last" pick:
// touch DESC, created_at DESC, id DESC (v11 readChapterLast order).
func rowNewer(a, b Row) bool {
	if a.Touch != b.Touch {
		return a.Touch > b.Touch
	}
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return a.CreatedAt.After(b.CreatedAt)
	}
	return a.ID > b.ID
}

func containsType(types []uint8, t uint8) bool {
	for _, x := range types {
		if x == t {
			return true
		}
	}
	return false
}

// errNotConfigured is returned by a nil store fallback so a misconfigured
// Service never silently returns empty reads or silently no-ops a delete/clear.
var errNotConfigured = errors.New("recordread: store not configured")

// nilStore is the nil-store fallback: every operation fails.
type nilStore struct{}

func (nilStore) List(context.Context, ListFilter) (ListResult, error) {
	return ListResult{}, errNotConfigured
}

func (nilStore) PlayRows(context.Context, uint32, *uint8, int) ([]Row, error) {
	return nil, errNotConfigured
}

func (nilStore) ReadChapters(context.Context, ReadChaptersQuery) (ChaptersResult, error) {
	return ChaptersResult{}, errNotConfigured
}

func (nilStore) Delete(context.Context, uint32, int64) (int64, error) {
	return 0, errNotConfigured
}

func (nilStore) Clear(context.Context, ClearQuery) (int64, error) {
	return 0, errNotConfigured
}
