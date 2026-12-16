package livegorm

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/live/public"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/visibility"
	"gorm.io/gorm"
)

// PublicStore adapts public.Store to a *gorm.DB over the live and live_url
// tables. It is a plain read adapter: it never applies visibility or the
// business ordering (the public.Service owns both) — it only returns the raw
// rows and the persisted url sort values verbatim.
type PublicStore struct {
	db *gorm.DB
}

// NewPublicStore returns a PublicStore backed by db.
func NewPublicStore(db *gorm.DB) *PublicStore {
	return &PublicStore{db: db}
}

var _ public.Store = (*PublicStore)(nil)

// List implements public.Store. It returns every live row matching the optional
// category filter (nil = no filter), in id order for a deterministic underlying
// collection; visibility and ordering are the service's job.
func (s *PublicStore) List(ctx context.Context, cateID *uint32) ([]public.LiveRow, error) {
	q := s.db.WithContext(ctx).Model(&Live{})
	if cateID != nil {
		q = q.Where("cate_id = ?", *cateID)
	}
	var models []Live
	if err := q.Order("id ASC").Find(&models).Error; err != nil {
		return nil, err
	}
	rows := make([]public.LiveRow, 0, len(models))
	for i := range models {
		rows = append(rows, toLiveRow(&models[i]))
	}
	return rows, nil
}

// Detail implements public.Store. It returns the raw row (no visibility
// filter), or (nil, nil) when the id does not exist.
func (s *PublicStore) Detail(ctx context.Context, id uint32) (*public.LiveRow, error) {
	var m Live
	err := s.db.WithContext(ctx).Where("id = ?", id).Take(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	row := toLiveRow(&m)
	return &row, nil
}

// URLs implements public.Store. It returns the persisted live_url rows for id
// ordered by sort ASC (the service keeps every sort value verbatim — gaps are
// never compressed).
func (s *PublicStore) URLs(ctx context.Context, id uint32) ([]public.PublicLiveURL, error) {
	var models []LiveURL
	if err := s.db.WithContext(ctx).Where("live_id = ?", id).Order("sort ASC").Find(&models).Error; err != nil {
		return nil, err
	}
	urls := make([]public.PublicLiveURL, 0, len(models))
	for _, u := range models {
		urls = append(urls, public.PublicLiveURL{
			Sort: int(u.Sort), Quality: u.Quality, Protocol: u.Protocol, URL: u.URL,
		})
	}
	return urls, nil
}

func toLiveRow(m *Live) public.LiveRow {
	return public.LiveRow{
		ID:        m.ID,
		CateID:    m.CateID,
		Status:    visibility.Status(m.Status),
		Sort:      uint32(m.Sort),
		Name:      m.Name,
		Sub:       m.Sub,
		En:        m.En,
		Pic:       m.Pic,
		Blurb:     m.Blurb,
		Content:   derefStr(m.Content),
		Hits:      m.Hits,
		HitsDay:   m.HitsDay,
		HitsWeek:  m.HitsWeek,
		HitsMonth: m.HitsMonth,
		UpdatedAt: formatTime(m.Updated),
	}
}
