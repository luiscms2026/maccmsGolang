package ipblock

import (
	"context"
	"sort"
	"sync"
	"time"
)

// Store is the persistence boundary for this slice. A GORM adapter implements
// it in production over the v11 `ip_block` table; MemoryStore backs tests and
// local development. The pass/block decision never consults Store (Valkey is
// the single data source); Store serves create/revoke/list/find — the audit
// and management half.
type Store interface {
	// Insert persists a new ip_block row and sets row.ID from the generated
	// primary key.
	Insert(ctx context.Context, row *BlockRow) error

	// FindByID returns the row for id, or ErrNotFound.
	FindByID(ctx context.Context, id int64) (*BlockRow, error)

	// FindActiveByTarget returns the newest active block for (ipOrCIDR,
	// source): revoked_at IS NULL AND expires_at > now, ordered id desc.
	// It returns (nil, nil) when none exists.
	FindActiveByTarget(ctx context.Context, ipOrCIDR, source, now string) (*BlockRow, error)

	// MarkRevoked sets revoked_at/revoked_by on the row for id (soft delete).
	MarkRevoked(ctx context.Context, id int64, revokedAt, revokedBy string) error

	// ActiveTargetIDs returns the ids of active manual blocks whose ip_or_cidr
	// equals ipOrCIDR, ordered id asc (for revokeByTarget).
	ActiveTargetIDs(ctx context.Context, ipOrCIDR, now string) ([]int64, error)

	// List returns the rows matching f ordered id desc, plus the total count
	// before pagination. now is the "Y-m-d H:i:s" reference for the active
	// filter.
	List(ctx context.Context, f ListFilter, now string, page, perPage int) ([]BlockRow, int64, error)
}

// ListFilter carries the management-list filters (v11 IpBlockService::adminList).
// A nil Source means "no source filter"; a nil Active means "no active filter";
// Active=true selects revoked_at IS NULL AND expires_at > now; Active=false
// selects the complement (revoked or expired).
type ListFilter struct {
	Source *string
	Active *bool
}

// ListResult is the management-list page.
type ListResult struct {
	Items []BlockRow `json:"items"`
	Total int64      `json:"total"`
}

// MemoryStore is an in-memory Store intended for tests and local development
// only; it is not shared across processes and must not be used to persist real
// data. It faithfully emulates the active predicate and the id-desc ordering
// the GORM adapter provides.
type MemoryStore struct {
	mu     sync.Mutex
	nextID int64
	rows   map[int64]*BlockRow

	// Now produces the datetime reference; override in tests. Defaults to
	// time.Now.
	Now func() time.Time
}

// NewMemoryStore returns an empty in-memory Store with Now = time.Now.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		rows: make(map[int64]*BlockRow),
		Now:  time.Now,
	}
}

func (m *MemoryStore) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// Insert implements Store.
func (m *MemoryStore) Insert(_ context.Context, row *BlockRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	row.ID = m.nextID
	cp := *row
	m.rows[row.ID] = &cp
	return nil
}

// FindByID implements Store.
func (m *MemoryStore) FindByID(_ context.Context, id int64) (*BlockRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[id]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *r
	return &cp, nil
}

// FindActiveByTarget implements Store.
func (m *MemoryStore) FindActiveByTarget(_ context.Context, ipOrCIDR, source, now string) (*BlockRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var best *BlockRow
	for _, r := range m.rows {
		if r.IPOrCIDR != ipOrCIDR || r.Source != source {
			continue
		}
		if r.RevokedAt != nil || r.ExpiresAt <= now {
			continue
		}
		if best == nil || r.ID > best.ID {
			best = r
		}
	}
	if best == nil {
		return nil, nil
	}
	cp := *best
	return &cp, nil
}

// MarkRevoked implements Store.
func (m *MemoryStore) MarkRevoked(_ context.Context, id int64, revokedAt, revokedBy string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[id]
	if !ok {
		return ErrNotFound
	}
	r.RevokedAt = &revokedAt
	r.RevokedBy = &revokedBy
	return nil
}

// ActiveTargetIDs implements Store.
func (m *MemoryStore) ActiveTargetIDs(_ context.Context, ipOrCIDR, now string) ([]int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ids []int64
	for _, r := range m.rows {
		if r.IPOrCIDR != ipOrCIDR || r.Source != SourceManual {
			continue
		}
		if r.RevokedAt != nil || r.ExpiresAt <= now {
			continue
		}
		ids = append(ids, r.ID)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids, nil
}

// List implements Store: apply filters, order id desc, then paginate.
func (m *MemoryStore) List(_ context.Context, f ListFilter, now string, page, perPage int) ([]BlockRow, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var matched []*BlockRow
	for _, r := range m.rows {
		if f.Source != nil && r.Source != *f.Source {
			continue
		}
		if f.Active != nil {
			active := r.RevokedAt == nil && r.ExpiresAt > now
			if active != *f.Active {
				continue
			}
		}
		matched = append(matched, r)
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

	out := make([]BlockRow, 0, end-start)
	for _, r := range matched[start:end] {
		out = append(out, *r)
	}
	return out, total, nil
}
