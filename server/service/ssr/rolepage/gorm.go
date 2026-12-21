package rolepage

import (
	"context"
	"fmt"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"gorm.io/gorm"
)

// roleColumns is the explicit Select projection for the role list/detail.
var roleColumns = []string{
	"id", "vod_id", "actor_id", "actor_name", "name", "en", "status", "letter",
	"color", "remarks", "pic", "sort", "level", "hits", "hits_day", "hits_week",
	"hits_month", "score", "score_num", "up", "down", "jump_url", "content",
	"created_at", "updated_at", "recycled_at",
}

// orderColumns maps the `by` key to the role column.
var orderColumns = map[string]string{
	"time": "updated_at", "time_add": "created_at", "id": "id", "hits": "hits",
	"hits_day": "hits_day", "hits_week": "hits_week", "hits_month": "hits_month",
	"score": "score", "up": "up", "down": "down", "level": "level",
}

// queryList runs the role list: visibility + whitelisted filters + order +
// pagination.
func (s *Service) queryList(ctx context.Context, lq listQuery) ([]roleRow, int64, error) {
	q := s.db.WithContext(ctx).Table("role").
		Where("status = ? AND recycled_at IS NULL", 1)
	q = applyRoleFilters(q, lq)

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("rolepage: role count: %w", err)
	}

	q = applyRoleOrder(q, lq, s.db)

	var rows []roleRow
	err := q.Select(roleColumns).
		Offset((lq.Page - 1) * lq.PerPage).
		Limit(lq.PerPage).
		Find(&rows).Error
	if err != nil {
		return nil, 0, fmt.Errorf("rolepage: role list: %w", err)
	}
	return rows, total, nil
}

func applyRoleFilters(q *gorm.DB, lq listQuery) *gorm.DB {
	if lq.VodID != nil {
		q = q.Where("vod_id = ?", *lq.VodID)
	}
	if lq.Level != nil {
		q = q.Where("level = ?", *lq.Level)
	}
	if len(lq.Letters) > 0 {
		q = q.Where("letter IN ?", lq.Letters)
	}
	if lq.WD != nil {
		pattern := "%" + escapeLike(*lq.WD) + "%"
		q = q.Where("(name LIKE ? ESCAPE '\\' OR en LIKE ? ESCAPE '\\')", pattern, pattern)
	}
	return q
}

// applyRoleOrder mirrors v11 buildList: no `by` + vod_id given -> sort ASC,
// id ASC; `by=sort` -> sort+dir, id+dir; otherwise the ContentListOrder
// column + id tiebreak.
func applyRoleOrder(q *gorm.DB, lq listQuery, db *gorm.DB) *gorm.DB {
	dir := "DESC"
	if lq.Sort == "asc" {
		dir = "ASC"
	}
	if lq.By == "" {
		return q.Order("sort ASC").Order("id ASC")
	}
	if lq.By == "sort" {
		return q.Order("sort " + dir).Order("id " + dir)
	}
	if lq.By == "rnd" {
		if db.Dialector.Name() == "sqlite" {
			return q.Order("RANDOM()")
		}
		return q.Order("RAND()")
	}
	col, ok := orderColumns[lq.By]
	if !ok {
		col = "updated_at"
	}
	return q.Order(col + " " + dir).Order("id " + dir)
}

func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

// findVisibleRole returns the visible role row (status=1, not recycled) by id.
func (s *Service) findVisibleRole(ctx context.Context, id uint32) (*roleRow, error) {
	var row roleRow
	err := s.db.WithContext(ctx).Table("role").
		Select(roleColumns).
		Where("id = ? AND status = ? AND recycled_at IS NULL", id, 1).
		First(&row).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("rolepage: find role: %w", err)
	}
	return &row, nil
}

// roleI18n returns the role_i18n rows for ids and lang (empty for default).
func (s *Service) roleI18n(ctx context.Context, ids []uint32, lang string) (map[uint32]roleI18nRow, error) {
	out := map[uint32]roleI18nRow{}
	if len(ids) == 0 || lang == s.cfg.defaultLang() {
		return out, nil
	}
	var rows []roleI18nRow
	err := s.db.WithContext(ctx).Table("role_i18n").
		Where("role_id IN ? AND lang = ?", ids, lang).
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("rolepage: role_i18n: %w", err)
	}
	for _, r := range rows {
		out[r.RoleID] = r
	}
	return out, nil
}

