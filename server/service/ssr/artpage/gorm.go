package artpage

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"gorm.io/gorm"
)

// artListColumns is the explicit Select projection for the list query.
var artListColumns = []string{
	"id", "type_id", "type_id_1", "name", "sub", "en", "letter", "author",
	"pic", "pic_thumb", "remarks", "blurb", "score", "hits", "hits_day",
	"hits_week", "hits_month", "title", "created_at", "updated_at", "recycled_at",
	"status",
}

// artDetailColumns is the full projection for the detail query.
var artDetailColumns = []string{
	"id", "type_id", "type_id_1", "name", "sub", "en", "status", "letter", "color",
	"source_name", "author", "pic", "pic_thumb", "pic_slide", "blurb", "remarks",
	"jump_url", "level", "points", "points_detail", "up", "down", "hits",
	"hits_day", "hits_week", "hits_month", "score", "score_num", "pwd", "pwd_url",
	"title", "note", "content", "created_at", "updated_at", "recycled_at",
}

// orderColumns maps the list order key to the art column.
var orderColumns = map[string]string{
	"time": "updated_at", "time_add": "created_at", "id": "id", "hits": "hits",
	"hits_day": "hits_day", "hits_week": "hits_week", "hits_month": "hits_month",
	"score": "score", "up": "up", "down": "down", "level": "level",
}

// queryList runs the filtered article list: visibility + whitelisted filters +
// order + pagination.
func (s *Service) queryList(ctx context.Context, lq listQuery, hiddenTypeIDs []int32) ([]artRow, int64, error) {
	disabled, err := s.disabledTypeIDs(ctx)
	if err != nil {
		return nil, 0, err
	}
	q := s.db.WithContext(ctx).Table("art").
		Where("status = ? AND recycled_at IS NULL", 1)
	q = applyArtFilters(q, lq, mergeTypeIDs(hiddenTypeIDs, disabled))

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("artpage: art count: %w", err)
	}

	q = applyArtOrder(q, lq, s.db)

	var rows []artRow
	err = q.Select(artListColumns).
		Offset((lq.Page - 1) * lq.PerPage).
		Limit(lq.PerPage).
		Find(&rows).Error
	if err != nil {
		return nil, 0, fmt.Errorf("artpage: art list: %w", err)
	}
	return rows, total, nil
}

