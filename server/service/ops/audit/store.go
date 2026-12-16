package audit

import (
	"context"
	"sort"
	"strings"
	"sync"
)

// Store is the persistence boundary for this slice. A GORM adapter implements
// it in production over the v11 `admin_audit` table; MemoryStore backs tests
// and local development. The table schema is created by migrations, not here.
type Store interface {
	// Insert persists a new admin_audit row and sets row.ID from the generated
	// primary key.
	Insert(ctx context.Context, row *Row) error

	// FindByID returns the row for id, or ErrNotFound.
	FindByID(ctx context.Context, id int64) (*Row, error)

	// List returns the rows matching f ordered id desc, plus the total count
	// before pagination.
	List(ctx context.Context, f ListFilter, page, perPage int) ([]Row, int64, error)
}

// MemoryStore is an in-memory Store intended for tests and local development
// only; it is not shared across processes and must not be used to persist real
// data. It faithfully emulates the id-desc ordering and the filters the GORM
// adapter provides.
type MemoryStore struct {
	mu     sync.Mutex
	nextID int64
	rows   map[int64]*Row
}

// NewMemoryStore returns an empty in-memory Store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{rows: make(map[int64]*Row)}
}

// Insert implements Store.
func (m *MemoryStore) Insert(_ context.Context, row *Row) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	row.ID = uint64(m.nextID)
	cp := *row
	m.rows[m.nextID] = &cp
	return nil
}

// FindByID implements Store.
func (m *MemoryStore) FindByID(_ context.Context, id int64) (*Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[id]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *r
	return &cp, nil
}

// List implements Store: apply filters, order id desc, then paginate.
func (m *MemoryStore) List(_ context.Context, f ListFilter, page, perPage int) ([]Row, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var matched []*Row
	for _, r := range m.rows {
		if matchFilter(r, f) {
			matched = append(matched, r)
		}
	}
	sort.Slice(matched, func(i, j int) bool { return matched[i].ID > matched[j].ID })

	total := int64(len(matched))
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 1
	}
	start := (page - 1) * perPage
	if start > len(matched) {
		start = len(matched)
	}
	end := start + perPage
	if end > len(matched) {
		end = len(matched)
	}

	out := make([]Row, 0, end-start)
	for _, r := range matched[start:end] {
		out = append(out, *r)
	}
	return out, total, nil
}

// matchFilter applies the v11 AdminAuditService::adminList filters to one row.
// keyword is a case-insensitive literal substring match over action and
// admin_username (the Go schema has no uri column).
func matchFilter(r *Row, f ListFilter) bool {
	if f.AdminID != nil && r.AdminID != *f.AdminID {
		return false
	}
	if f.Action != nil && *f.Action != "" && r.Action != *f.Action {
		return false
	}
	if f.Success != nil && (r.Success != 0) != *f.Success {
		return false
	}
	if f.TargetResource != nil && *f.TargetResource != "" {
		if r.TargetResource == nil || *r.TargetResource != *f.TargetResource {
			return false
		}
	}
	if f.Keyword != nil && *f.Keyword != "" {
		kw := strings.ToLower(*f.Keyword)
		if !strings.Contains(strings.ToLower(r.Action), kw) && !strings.Contains(strings.ToLower(r.AdminUsername), kw) {
			return false
		}
	}
	if f.From != nil && *f.From != "" && r.CreatedAt < *f.From {
		return false
	}
	if f.To != nil && *f.To != "" && r.CreatedAt > *f.To {
		return false
	}
	return true
}

// MemoryConfigStore is an in-memory ConfigStore. It is intended for tests and
// local development only; it is not shared across processes and must not be
// used to persist real configuration.
type MemoryConfigStore struct {
	mu     sync.RWMutex
	values map[string]map[string]any
}

// NewMemoryConfigStore returns an empty in-memory config store.
func NewMemoryConfigStore() *MemoryConfigStore {
	return &MemoryConfigStore{values: make(map[string]map[string]any)}
}

// Load implements ConfigStore.
func (m *MemoryConfigStore) Load(_ context.Context, scope string) (map[string]any, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	src, ok := m.values[scope]
	if !ok {
		return map[string]any{}, nil
	}
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = cloneValue(v)
	}
	return out, nil
}

// Save implements ConfigStore.
func (m *MemoryConfigStore) Save(_ context.Context, scope string, values map[string]any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := make(map[string]any, len(values))
	for k, v := range values {
		cp[k] = cloneValue(v)
	}
	m.values[scope] = cp
	return nil
}

// Seed stores a value directly into the store for tests that need a pre-set
// switch.
func (m *MemoryConfigStore) Seed(scope, key string, value any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.values[scope] == nil {
		m.values[scope] = make(map[string]any)
	}
	m.values[scope][key] = cloneValue(value)
}

// Get returns the raw stored value for a scope/key (real value), for tests to
// assert a generated secret was persisted.
func (m *MemoryConfigStore) Get(scope, key string) (any, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	v, ok := m.values[scope][key]
	return v, ok
}

// cloneValue deep-copies supported value shapes so stored data is never shared
// with callers.
func cloneValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, vv := range t {
			out[k] = cloneValue(vv)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, vv := range t {
			out[i] = cloneValue(vv)
		}
		return out
	case []string:
		out := make([]string, len(t))
		copy(out, t)
		return out
	default:
		return v
	}
}
