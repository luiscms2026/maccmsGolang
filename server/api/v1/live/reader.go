package live

import (
	"context"
	"errors"
	"strings"
	"time"

	livegorm "github.com/flipped-aurora/gin-vue-admin/server/service/live/gorm"
	"gorm.io/gorm"
)

// liveTimeLayout is the v11 DATETIME string shape ("Y-m-d H:i:s") used when
// created_at/updated_at/hits_at are surfaced. It matches the PHP `date('Y-m-d
// H:i:s')` values the write store persists.
const liveTimeLayout = "2006-01-02 15:04:05"

// GormChannelReader is the production admin-read adapter for live channels
// (v11 LiveService::list/detail) over the live / live_url / live_i18n tables.
// It is a plain read adapter: it applies the list filter (cate_id/status/wd
// LIKE), the list ordering (sort DESC, id DESC — v11 "照 v10 live_sort desc,
// live_id desc"), and the full detail assembly (format + urls sort ASC + i18n),
// but never applies the public visibility predicate (the admin list/detail show
// disabled channels too).
type GormChannelReader struct {
	db *gorm.DB
}

// NewGormChannelReader returns a GormChannelReader backed by db.
func NewGormChannelReader(db *gorm.DB) *GormChannelReader {
	return &GormChannelReader{db: db}
}

var _ ChannelReader = (*GormChannelReader)(nil)

// List implements ChannelReader. It returns every live channel matching the
// optional filter (cate_id/status/wd), ordered sort DESC/id DESC, paginated,
// plus the total row count. The items are trimmed to the 14-key
// AdminChannelListItem shape (no sub/blurb/urls/content).
func (r *GormChannelReader) List(ctx context.Context, f AdminListFilter, page, perPage int) ([]AdminChannelListItem, int, error) {
	q := r.db.WithContext(ctx).Model(&livegorm.Live{})
	if f.CateID != nil {
		q = q.Where("cate_id = ?", *f.CateID)
	}
	if f.Status != nil {
		q = q.Where("status = ?", *f.Status)
	}
	if f.Wd != nil {
		like := "%" + escapeLike(*f.Wd) + "%"
		q = q.Where("(name LIKE ? OR sub LIKE ? OR en LIKE ?)", like, like, like)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		return []AdminChannelListItem{}, int(total), nil
	}

	var rows []livegorm.Live
	if err := q.Order("sort DESC, id DESC").
		Offset((page - 1) * perPage).Limit(perPage).
		Find(&rows).Error; err != nil {
		return nil, 0, err
	}

	items := make([]AdminChannelListItem, 0, len(rows))
	for i := range rows {
		m := &rows[i]
		items = append(items, AdminChannelListItem{
			ID:        m.ID,
			CateID:    m.CateID,
			Name:      m.Name,
			En:        m.En,
			Status:    m.Status,
			Sort:      uint32(m.Sort),
			Level:     m.Level,
			IsLocked:  m.IsLocked,
			Pic:       m.Pic,
			Hits:      m.Hits,
			HitsDay:   m.HitsDay,
			HitsWeek:  m.HitsWeek,
			HitsMonth: m.HitsMonth,
			UpdatedAt: fmtTimePtr(m.Updated),
		})
	}
	return items, int(total), nil
}

