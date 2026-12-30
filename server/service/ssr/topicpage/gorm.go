package topicpage

import (
	"context"
	"fmt"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"gorm.io/gorm"
)

// topicColumns is the explicit Select projection for the topic list/detail.
var topicColumns = []string{
	"id", "name", "en", "sub", "status", "sort", "letter", "color", "tpl",
	"mid_scope", "pic", "pic_thumb", "pic_slide", "seo_key", "seo_des", "seo_title",
	"blurb", "remarks", "level", "up", "down", "score", "score_num", "hits",
	"hits_day", "hits_week", "hits_month", "content", "updated_at", "recycled_at",
}

// orderColumns maps the topic list order key to the column.
var orderColumns = map[string]string{
	"time": "updated_at", "hits": "hits", "hits_day": "hits_day",
	"hits_week": "hits_week", "hits_month": "hits_month", "score": "score",
}

// queryList runs the topic list: visibility + level/wd filters + order desc +
// pagination.
func (s *Service) queryList(ctx context.Context, lq listQuery) ([]topicRow, int64, error) {
	q := s.db.WithContext(ctx).Table("topic").
		Where("status = ? AND recycled_at IS NULL", 1)
	if lq.Level != nil {
		q = q.Where("level = ?", *lq.Level)
	}
	if lq.WD != nil {
		pattern := "%" + escapeLike(*lq.WD) + "%"
		q = q.Where("(name LIKE ? ESCAPE '\\' OR en LIKE ? ESCAPE '\\' OR sub LIKE ? ESCAPE '\\')", pattern, pattern, pattern)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("topicpage: topic count: %w", err)
	}

	col := orderColumns[lq.Order]
	if col == "" {
		col = "updated_at"
	}
	var rows []topicRow
	err := q.Order(col + " DESC").Order("id DESC").
		Select(topicColumns).
		Offset((lq.Page - 1) * lq.PerPage).
		Limit(lq.PerPage).
		Find(&rows).Error
	if err != nil {
		return nil, 0, fmt.Errorf("topicpage: topic list: %w", err)
	}
	return rows, total, nil
}

func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

// findVisibleTopic returns the visible topic row by id, or nil.
func (s *Service) findVisibleTopic(ctx context.Context, id uint32) (*topicRow, error) {
	var row topicRow
	err := s.db.WithContext(ctx).Table("topic").
		Select(topicColumns).
		Where("id = ? AND status = ? AND recycled_at IS NULL", id, 1).
		First(&row).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("topicpage: find topic: %w", err)
	}
	return &row, nil
}

// topicI18n returns the topic_i18n rows for ids and lang (empty for default).
func (s *Service) topicI18n(ctx context.Context, ids []uint32, lang string) (map[uint32]topicI18nRow, error) {
	out := map[uint32]topicI18nRow{}
	if len(ids) == 0 || lang == s.cfg.defaultLang() {
		return out, nil
	}
	var rows []topicI18nRow
	err := s.db.WithContext(ctx).Table("topic_i18n").
		Where("topic_id IN ? AND lang = ?", ids, lang).
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("topicpage: topic_i18n: %w", err)
	}
	for _, r := range rows {
		out[r.TopicID] = r
	}
	return out, nil
}

// translatedLangs returns the default language plus every language with a
// non-empty topic_i18n name for id.
func (s *Service) translatedLangs(ctx context.Context, id uint32) ([]string, error) {
	langs := []string{s.cfg.defaultLang()}
	var rows []struct {
		Lang string `gorm:"column:lang"`
		Name string `gorm:"column:name"`
	}
	err := s.db.WithContext(ctx).Table("topic_i18n").
		Select("lang", "name").
		Where("topic_id = ?", id).
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("topicpage: translated langs: %w", err)
	}
	for _, r := range rows {
		if r.Lang != s.cfg.defaultLang() && r.Name != "" {
			langs = append(langs, r.Lang)
		}
	}
	return langs, nil
}