func applyArtFilters(q *gorm.DB, lq listQuery, hiddenTypeIDs []int32) *gorm.DB {
	if len(hiddenTypeIDs) > 0 {
		q = q.Where("type_id NOT IN ?", hiddenTypeIDs)
	}
	if lq.TypeID != nil {
		q = q.Where("(type_id = ? OR type_id_1 = ?)", *lq.TypeID, *lq.TypeID)
	}
	if lq.Author != nil {
		q = q.Where("author = ?", *lq.Author)
	}
	if lq.WD != nil {
		pattern := "%" + escapeLike(*lq.WD) + "%"
		q = q.Where("(name LIKE ? ESCAPE '!' OR en LIKE ? ESCAPE '!' OR sub LIKE ? ESCAPE '!')", pattern, pattern, pattern)
	}
	if lq.Class != nil {
		q = q.Where(
			"EXISTS (SELECT 1 FROM content_class cc JOIN class c ON c.id = cc.class_id WHERE cc.mid = ? AND cc.rid = art.id AND c.name = ?)",
			MID, *lq.Class,
		)
	}
	if lq.Tag != nil {
		q = q.Where(
			"EXISTS (SELECT 1 FROM content_tag ct JOIN tag t ON t.id = ct.tag_id WHERE ct.mid = ? AND ct.rid = art.id AND t.name = ?)",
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
	if len(lq.Names) > 0 {
		q = q.Where("name IN ?", lq.Names)
	}
	return q
}

func applyArtOrder(q *gorm.DB, lq listQuery, db *gorm.DB) *gorm.DB {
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
	var b strings.Builder
	b.Grow(len(s) + 4)
	for _, r := range s {
		if r == '%' || r == '_' || r == '!' {
			b.WriteByte('!')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// findVisibleArt returns the visible art row (status=1, not recycled) by id,
// or nil when absent/invisible.
func (s *Service) findVisibleArt(ctx context.Context, id uint32) (*artRow, error) {
	disabled, err := s.disabledTypeIDs(ctx)
	if err != nil {
		return nil, err
	}
	q := s.db.WithContext(ctx).
		Table("art").
		Select(artDetailColumns).
		Where("id = ? AND status = ? AND recycled_at IS NULL", id, 1)
	if len(disabled) > 0 {
		q = q.Where("type_id NOT IN ?", disabled)
	}
	var row artRow
	err = q.First(&row).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("artpage: find art: %w", err)
	}
	return &row, nil
}

// artI18n returns the art_i18n rows for ids and lang (empty for the default
// language).
func (s *Service) artI18n(ctx context.Context, ids []uint32, lang string) (map[uint32]artI18nRow, error) {
	out := map[uint32]artI18nRow{}
	if len(ids) == 0 || lang == s.cfg.defaultLang() {
		return out, nil
	}
	var rows []artI18nRow
	err := s.db.WithContext(ctx).Table("art_i18n").
		Where("art_id IN ? AND lang = ?", ids, lang).
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("artpage: art_i18n: %w", err)
	}
	for _, r := range rows {
		out[r.ArtID] = r
	}
	return out, nil
}

// translatedLangs returns the default language plus every language with a
// non-empty art_i18n name for id (v11 translatedLangs).
func (s *Service) translatedLangs(ctx context.Context, id uint32) ([]string, error) {
	langs := []string{s.cfg.defaultLang()}
	var rows []struct {
		Lang string `gorm:"column:lang"`
		Name string `gorm:"column:name"`
	}
	err := s.db.WithContext(ctx).Table("art_i18n").
		Select("lang", "name").
		Where("art_id = ?", id).
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("artpage: translated langs: %w", err)
	}
	for _, r := range rows {
		if r.Lang != s.cfg.defaultLang() && r.Name != "" {
			langs = append(langs, r.Lang)
		}
	}
	return langs, nil
}

// namesFor returns the tag/class names for an art id (v11 namesFor).
func (s *Service) namesFor(ctx context.Context, artID uint32, relationTable, dictTable, dictIDCol string) ([]string, error) {
	var ids []uint32
	err := s.db.WithContext(ctx).Table(relationTable).
		Where("mid = ? AND rid = ?", MID, artID).
		Order("sort ASC").
		Pluck(dictIDCol, &ids).Error
	if err != nil {
		return nil, fmt.Errorf("artpage: %s ids: %w", relationTable, err)
	}
	if len(ids) == 0 {
		return []string{}, nil
	}
	var names []string
	err = s.db.WithContext(ctx).Table(dictTable).
		Where("id IN ?", ids).
		Order("id ASC").
		Pluck("name", &names).Error
	if err != nil {
		return nil, fmt.Errorf("artpage: %s names: %w", dictTable, err)
	}
	out := make([]string, 0, len(names))
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	return out, nil
}

// prevNext returns the same-category previous/next article (v11 prevNext).
func (s *Service) prevNext(ctx context.Context, id uint32, typeID uint16, lang string) (ArtPrevNext, error) {
	out := ArtPrevNext{}
	if id < 1 || typeID < 1 {
		return out, nil
	}
	type navRow struct {
		ID   uint32 `gorm:"column:id"`
		Name string `gorm:"column:name"`
	}
	var prev, next *navRow

	var p navRow
	err := s.db.WithContext(ctx).Table("art").
		Select("id", "name").
		Where("status = ? AND recycled_at IS NULL AND type_id = ? AND id < ?", 1, typeID, id).
		Order("id DESC").First(&p).Error
	if err == nil {
		prev = &p
	} else if err != gorm.ErrRecordNotFound {
		return out, fmt.Errorf("artpage: prev: %w", err)
	}

	var n navRow
	err = s.db.WithContext(ctx).Table("art").
		Select("id", "name").
		Where("status = ? AND recycled_at IS NULL AND type_id = ? AND id > ?", 1, typeID, id).
		Order("id ASC").First(&n).Error
	if err == nil {
		next = &n
	} else if err != gorm.ErrRecordNotFound {
		return out, fmt.Errorf("artpage: next: %w", err)
	}

	ids := make([]uint32, 0, 2)
	if prev != nil {
		ids = append(ids, prev.ID)
	}
	if next != nil {
		ids = append(ids, next.ID)
	}
	i18n, err := s.artI18n(ctx, ids, lang)
	if err != nil {
		return out, err
	}

	if prev != nil {
		out.Prev = &ArtNav{ID: int64(prev.ID), Name: overlay(i18n[prev.ID].Name, prev.Name)}
	}
	if next != nil {
		out.Next = &ArtNav{ID: int64(next.ID), Name: overlay(i18n[next.ID].Name, next.Name)}
	}
	return out, nil
}

// resolveTypeRef resolves the art's category reference (v11 resolveTypeRef).
func (s *Service) resolveTypeRef(ctx context.Context, typeID uint16, lang string) (TypeRef, error) {
	var t typeRow
	err := s.db.WithContext(ctx).Table("type").
		Select("id", "pid", "mid", "en", "name", "status", "sort").
		Where("id = ?", typeID).
		First(&t).Error
	if err == gorm.ErrRecordNotFound {
		return TypeRef{ID: int64(typeID)}, nil
	}
	if err != nil {
		return TypeRef{}, fmt.Errorf("artpage: resolve type: %w", err)
	}
	tr := typeI18nRow{}
	if lang != s.cfg.defaultLang() {
		_ = s.db.WithContext(ctx).Table("type_i18n").
			Select("type_id", "lang", "name").
			Where("type_id = ? AND lang = ?", typeID, lang).
			First(&tr).Error
	}
	return typeRefFromRow(t, tr), nil
}

// channelTypes returns the enabled art categories (mid=2): top-level types and
// their children, ordered by sort, for the channel-home category chips. The
// full popedom-filtered public tree is a D03 concern; here the list permission
// is applied by the caller via the AccessPolicy.
func (s *Service) channelTypes(ctx context.Context) ([]typeRow, error) {
	var rows []typeRow
	err := s.db.WithContext(ctx).Table("type").
		Select("id", "pid", "mid", "en", "name", "status", "sort").
		Where("mid = ? AND status = ?", MID, 1).
		Order("sort ASC").Order("id ASC").
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("artpage: channel types: %w", err)
	}
	return rows, nil
}

// disabledTypeIDs returns the ascending taxonomy type ids whose content must
// not appear on the front end (v11 TypeVisibilityService::disabledTypeIds,
// issue #1700): every type with status != 1 plus every type whose immediate
// parent has status != 1 (single-level propagation).
func (s *Service) disabledTypeIDs(ctx context.Context) ([]int32, error) {
	var rows []struct {
		ID     int32 `gorm:"column:id"`
		Parent int32 `gorm:"column:pid"`
		Status int8  `gorm:"column:status"`
	}
	if err := s.db.WithContext(ctx).Table("type").Select("id", "pid", "status").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("artpage: disabled type ids: %w", err)
	}
	directly := map[int32]bool{}
	for _, r := range rows {
		if r.Status != 1 {
			directly[r.ID] = true
		}
	}
	seen := map[int32]bool{}
	for id := range directly {
		seen[id] = true
	}
	for _, r := range rows {
		if directly[r.Parent] {
			seen[r.ID] = true
		}
	}
	out := make([]int32, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

// mergeTypeIDs returns the deduped union of two type-id exclusion sets (v11
// merges the popedom hidden types with the type-visibility disabled set).
func mergeTypeIDs(a, b []int32) []int32 {
	seen := map[int32]bool{}
	for _, id := range a {
		seen[id] = true
	}
	for _, id := range b {
		seen[id] = true
	}
	out := make([]int32, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// buildArtPath renders the url_rule art detail path (v11 UrlRuleService::build
// for kind=art). The path is unprefixed.
func (s *Service) buildArtPath(ctx context.Context, id uint32, rawEn string) (string, error) {
	alias, err := s.urls.ResolveAlias(urlrule.KindArt, int64(id), rawEn)
	if err != nil {
		return "", err
	}
	return s.urls.Build(ctx, urlrule.KindArt, urlrule.Params{"id": int64(id), "en": alias})
}

// buildTypePath renders the url_rule type detail path (v11 url_type({en})).
func (s *Service) buildTypePath(ctx context.Context, en string) (string, error) {
	if s.urls == nil || en == "" {
		return "", nil
	}
	return s.urls.Build(ctx, urlrule.KindType, urlrule.Params{"en": en})
}
