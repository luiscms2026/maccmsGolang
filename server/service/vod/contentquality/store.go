package contentquality

import (
	"context"
	"sync"
)

// scoreKey is the (mid, rid) composite key used by MemoryRepository.
type scoreKey struct {
	mid int
	rid int
}

// MemoryRepository is an in-memory Repository for tests and local development
// only. It is not shared across processes and must not be used to persist real
// data.
type MemoryRepository struct {
	mu    sync.RWMutex
	rows  map[scoreKey]Score
	names map[scoreKey]string
	err   error
}

// NewMemoryRepository returns an empty in-memory repository.
func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{
		rows:  make(map[scoreKey]Score),
		names: make(map[scoreKey]string),
	}
}

// Seed adds one score row and its content name.
func (m *MemoryRepository) Seed(s Score, name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := scoreKey{int(s.Mid), int(s.Rid)}
	m.rows[k] = s
	m.names[k] = name
}

// SetError makes every subsequent read return err. Pass nil to clear.
func (m *MemoryRepository) SetError(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.err = err
}

// HasScoreRow implements quality.Repository.
func (m *MemoryRepository) HasScoreRow(_ context.Context, mid, rid int) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.err != nil {
		return false, m.err
	}
	_, ok := m.rows[scoreKey{mid, rid}]
	return ok, nil
}

// List implements Repository.
func (m *MemoryRepository) List(_ context.Context, mid *int) ([]Score, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.err != nil {
		return nil, m.err
	}
	out := make([]Score, 0, len(m.rows))
	for k, s := range m.rows {
		if mid != nil && k.mid != *mid {
			continue
		}
		out = append(out, s)
	}
	return out, nil
}

// Find implements Repository: a missing row yields (nil, nil).
func (m *MemoryRepository) Find(_ context.Context, mid, rid int) (*Score, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.err != nil {
		return nil, m.err
	}
	s, ok := m.rows[scoreKey{mid, rid}]
	if !ok {
		return nil, nil
	}
	cp := s
	return &cp, nil
}

// Names implements Repository.
func (m *MemoryRepository) Names(_ context.Context, mid int, rids []int) (map[int]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.err != nil {
		return nil, m.err
	}
	out := make(map[int]string, len(rids))
	for _, rid := range rids {
		if name, ok := m.names[scoreKey{mid, rid}]; ok {
			out[rid] = name
		}
	}
	return out, nil
}