// tagNames returns the topic's tag names (v11 taxonomyReader.tagNames for
// mid=3).
func (s *Service) tagNames(ctx context.Context, topicID uint32) ([]string, error) {
	var ids []uint32
	err := s.db.WithContext(ctx).Table("content_tag").
		Where("mid = ? AND rid = ?", MID, topicID).
		Order("sort ASC").
		Pluck("tag_id", &ids).Error
	if err != nil {
		return nil, fmt.Errorf("topicpage: content_tag ids: %w", err)
	}
	if len(ids) == 0 {
		return []string{}, nil
	}
	var names []string
	err = s.db.WithContext(ctx).Table("tag").
		Where("id IN ?", ids).Order("id ASC").Pluck("name", &names).Error
	if err != nil {
		return nil, fmt.Errorf("topicpage: tag names: %w", err)
	}
	out := make([]string, 0, len(names))
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	return out, nil
}

// exactRelated returns the precise content_relation targets (dst_mid/dst_id)
// ordered by sort.
func (s *Service) exactRelated(ctx context.Context, topicID uint32) ([]relationRow, error) {
	var rows []relationRow
	err := s.db.WithContext(ctx).Table("content_relation").
		Select("dst_mid", "dst_id").
		Where("src_mid = ? AND src_id = ?", MID, topicID).
		Order("sort ASC").Order("id ASC").
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("topicpage: content_relation: %w", err)
	}
	return rows, nil
}

// visibleRelatedRows returns the visible vod/art rows for the given ids, keyed
// by id.
func (s *Service) visibleRelatedRows(ctx context.Context, mid int8, ids []uint32) (map[uint32]relatedRow, error) {
	out := map[uint32]relatedRow{}
	if len(ids) == 0 {
		return out, nil
	}
	table := "vod"
	if mid == MIDArt {
		table = "art"
	}
	var rows []relatedRow
	err := visibility.Exclude(s.db.WithContext(ctx).Table(table), "type_id", visibility.From(ctx).PublicIDs()).
		Select("id", "name", "en", "pic", "hits", "updated_at").
		Where("id IN ? AND status = ? AND recycled_at IS NULL", ids, 1).
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("topicpage: related %s: %w", table, err)
	}
	for _, r := range rows {
		out[r.ID] = r
	}
	return out, nil
}

// fuzzyRelated returns the visible target rows whose content_tag matches the
// topic's tag ids (v11 fuzzyRelated).
func (s *Service) fuzzyRelated(ctx context.Context, topicID uint32, targetMid int8) ([]relatedRow, error) {
	var tagIDs []uint32
	err := s.db.WithContext(ctx).Table("content_tag").
		Where("mid = ? AND rid = ?", MID, topicID).
		Pluck("tag_id", &tagIDs).Error
	if err != nil {
		return nil, fmt.Errorf("topicpage: topic tag ids: %w", err)
	}
	if len(tagIDs) == 0 {
		return nil, nil
	}
	var rids []uint32
	err = s.db.WithContext(ctx).Table("content_tag").
		Distinct("rid").
		Where("mid = ? AND tag_id IN ?", targetMid, tagIDs).
		Pluck("rid", &rids).Error
	if err != nil {
		return nil, fmt.Errorf("topicpage: fuzzy content_tag: %w", err)
	}
	if len(rids) == 0 {
		return nil, nil
	}

	table := "vod"
	if targetMid == MIDArt {
		table = "art"
	}
	var rows []relatedRow
	err = visibility.Exclude(s.db.WithContext(ctx).Table(table), "type_id", visibility.From(ctx).PublicIDs()).
		Select("id", "name", "en", "pic", "hits", "updated_at").
		Where("id IN ? AND status = ? AND recycled_at IS NULL", rids, 1).
		Order("updated_at DESC").Order("id DESC").
		Limit(maxFuzzyCandidates).
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("topicpage: fuzzy related %s: %w", table, err)
	}
	return rows, nil
}

// buildTopicPath renders the url_rule topic detail path (unprefixed).
func (s *Service) buildTopicPath(ctx context.Context, id uint32, rawEn string) (string, error) {
	alias, err := s.urls.ResolveAlias(urlrule.KindTopic, int64(id), rawEn)
	if err != nil {
		return "", err
	}
	return s.urls.Build(ctx, urlrule.KindTopic, urlrule.Params{"id": int64(id), "en": alias})
}