// translatedLangs returns the default language plus every language with a
// non-empty role_i18n name for id.
func (s *Service) translatedLangs(ctx context.Context, id uint32) ([]string, error) {
	langs := []string{s.cfg.defaultLang()}
	var rows []struct {
		Lang string `gorm:"column:lang"`
		Name string `gorm:"column:name"`
	}
	err := s.db.WithContext(ctx).Table("role_i18n").
		Select("lang", "name").
		Where("role_id = ?", id).
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("rolepage: translated langs: %w", err)
	}
	for _, r := range rows {
		if r.Lang != s.cfg.defaultLang() && r.Name != "" {
			langs = append(langs, r.Lang)
		}
	}
	return langs, nil
}

// latestForVod returns the same-film visible roles (v11 latestForVod), ordered
// updated_at DESC / id DESC, capped at roleSiblingLimit.
func (s *Service) latestForVod(ctx context.Context, vodID uint32, lang string) ([]RoleCard, error) {
	if vodID == 0 {
		return []RoleCard{}, nil
	}
	var rows []roleRow
	err := s.db.WithContext(ctx).Table("role").
		Select(roleColumns).
		Where("vod_id = ? AND status = ? AND recycled_at IS NULL", vodID, 1).
		Order("updated_at DESC").Order("id DESC").
		Limit(roleSiblingLimit).
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("rolepage: latest for vod: %w", err)
	}
	ids := make([]uint32, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	i18n, err := s.roleI18n(ctx, ids, lang)
	if err != nil {
		return nil, err
	}
	out := make([]RoleCard, 0, len(rows))
	for _, r := range rows {
		path, err := s.buildRolePath(ctx, r.ID, r.En)
		if err != nil {
			return nil, err
		}
		out = append(out, cardFromRoleRow(r, i18n[r.ID], path, false))
	}
	return out, nil
}

// vodCard returns the role's owning film card, or nil when the film is
// invisible or its type is hidden from guests (v11 VodPublicService::cardForRole).
func (s *Service) vodCard(ctx context.Context, vodID uint32, lang string, guestHidden []int32) (*RoleVod, error) {
	if vodID == 0 {
		return nil, nil
	}
	q := s.db.WithContext(ctx).Table("vod").
		Select("id", "type_id", "name", "en", "status", "pic", "pic_thumb", "recycled_at").
		Where("id = ? AND status = ? AND recycled_at IS NULL", vodID, 1)
	if len(guestHidden) > 0 {
		q = q.Where("type_id NOT IN ?", guestHidden)
	}
	var row vodRow
	err := q.First(&row).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("rolepage: vod card: %w", err)
	}

	name := row.Name
	if lang != s.cfg.defaultLang() {
		var tr vodI18nRow
		if err := s.db.WithContext(ctx).Table("vod_i18n").
			Select("vod_id", "lang", "name").
			Where("vod_id = ? AND lang = ?", vodID, lang).
			First(&tr).Error; err == nil {
			name = overlay(tr.Name, name)
		}
	}
	typeName := ""
	var t typeRow
	if err := s.db.WithContext(ctx).Table("type").
		Select("id", "name").Where("id = ?", row.TypeID).First(&t).Error; err == nil {
		typeName = t.Name
	}

	path, err := s.buildVodPath(ctx, row.ID, row.En)
	if err != nil {
		return nil, err
	}
	return &RoleVod{
		ID:       int64(row.ID),
		TypeID:   int64(row.TypeID),
		TypeName: typeName,
		Name:     name,
		Pic:      row.Pic,
		PicThumb: row.PicThumb,
		URL:      path,
	}, nil
}

// buildRolePath renders the url_rule role detail path (unprefixed).
func (s *Service) buildRolePath(ctx context.Context, id uint32, rawEn string) (string, error) {
	alias, err := s.urls.ResolveAlias(urlrule.KindRole, int64(id), rawEn)
	if err != nil {
		return "", err
	}
	return s.urls.Build(ctx, urlrule.KindRole, urlrule.Params{"id": int64(id), "en": alias})
}

// buildVodPath renders the url_rule vod detail path (unprefixed).
func (s *Service) buildVodPath(ctx context.Context, id uint32, rawEn string) (string, error) {
	alias, err := s.urls.ResolveAlias(urlrule.KindVod, int64(id), rawEn)
	if err != nil {
		return "", err
	}
	return s.urls.Build(ctx, urlrule.KindVod, urlrule.Params{"id": int64(id), "en": alias})
}
