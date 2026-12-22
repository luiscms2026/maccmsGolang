package websitepage

import (
	"context"
	"fmt"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"gorm.io/gorm"
)

// websiteListColumns / websiteDetailColumns are the explicit projections.
var websiteListColumns = []string{
	"id", "type_id", "type_id_1", "name", "sub", "en", "letter", "color", "pic",
	"area", "lang", "score", "hits", "hits_day", "hits_week", "hits_month",
	"created_at", "updated_at", "recycled_at", "status",
}

var websiteDetailColumns = []string{
	"id", "type_id", "type_id_1", "name", "sub", "en", "status", "letter", "color",
	"jump_url", "pic", "pic_screenshot", "logo", "area", "lang", "level", "hits",
	"hits_day", "hits_week", "hits_month", "score", "score_num", "up", "down",
	"remarks", "blurb", "content", "created_at", "updated_at", "recycled_at",
}

var orderColumns = map[string]string{
	"time": "updated_at", "time_add": "created_at", "id": "id", "hits": "hits",
	"hits_day": "hits_day", "hits_week": "hits_week", "hits_month": "hits_month",
	"score": "score", "up": "up", "down": "down", "level": "level",
}

// queryList runs the filtered website list.
func (s *Service) queryList(ctx context.Context, lq listQuery) ([]websiteRow, int64, error) {
	q := s.db.WithContext(ctx).Table("website").
		Where("status = ? AND recycled_at IS NULL", 1)
	q = applyWebsiteFilters(q, lq)

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("websitepage: website count: %w", err)
	}

	q = applyWebsiteOrder(q, lq, s.db)

	var rows []websiteRow
	err := q.Select(websiteListColumns).
		Offset((lq.Page - 1) * lq.PerPage).
		Limit(lq.PerPage).
		Find(&rows).Error
	if err != nil {
		return nil, 0, fmt.Errorf("websitepage: website list: %w", err)
	}
	return rows, total, nil
}

func applyWebsiteFilters(q *gorm.DB, lq listQuery) *gorm.DB {
	if lq.TypeID != nil {
		q = q.Where("(type_id = ? OR type_id_1 = ?)", *lq.TypeID, *lq.TypeID)
	}
	if lq.WD != nil {
		pattern := "%" + escapeLike(*lq.WD) + "%"
		q = q.Where("(name LIKE ? ESCAPE '\\' OR en LIKE ? ESCAPE '\\')", pattern, pattern)
	}
	if lq.Class != nil {
		q = q.Where(
			"EXISTS (SELECT 1 FROM content_class cc JOIN class c ON c.id = cc.class_id WHERE cc.mid = ? AND cc.rid = website.id AND c.name = ?)",
			MID, *lq.Class,
		)
	}
	if lq.Tag != nil {
		q = q.Where(
			"EXISTS (SELECT 1 FROM content_tag ct JOIN tag t ON t.id = ct.tag_id WHERE ct.mid = ? AND ct.rid = website.id AND t.name = ?)",
			MID, *lq.Tag,
		)
	}
	if len(lq.Letters) > 0 {
		q = q.Where("letter IN ?", lq.Letters)
	}
	if len(lq.Levels) > 0 {
		q = q.Where("level IN ?", lq.Levels)
	}
	if lq.IDs != nil {
		if len(lq.IDs) == 0 {
			q = q.Where("1 = 0")
		} else {
			q = q.Where("id IN ?", lq.IDs)
		}
	}
	if len(lq.Areas) > 0 {
		q = q.Where("area IN ?", lq.Areas)
	}
	if len(lq.Langs) > 0 {
		q = q.Where("lang IN ?", lq.Langs)
	}
	if len(lq.Names) > 0 {
		q = q.Where("name IN ?", lq.Names)
	}
	return q
}

func applyWebsiteOrder(q *gorm.DB, lq listQuery, db *gorm.DB) *gorm.DB {
	if lq.Order == "rnd" {
		if db.Dialector.Name() == "sqlite" {
			return q.Order("RANDOM()")
		}
		return q.Order("RAND()")
	}
	col, ok := orderColumns[lq.Order]
	if !ok {
		col = "updated_at"
	}
	dir := "DESC"
	if lq.Sort == "asc" {
		dir = "ASC"
	}
	return q.Order(col + " " + dir).Order("id " + dir)
}

func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

// findVisibleWebsite returns the visible website row by id, or nil.
func (s *Service) findVisibleWebsite(ctx context.Context, id uint32) (*websiteRow, error) {
	var row websiteRow
	err := s.db.WithContext(ctx).Table("website").
		Select(websiteDetailColumns).
		Where("id = ? AND status = ? AND recycled_at IS NULL", id, 1).
		First(&row).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("websitepage: find website: %w", err)
	}
	return &row, nil
}

// websiteI18n returns the website_i18n rows for ids and lang (empty for default).
func (s *Service) websiteI18n(ctx context.Context, ids []uint32, lang string) (map[uint32]websiteI18nRow, error) {
	out := map[uint32]websiteI18nRow{}
	if len(ids) == 0 || lang == s.cfg.defaultLang() {
		return out, nil
	}
	var rows []websiteI18nRow
	err := s.db.WithContext(ctx).Table("website_i18n").
		Where("website_id IN ? AND lang = ?", ids, lang).
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("websitepage: website_i18n: %w", err)
	}
	for _, r := range rows {
		out[r.WebsiteID] = r
	}
	return out, nil
}

// translatedLangs returns the default language plus every language with a
// non-empty website_i18n name for id.
func (s *Service) translatedLangs(ctx context.Context, id uint32) ([]string, error) {
	langs := []string{s.cfg.defaultLang()}
	var rows []struct {
		Lang string `gorm:"column:lang"`
		Name string `gorm:"column:name"`
	}
	err := s.db.WithContext(ctx).Table("website_i18n").
		Select("lang", "name").
		Where("website_id = ?", id).
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("websitepage: translated langs: %w", err)
	}
	for _, r := range rows {
		if r.Lang != s.cfg.defaultLang() && r.Name != "" {
			langs = append(langs, r.Lang)
		}
	}
	return langs, nil
}

// namesFor returns the tag/class names for a website id (v11 namesFor).
func (s *Service) namesFor(ctx context.Context, websiteID uint32, relationTable, dictTable, dictIDCol string) ([]string, error) {
	var ids []uint32
	err := s.db.WithContext(ctx).Table(relationTable).
		Where("mid = ? AND rid = ?", MID, websiteID).
		Order("sort ASC").
		Pluck(dictIDCol, &ids).Error
	if err != nil {
		return nil, fmt.Errorf("websitepage: %s ids: %w", relationTable, err)
	}
	if len(ids) == 0 {
		return []string{}, nil
	}
	var names []string
	err = s.db.WithContext(ctx).Table(dictTable).
		Where("id IN ?", ids).Order("id ASC").Pluck("name", &names).Error
	if err != nil {
		return nil, fmt.Errorf("websitepage: %s names: %w", dictTable, err)
	}
	out := make([]string, 0, len(names))
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	return out, nil
}

// buildWebsitePath renders the url_rule website detail path (unprefixed).
func (s *Service) buildWebsitePath(ctx context.Context, id uint32, rawEn string) (string, error) {
	alias, err := s.urls.ResolveAlias(urlrule.KindWebsite, int64(id), rawEn)
	if err != nil {
		return "", err
	}
	return s.urls.Build(ctx, urlrule.KindWebsite, urlrule.Params{"id": int64(id), "en": alias})
}
