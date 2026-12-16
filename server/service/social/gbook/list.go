package gbook

import "context"

// List pagination bounds mirroring v11 Pagination
// (app/common/validate/Pagination.php) and GbookListValidate: page 1..PageMax,
// per_page 1..100, default per_page = config.gbook.pagesize (DefaultPageSize
// when unset). They are the service-side guards; the HTTP adapter validates the
// raw query values with the same bounds before this call.
const (
	// PageMax is the `page` upper bound (v11 Pagination::PAGE_MAX).
	PageMax = 1000000000

	// PerPageMax is the `per_page` upper bound (v11 `between:1,100`).
	PerPageMax = 100

	// DefaultPageSize is the fallback per_page when config.gbook.pagesize is 0.
	DefaultPageSize = 20
)

// ListItem is one row of the public guestbook list, mirroring v11
// GbookService::format(): content/reply are restored one level (safe to render
// raw), replied_at is "" when null.
type ListItem struct {
	ID        int64
	RID       uint32
	UserID    int64
	UserName  string
	Content   string
	Status    int8
	Reply     string
	RepliedAt string
	CreatedAt string
}

// ListPage is one page of the public guestbook list.
type ListPage struct {
	Items   []ListItem
	Total   int
	Page    int
	PerPage int
}

// List returns one page of the public guestbook for a rid partition. It
// mirrors v11 GbookService::list(): the board must be enabled, status=1 rows
// are always visible, and a logged-in member additionally sees their own rows
// (any status, matched by user_id) — so a pending/blocked row is visible to
// its author and invisible to everyone else. Guests see only status=1 rows.
//
// page/perPage are 1-based; a non-positive value falls back to the defaults
// (perPage first tries config.gbook.pagesize). page > PageMax or perPage >
// PerPageMax is validation_failed. rid is the partition and is not clamped: a
// negative or oversized rid matches no partition (unlike the submit path's
// normalizeRID).
func (s *Service) List(ctx context.Context, viewer *Viewer, rid int64, page, perPage int) (*ListPage, error) {
	cfg := s.config()
	if !cfg.Enabled {
		return nil, ErrGbookDisabled
	}
	if page <= 0 {
		page = 1
	}
	if page > PageMax {
		return nil, ErrValidationFailed
	}
	if perPage <= 0 {
		perPage = cfg.PageSize
		if perPage <= 0 {
			perPage = DefaultPageSize
		}
	}
	if perPage > PerPageMax {
		return nil, ErrValidationFailed
	}

	viewerID := int64(0)
	if viewer != nil {
		viewerID = viewer.ID
	}

	total, err := s.store.Count(ctx, rid, viewerID)
	if err != nil {
		return nil, err
	}
	rows, err := s.store.List(ctx, rid, viewerID, (page-1)*perPage, perPage)
	if err != nil {
		return nil, err
	}

	items := make([]ListItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, listItem(r))
	}
	return &ListPage{Items: items, Total: total, Page: page, PerPage: perPage}, nil
}

// listItem builds the public list representation of one row: content/reply are
// restored one level; user_name is the stored `name` snapshot. For members v11
// re-resolves the *current* display name from the `user` table
// (resolveUserNames); that lookup is the adapter's concern and is outside this
// self-contained slice.
func listItem(r Row) ListItem {
	item := ListItem{
		ID:        r.ID,
		RID:       r.RID,
		UserID:    r.UserID,
		UserName:  r.Name,
		Content:   Restore(r.Content),
		Status:    r.Status,
		Reply:     Restore(r.Reply),
		CreatedAt: r.CreatedAt,
	}
	if r.RepliedAt != nil {
		item.RepliedAt = *r.RepliedAt
	}
	return item
}
