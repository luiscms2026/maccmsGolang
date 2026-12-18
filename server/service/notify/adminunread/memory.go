package adminunread

import (
	"context"
	"sort"
	"sync"
)

// cursorKey is the admin_unread_cursor composite primary key (admin_id, kind).
type cursorKey struct {
	adminID int64
	kind    string
}

// primaryRow models one row of a primary-key data source (comment, or gbook
// with a rid that routes it to gbook vs report).
type primaryRow struct {
	id        int64
	rid       int64
	createdAt string
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. It models the SQL semantics faithfully: InsertCursor
// ignores a duplicate key, MarkPrimaryRead/MarkPlayFailRead use GREATEST so the
// cursor is monotonic, the gbook source splits rid=0 (gbook) from rid>0
// (report), and the playfail count compares last_fail_at strings.
type MemoryStore struct {
	mu        sync.RWMutex
	cursors   map[cursorKey]Cursor
	comments  []primaryRow
	gbooks    []primaryRow
	playfails []string // last_fail_at values (TimeLayout)
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		cursors: make(map[cursorKey]Cursor),
	}
}

// AddComment seeds one comment row (id, created_at in TimeLayout). It is a test
// convenience.
func (m *MemoryStore) AddComment(id int64, createdAt string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.comments = append(m.comments, primaryRow{id: id, createdAt: createdAt})
}

// AddGbook seeds one gbook row (id, rid, created_at in TimeLayout). rid=0 is a
// gbook (普通留言), rid>0 is a report (视频报错).
func (m *MemoryStore) AddGbook(id int64, rid int64, createdAt string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gbooks = append(m.gbooks, primaryRow{id: id, rid: rid, createdAt: createdAt})
}

// AddPlayFail seeds one vod_play_fail row with the given last_fail_at
// (TimeLayout).
func (m *MemoryStore) AddPlayFail(lastFailAt string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.playfails = append(m.playfails, lastFailAt)
}

// ReadCursors implements Store.
func (m *MemoryStore) ReadCursors(_ context.Context, adminID int64, kinds []string) (map[string]Cursor, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]Cursor, len(kinds))
	for _, kind := range kinds {
		if c, ok := m.cursors[cursorKey{adminID: adminID, kind: kind}]; ok {
			out[kind] = c
		}
	}
	return out, nil
}

// InsertCursor implements Store (INSERT IGNORE: no overwrite on duplicate).
func (m *MemoryStore) InsertCursor(_ context.Context, c Cursor) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := cursorKey{adminID: c.AdminID, kind: c.Kind}
	if _, exists := m.cursors[key]; exists {
		return nil
	}
	m.cursors[key] = c
	return nil
}

// CountSincePrimaryID implements Store.
func (m *MemoryStore) CountSincePrimaryID(_ context.Context, kind string, lastID int64) (int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	count := 0
	switch kind {
	case KindComment:
		for _, r := range m.comments {
			if r.id > lastID {
				count++
			}
		}
	case KindGbook:
		for _, r := range m.gbooks {
			if r.rid == 0 && r.id > lastID {
				count++
			}
		}
	case KindReport:
		for _, r := range m.gbooks {
			if r.rid > 0 && r.id > lastID {
				count++
			}
		}
	}
	return count, nil
}

// CountSincePlayFailAt implements Store.
func (m *MemoryStore) CountSincePlayFailAt(_ context.Context, lastReadAt string) (int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	count := 0
	for _, at := range m.playfails {
		if at > lastReadAt {
			count++
		}
	}
	return count, nil
}

// InitialPrimaryID implements Store: max id where created_at < since, scoped to
// the source for kind.
func (m *MemoryStore) InitialPrimaryID(_ context.Context, kind string, since string) (int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var max int64
	for _, r := range m.primaryRows(kind) {
		if r.createdAt < since && r.id > max {
			max = r.id
		}
	}
	return max, nil
}

// MaxPrimaryID implements Store: current max id, scoped to the source for kind.
func (m *MemoryStore) MaxPrimaryID(_ context.Context, kind string) (int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var max int64
	for _, r := range m.primaryRows(kind) {
		if r.id > max {
			max = r.id
		}
	}
	return max, nil
}

// MarkPrimaryRead implements Store (GREATEST on last_id, monotonic).
func (m *MemoryStore) MarkPrimaryRead(_ context.Context, adminID int64, kind string, lastID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := cursorKey{adminID: adminID, kind: kind}
	c := m.cursors[key]
	if c.AdminID == 0 {
		c = Cursor{AdminID: adminID, Kind: kind}
	}
	if lastID > c.LastID {
		c.LastID = lastID
	}
	m.cursors[key] = c
	return nil
}

// MarkPlayFailRead implements Store (GREATEST on last_read_at, monotonic).
func (m *MemoryStore) MarkPlayFailRead(_ context.Context, adminID int64, kind string, lastReadAt string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := cursorKey{adminID: adminID, kind: kind}
	c := m.cursors[key]
	if c.AdminID == 0 {
		c = Cursor{AdminID: adminID, Kind: kind}
	}
	if lastReadAt > c.LastReadAt {
		c.LastReadAt = lastReadAt
	}
	m.cursors[key] = c
	return nil
}

// primaryRows returns the rows of the primary-key source for kind. The gbook
// source is split by rid exactly as v11 AdminUnreadService::query(): KindGbook
// is `gbook` where rid=0 (普通留言) and KindReport is `gbook` where rid>0
// (视频报错). Filtering here — and not only in CountSincePrimaryID — keeps the
// first-touch seed (InitialPrimaryID) and the mark-read advance target
// (MaxPrimaryID) scoped to the same source as the count, so a report row's id
// can never inflate the gbook cursor (or vice versa) when the two categories
// are interleaved.
func (m *MemoryStore) primaryRows(kind string) []primaryRow {
	switch kind {
	case KindComment:
		return m.comments
	case KindGbook:
		rows := make([]primaryRow, 0, len(m.gbooks))
		for _, r := range m.gbooks {
			if r.rid == 0 {
				rows = append(rows, r)
			}
		}
		return rows
	case KindReport:
		rows := make([]primaryRow, 0, len(m.gbooks))
		for _, r := range m.gbooks {
			if r.rid > 0 {
				rows = append(rows, r)
			}
		}
		return rows
	default:
		return nil
	}
}

// CursorSnapshot returns a defensive, deterministically ordered copy of every
// stored cursor row, for test assertions.
func (m *MemoryStore) CursorSnapshot() []Cursor {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Cursor, 0, len(m.cursors))
	for _, c := range m.cursors {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].AdminID != out[j].AdminID {
			return out[i].AdminID < out[j].AdminID
		}
		return out[i].Kind < out[j].Kind
	})
	return out
}
