package livepage

import (
	"context"
	"fmt"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"gorm.io/gorm"
)

// liveListColumns / liveDetailColumns are the explicit projections.
var liveListColumns = []string{
	"id", "cate_id", "name", "sub", "en", "pic", "blurb", "hits", "hits_day",
	"hits_week", "hits_month", "updated_at",
}

var liveDetailColumns = []string{
	"id", "cate_id", "name", "sub", "en", "pic", "blurb", "hits", "hits_day",
	"hits_week", "hits_month", "content", "updated_at",
}

// queryList runs the live list. cateID == nil -> updated_at DESC, id DESC;
// cateID != nil -> sort DESC, id ASC (v11 buildList).
func (s *Service) queryList(ctx context.Context, cateID *int32, page, perPage int) ([]liveRow, int64, error) {
	q := s.db.WithContext(ctx).Table("live").Where("status = ?", 1)
	if cateID != nil {
		q = q.Where("cate_id = ?", *cateID)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("livepage: live count: %w", err)
	}

	if cateID != nil {
		q = q.Order("sort DESC").Order("id ASC")
	} else {
		q = q.Order("updated_at DESC").Order("id DESC")
	}

	var rows []liveRow
	err := q.Select(liveListColumns).
		Offset((page - 1) * perPage).
		Limit(perPage).
		Find(&rows).Error
	if err != nil {
		return nil, 0, fmt.Errorf("livepage: live list: %w", err)
	}
	return rows, total, nil
}

// findVisibleLive returns the visible live row by id, or nil.
func (s *Service) findVisibleLive(ctx context.Context, id uint32) (*liveRow, error) {
	var row liveRow
	err := s.db.WithContext(ctx).Table("live").
		Select(liveDetailColumns).
		Where("id = ? AND status = ?", id, 1).
		First(&row).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("livepage: find live: %w", err)
	}
	return &row, nil
}

// liveURLs returns the live_url lines ordered by sort ASC.
func (s *Service) liveURLs(ctx context.Context, liveID uint32) ([]liveURLRow, error) {
	var rows []liveURLRow
	err := s.db.WithContext(ctx).Table("live_url").
		Select("sort", "quality", "protocol", "url").
		Where("live_id = ?", liveID).
		Order("sort ASC").
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("livepage: live_url: %w", err)
	}
	return rows, nil
}

// categories returns the enabled live categories ordered sort ASC, id ASC.
func (s *Service) categories(ctx context.Context) ([]liveCategoryRow, error) {
	var rows []liveCategoryRow
	err := s.db.WithContext(ctx).Table("live_category").
		Select("id", "name", "en", "pic").
		Where("status = ?", 1).
		Order("sort ASC").Order("id ASC").
		Limit(100).
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("livepage: live_category: %w", err)
	}
	return rows, nil
}

// buildLivePath renders the url_rule live detail path (unprefixed).
func (s *Service) buildLivePath(ctx context.Context, id uint32, rawEn string) (string, error) {
	alias, err := s.urls.ResolveAlias(urlrule.KindLive, int64(id), rawEn)
	if err != nil {
		return "", err
	}
	return s.urls.Build(ctx, urlrule.KindLive, urlrule.Params{"id": int64(id), "en": alias})
}