// Detail implements ChannelReader. It returns the full 21-key AdminChannel for
// id (v11 LiveService::detail): the format() fields (hits*/hits_at/created_at/
// updated_at included) plus urls (sort ASC, sort values kept verbatim) and i18n
// (lang → name/sub/blurb/content). A missing id is ErrChannelNotFound (404).
func (r *GormChannelReader) Detail(ctx context.Context, id uint32) (*AdminChannel, error) {
	var m livegorm.Live
	err := r.db.WithContext(ctx).Where("id = ?", id).Take(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrChannelNotFound
	}
	if err != nil {
		return nil, err
	}

	var urls []livegorm.LiveURL
	if err := r.db.WithContext(ctx).Where("live_id = ?", id).Order("sort ASC").Find(&urls).Error; err != nil {
		return nil, err
	}
	var i18ns []livegorm.LiveI18n
	if err := r.db.WithContext(ctx).Where("live_id = ?", id).Order("lang ASC").Find(&i18ns).Error; err != nil {
		return nil, err
	}

	out := &AdminChannel{
		ID:        m.ID,
		CateID:    m.CateID,
		Name:      m.Name,
		Sub:       m.Sub,
		En:        m.En,
		Pic:       m.Pic,
		Status:    m.Status,
		IsLocked:  m.IsLocked,
		Sort:      uint32(m.Sort),
		Level:     m.Level,
		Hits:      m.Hits,
		HitsDay:   m.HitsDay,
		HitsWeek:  m.HitsWeek,
		HitsMonth: m.HitsMonth,
		Blurb:     m.Blurb,
		Content:   derefContent(m.Content),
		HitsAt:    fmtTimePtr(m.HitsAt),
		CreatedAt: fmtTimePtr(m.Created),
		UpdatedAt: fmtTimePtr(m.Updated),
		URLs:      make([]AdminChannelURL, 0, len(urls)),
		I18n:      make(map[string]AdminChannelI18n, len(i18ns)),
	}
	for _, u := range urls {
		out.URLs = append(out.URLs, AdminChannelURL{
			Sort: int(u.Sort), Quality: u.Quality, Protocol: u.Protocol, URL: u.URL,
		})
	}
	for _, e := range i18ns {
		out.I18n[e.Lang] = AdminChannelI18n{
			Name: e.Name, Sub: e.Sub, Blurb: e.Blurb, Content: derefContent(e.Content),
		}
	}
	return out, nil
}

// GormCategoryReader is the production admin-read adapter for live categories
// (v11 LiveCategoryService::list/detail) over the live_category table. It
// returns the full 8-key AdminCategory shape (created_at/updated_at included),
// ordered sort ASC/id ASC.
type GormCategoryReader struct {
	db *gorm.DB
}

// NewGormCategoryReader returns a GormCategoryReader backed by db.
func NewGormCategoryReader(db *gorm.DB) *GormCategoryReader {
	return &GormCategoryReader{db: db}
}

var _ CategoryReader = (*GormCategoryReader)(nil)

// List implements CategoryReader: sort ASC, id ASC, paginated, plus the total.
func (r *GormCategoryReader) List(ctx context.Context, page, perPage int) ([]AdminCategory, int, error) {
	db := r.db.WithContext(ctx).Model(&livegorm.LiveCategory{})
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		return []AdminCategory{}, int(total), nil
	}

	var rows []livegorm.LiveCategory
	if err := db.Order("sort ASC, id ASC").
		Offset((page - 1) * perPage).Limit(perPage).
		Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	items := make([]AdminCategory, 0, len(rows))
	for i := range rows {
		items = append(items, toAdminCategory(&rows[i]))
	}
	return items, int(total), nil
}

// Detail implements CategoryReader: the full 8-key category for id. A missing
// id is ErrCategoryNotFound (404).
func (r *GormCategoryReader) Detail(ctx context.Context, id uint32) (*AdminCategory, error) {
	var m livegorm.LiveCategory
	err := r.db.WithContext(ctx).Where("id = ?", id).Take(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrCategoryNotFound
	}
	if err != nil {
		return nil, err
	}
	c := toAdminCategory(&m)
	return &c, nil
}

// toAdminCategory maps a live_category model row onto the 8-key admin shape.
func toAdminCategory(m *livegorm.LiveCategory) AdminCategory {
	return AdminCategory{
		ID:        m.ID,
		Name:      m.Name,
		En:        m.En,
		Pic:       m.Pic,
		Sort:      uint32(m.Sort),
		Status:    m.Status,
		CreatedAt: fmtTimePtr(m.Created),
		UpdatedAt: fmtTimePtr(m.Updated),
	}
}

// fmtTimePtr renders a nullable DATETIME as a *string ("Y-m-d H:i:s"), mapping
// NULL to nil (JSON null).
func fmtTimePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(liveTimeLayout)
	return &s
}

// derefContent maps a nullable TEXT column to "" when NULL (v11 casts the
// column with (string), so NULL reads back as "").
func derefContent(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// escapeLike mirrors v11 LiveService::escapeLike (the `\`/`%`/`_` escapes for a
// LIKE pattern), relying on the MySQL default escape character `\`. It is used
// for the admin list `wd` filter.
func escapeLike(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `%`, `\%`)
	value = strings.ReplaceAll(value, `_`, `\_`)
	return value
}
