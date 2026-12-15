package credentials

import (
	"context"
	"errors"
	"sort"
	"sync"
)

// ErrDuplicateKey is the app_key unique-conflict signal returned by Store.Insert
// (and surfaced by the GORM adapter from MySQL error 1062). The service's
// Create loop regenerates app_key and retries; it is never surfaced to HTTP.
var ErrDuplicateKey = errors.New("openapp: duplicate app_key")

// Row is the persisted open_app row handled by the Store. AppSecret holds the
// protected (reversible) representation produced by SecretProtector — never the
// plaintext (v11 差异 §B: 受保护存储，不落明文). Scope is the decoded JSON
// array; the GORM adapter serializes it to the open_app.scope column.
type Row struct {
	ID           uint64
	Name         string
	AppKey       string
	AppSecret    string // protected representation, never plaintext
	Status       int8
	Scope        []string
	DailyQuota   int
	Remark       string
	LastCalledAt *string // nullable; nil = never called
	CreatedAt    string
	UpdatedAt    string
}

// Patch is the partial update for open_app (v11 update's allowed keys
// name/scope/daily_quota/remark). A nil pointer means "not provided"; scope and
// daily_quota use pointers so an explicit empty scope ([]string{}) or explicit
// zero quota (unlimited) is distinguishable from "omitted". UpdatedAt is
// applied only when at least one field is set (v11 updates updated_at only when
// $attributes is non-empty).
type Patch struct {
	Name       *string
	Scope      *[]string
	DailyQuota *int
	Remark     *string
	UpdatedAt  string
}

// Empty reports whether no field was provided. An empty patch still locks the
// row and checks existence (404 on a missing id) but writes nothing, mirroring
// v11's early return after the existence check.
func (p Patch) Empty() bool {
	return p.Name == nil && p.Scope == nil && p.DailyQuota == nil && p.Remark == nil
}

// Store is the persistence boundary for this slice. Each lock method is one
// database transaction mirroring v11 OpenAppService: SELECT ... FOR UPDATE of
// the target row, then the write, both inside DeadlockRetry. A GORM adapter
// implements Store in gorm.go; MemoryStore backs tests and local dev.
type Store interface {
	// List returns all rows in no particular order (the service filters and
	// orders id descending, mirroring v11 list()).
	List(ctx context.Context) ([]Row, error)

	// Find returns the row by id, or ErrNotFound.
	Find(ctx context.Context, id uint64) (*Row, error)

	// Insert persists a new row and returns its assigned id. It returns
	// ErrDuplicateKey when the app_key is already taken so the service can
	// regenerate and retry.
	Insert(ctx context.Context, r Row) (uint64, error)

	// LockAndUpdate locks the row and applies the non-nil patch fields (plus
	// UpdatedAt when the patch is non-empty). Returns ErrNotFound on a missing
	// id.
	LockAndUpdate(ctx context.Context, id uint64, patch Patch) error

	// LockAndUpdateStatus locks the row and sets status/updated_at.
	LockAndUpdateStatus(ctx context.Context, id uint64, status int8, updatedAt string) error

	// LockAndResetSecret locks the row and overwrites app_secret (protected)
	// and updated_at.
	LockAndResetSecret(ctx context.Context, id uint64, protected, updatedAt string) error

	// LockAndDelete locks the row and hard-deletes it (no soft delete).
	LockAndDelete(ctx context.Context, id uint64) error
}

// MemoryStore is an in-memory Store for tests and local development. It is not
// shared across processes and must not be used to persist real data. It
// faithfully emulates the atomic semantics the GORM adapter must provide: a
// single mutex serializes every operation (standing in for SELECT ... FOR
// UPDATE) and inserts are duplicate-key checked against app_key.
type MemoryStore struct {
	mu     sync.Mutex
	byID   map[uint64]Row
	byKey  map[string]uint64 // app_key -> id
	nextID uint64
}

// NewMemoryStore returns an empty in-memory store (ids start at 1).
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		byID:   make(map[uint64]Row),
		byKey:  make(map[string]uint64),
		nextID: 1,
	}
}

// List implements Store.
func (m *MemoryStore) List(_ context.Context) ([]Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Row, 0, len(m.byID))
	for _, r := range m.byID {
		out = append(out, cloneRow(r))
	}
	return out, nil
}

// Find implements Store.
func (m *MemoryStore) Find(_ context.Context, id uint64) (*Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.byID[id]
	if !ok {
		return nil, ErrNotFound
	}
	c := cloneRow(r)
	return &c, nil
}

// Insert implements Store.
func (m *MemoryStore) Insert(_ context.Context, r Row) (uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, dup := m.byKey[r.AppKey]; dup {
		return 0, ErrDuplicateKey
	}
	r.ID = m.nextID
	m.nextID++
	m.byID[r.ID] = cloneRow(r)
	m.byKey[r.AppKey] = r.ID
	return r.ID, nil
}

// LockAndUpdate implements Store.
func (m *MemoryStore) LockAndUpdate(_ context.Context, id uint64, patch Patch) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.byID[id]
	if !ok {
		return ErrNotFound
	}
	if patch.Empty() {
		return nil
	}
	if patch.Name != nil {
		r.Name = *patch.Name
	}
	if patch.Scope != nil {
		r.Scope = append([]string(nil), (*patch.Scope)...)
	}
	if patch.DailyQuota != nil {
		r.DailyQuota = *patch.DailyQuota
	}
	if patch.Remark != nil {
		r.Remark = *patch.Remark
	}
	r.UpdatedAt = patch.UpdatedAt
	m.byID[id] = r
	return nil
}

// LockAndUpdateStatus implements Store.
func (m *MemoryStore) LockAndUpdateStatus(_ context.Context, id uint64, status int8, updatedAt string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.byID[id]
	if !ok {
		return ErrNotFound
	}
	r.Status = status
	r.UpdatedAt = updatedAt
	m.byID[id] = r
	return nil
}

// LockAndResetSecret implements Store.
func (m *MemoryStore) LockAndResetSecret(_ context.Context, id uint64, protected, updatedAt string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.byID[id]
	if !ok {
		return ErrNotFound
	}
	r.AppSecret = protected
	r.UpdatedAt = updatedAt
	m.byID[id] = r
	return nil
}

// LockAndDelete implements Store.
func (m *MemoryStore) LockAndDelete(_ context.Context, id uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.byID[id]
	if !ok {
		return ErrNotFound
	}
	delete(m.byID, id)
	delete(m.byKey, r.AppKey)
	return nil
}

// Rows returns a defensive copy of every persisted row in ascending id order,
// for test assertions.
func (m *MemoryStore) Rows() []Row {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Row, 0, len(m.byID))
	for _, r := range m.byID {
		out = append(out, cloneRow(r))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// RowCount returns the number of persisted rows.
func (m *MemoryStore) RowCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.byID)
}

// cloneRow deep-copies a Row so stored data is never shared with callers.
func cloneRow(r Row) Row {
	r.Scope = append([]string(nil), r.Scope...)
	if r.LastCalledAt != nil {
		v := *r.LastCalledAt
		r.LastCalledAt = &v
	}
	return r
}
