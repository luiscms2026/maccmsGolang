package tags

import (
	"context"
	"errors"
	"sort"
)

// Lister is the optional read-model capability behind GET /admin/tags
// (v11 TagService::list, order id ASC + pagination). Stores that back the
// admin list implement it; MemoryStore and the GORM adapter do. Adapters that
// only back create/delete/recount (the read/recount integration slice)
// implement Store alone and keep compiling.
type Lister interface {
	List(ctx context.Context, page, perPage int) ([]Tag, int, error)
}

// ErrListUnsupported is returned by Service.List when the backing Store does
// not implement Lister. It is a Go-side capability gap, not a v11 machine code.
var ErrListUnsupported = errors.New("tags: store does not support list")

// List returns the paginated tag dictionary ordered id ASC (v11
// TagService::list). page is 1-indexed and perPage is the page size (bounds are
// the HTTP adapter's concern); an out-of-range page is an empty (non-nil) page.
func (s *Service) List(ctx context.Context, page, perPage int) ([]Tag, int, error) {
	l, ok := s.store.(Lister)
	if !ok {
		return nil, 0, ErrListUnsupported
	}
	items, total, err := l.List(ctx, page, perPage)
	if err != nil {
		return nil, 0, err
	}
	if items == nil {
		items = []Tag{}
	}
	return items, total, nil
}

// List implements Lister (id ASC order + pagination).
func (m *MemoryStore) List(_ context.Context, page, perPage int) ([]Tag, int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	rows := make([]Tag, 0, len(m.tags))
	for _, t := range m.tags {
		rows = append(rows, *t)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })

	total := len(rows)
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	start := (page - 1) * perPage
	if start >= total {
		return []Tag{}, total, nil
	}
	end := start + perPage
	if end > total {
		end = total
	}
	return rows[start:end], total, nil
}
