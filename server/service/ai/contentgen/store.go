package contentgen

import (
	"context"
	"sync"
)

// RowData is the template-variable map for one content row (v11 loadRows'
// $fieldMap). Keys are a subset of the DATA_KEYS: "title" and "type" for every
// type, plus "year" / "area" / "actor" / "director" for video rows. The
// article/topic rows carry no video-specific keys.
type RowData map[string]string

// contentKey is the (contentType, id) identity of one content row in MemoryStore.
type contentKey struct {
	contentType string
	id          int64
}

// Store is the read-only content-row boundary used by Batch (v11 loadRows):
// it loads the template variables for each existing content row of contentType
// among ids, preserving the caller's id order and skipping missing ids. Video
// rows are enriched with the year/area plus the comma-joined actor and director
// names from vod_person (role 1/2, ordered by sort,id); the type name is
// resolved from the type table. The service never writes through this boundary
// — content tables stay untouched.
type Store interface {
	// LoadRows returns id → RowData for the existing rows among ids, in the
	// caller's id order. Missing ids are omitted.
	LoadRows(ctx context.Context, contentType string, ids []int64) (map[int64]RowData, error)
}

// MemoryStore is an in-memory Store for tests and local development only; it is
// not shared across processes and must not be used to persist real data. It
// keeps a simple map of seeded rows and serves LoadRows from it; the GORM
// adapter (vod/art/topic + type + vod_person joins) is left to the integrator.
type MemoryStore struct {
	mu   sync.Mutex
	rows map[contentKey]RowData
}

// NewMemoryStore returns an empty in-memory Store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{rows: make(map[contentKey]RowData)}
}

// SeedRow stores the template variables for (contentType, id). Test/dev helper.
func (m *MemoryStore) SeedRow(contentType string, id int64, data RowData) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row := make(RowData, len(data))
	for k, v := range data {
		row[k] = v
	}
	m.rows[contentKey{contentType: contentType, id: id}] = row
}

// Snapshot returns a deep copy of every seeded row, keyed by (contentType, id).
// Test/dev helper, used to assert the content table is never written.
func (m *MemoryStore) Snapshot() map[contentKey]RowData {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[contentKey]RowData, len(m.rows))
	for k, v := range m.rows {
		cp := make(RowData, len(v))
		for f, val := range v {
			cp[f] = val
		}
		out[k] = cp
	}
	return out
}

// LoadRows implements Store.
func (m *MemoryStore) LoadRows(_ context.Context, contentType string, ids []int64) (map[int64]RowData, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := make(map[int64]RowData, len(ids))
	for _, id := range ids {
		row, ok := m.rows[contentKey{contentType: contentType, id: id}]
		if !ok {
			continue
		}
		cp := make(RowData, len(row))
		for k, v := range row {
			cp[k] = v
		}
		out[id] = cp
	}
	return out, nil
}
