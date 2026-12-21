package actorpage

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"gorm.io/gorm"
)

// actorColumns is the actor main-table projection column list (the full set the
// list/detail projections read). It is an explicit Select projection, never a
// SELECT * — only the columns the resolve.ActorData projection needs.
var actorColumns = []string{
	"id", "type_id", "type_id_1", "name", "en", "alias", "status", "letter",
	"sex", "color", "pic", "blurb", "remarks", "area", "height", "weight",
	"birthday", "birth_area", "blood", "starsign", "school", "works", "level",
	"hits", "hits_day", "hits_week", "hits_month", "score", "score_num", "up",
	"down", "jump_url", "content", "created_at", "updated_at", "recycled_at",
}

// orderColumns maps the v11 list order key to the actor column (ContentListOrder::COLUMNS,
// actor subset; duration/episodes fall back to updated_at via orderColumn's
// default).
var orderColumns = map[string]string{
	"time":       "updated_at",
	"time_add":   "created_at",
	"id":         "id",
	"hits":       "hits",
	"hits_day":   "hits_day",
	"hits_week":  "hits_week",
	"hits_month": "hits_month",
	"score":      "score",
	"up":         "up",
	"down":       "down",
	"level":      "level",
}

// queryActors runs the list query: visibility + whitelisted filters + order +
// pagination, returning the page rows and the total count (over the filtered
// set).
func (s *Service) queryActors(ctx context.Context, lq listQuery, lang string) ([]actorRow, int64, error) {
	q := s.db.WithContext(ctx).Table("actor").
		Where("status = ? AND recycled_at IS NULL", 1)
	q = applyActorFilters(q, lq)

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("actorpage: actor count: %w", err)
	}

	q = applyActorOrder(q, lq, s.db)

	var rows []actorRow
	err := q.Select(actorColumns).
		Offset((lq.Page - 1) * lq.PerPage).
		Limit(lq.PerPage).
		Find(&rows).Error
	if err != nil {
		return nil, 0, fmt.Errorf("actorpage: actor list: %w", err)
	}
	return rows, total, nil
}

// applyActorFilters applies the whitelisted list filters (v11 buildList +
// ContentListFilters::apply), excluding the keyword which the Meili gateway
// would recall (the plain MySQL LIKE fallback is reproduced; the Meili recall
// and the 繁简变体 expansion are deferred to the D04 search wiring).
func applyActorFilters(q *gorm.DB, lq listQuery) *gorm.DB {
	if lq.TypeID != nil {
		q = q.Where("(type_id = ? OR type_id_1 = ?)", *lq.TypeID, *lq.TypeID)
	}
	if lq.WD != nil {
		pattern := "%" + escapeLike(*lq.WD) + "%"
		q = q.Where("(name LIKE ? ESCAPE '!' OR en LIKE ? ESCAPE '!')", pattern, pattern)
	}
	if lq.Sex != nil {
		q = q.Where("sex = ?", *lq.Sex)
	}
	if lq.Class != nil {
		q = q.Where(
			"EXISTS (SELECT 1 FROM content_class cc JOIN class c ON c.id = cc.class_id WHERE cc.mid = ? AND cc.rid = actor.id AND c.name = ?)",
			MID, *lq.Class,
		)
	}
	if lq.Tag != nil {
		q = q.Where(
			"EXISTS (SELECT 1 FROM content_tag ct JOIN tag t ON t.id = ct.tag_id WHERE ct.mid = ? AND ct.rid = actor.id AND t.name = ?)",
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
	if len(lq.Bloods) > 0 {
		q = q.Where("blood IN ?", lq.Bloods)
	}
	if len(lq.Starsigns) > 0 {
		q = q.Where("starsign IN ?", lq.Starsigns)
	}
	return q
}

// applyActorOrder applies the list order + id tie-break (v11
// ContentListOrder::apply). rnd orders by the DB's random function; the
// ContentListRandom window narrowing is a deferred performance optimisation
// (the count and order are over the full filtered set).
func applyActorOrder(q *gorm.DB, lq listQuery, db *gorm.DB) *gorm.DB {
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

// escapeLike escapes the SQL LIKE metacharacters so a keyword match treats
// `%`/`_`/`!` literally (v11 mac_like_arr / the plain substring form the vod
// public service uses). The explicit ESCAPE '!' clause is portable across
// MySQL 8.4 and SQLite — MySQL treats `\` as an escape inside string
// literals, so `ESCAPE '\'` is a 1064 syntax error (same convention as
// api/v1/jobs/annex and service/search/rebuild).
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

// actorI18n returns the actor_i18n rows for ids and lang. A default-language
// request returns an empty map (v11 skips the i18n query entirely).
func (s *Service) actorI18n(ctx context.Context, ids []uint32, lang string) (map[uint32]actorI18nRow, error) {
	out := map[uint32]actorI18nRow{}
	if len(ids) == 0 || lang == s.cfg.defaultLang() {
		return out, nil
	}
	var rows []actorI18nRow
	err := s.db.WithContext(ctx).Table("actor_i18n").
		Where("actor_id IN ? AND lang = ?", ids, lang).
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("actorpage: actor_i18n: %w", err)
	}
	for _, r := range rows {
		out[r.ActorID] = r
	}
	return out, nil
}

// roleI18n returns the role_i18n rows for ids and lang (empty map for the
// default language).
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
		return nil, fmt.Errorf("actorpage: role_i18n: %w", err)
	}
	for _, r := range rows {
		out[r.RoleID] = r
	}
	return out, nil
}

// vodI18n returns the vod_i18n rows for ids and lang (empty map for the
// default language).
func (s *Service) vodI18n(ctx context.Context, ids []uint32, lang string) (map[uint32]vodI18nRow, error) {
	out := map[uint32]vodI18nRow{}
	if len(ids) == 0 || lang == s.cfg.defaultLang() {
		return out, nil
	}
	var rows []vodI18nRow
	err := s.db.WithContext(ctx).Table("vod_i18n").
		Where("vod_id IN ? AND lang = ?", ids, lang).
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("actorpage: vod_i18n: %w", err)
	}
	for _, r := range rows {
		out[r.VodID] = r
	}
	return out, nil
}

// translatedLangs returns the default language plus every language with a
// non-empty actor_i18n name for id (v11 ActorPublicService::translatedLangs).
func (s *Service) translatedLangs(ctx context.Context, id uint32) ([]string, error) {
	langs := []string{s.cfg.defaultLang()}
	var rows []struct {
		Lang string `gorm:"column:lang"`
		Name string `gorm:"column:name"`
	}
	err := s.db.WithContext(ctx).Table("actor_i18n").
		Select("lang", "name").
		Where("actor_id = ?", id).
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("actorpage: translated langs: %w", err)
	}
	for _, r := range rows {
		if r.Lang != s.cfg.defaultLang() && r.Name != "" {
			langs = append(langs, r.Lang)
		}
	}
	return langs, nil
}

// classNames returns the actor's extension-class names in display order (v11
// ContentTaxonomyReader::classNames for mid=8: content_class.sort ASC).
func (s *Service) classNames(ctx context.Context, id uint32) ([]string, error) {
	var rows []classRow
	err := s.db.WithContext(ctx).Table("content_class cc").
		Select("c.name").
		Joins("JOIN class c ON c.id = cc.class_id").
		Where("cc.mid = ? AND cc.rid = ?", MID, id).
		Order("cc.sort ASC").
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("actorpage: class names: %w", err)
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Name)
	}
	return out, nil
}

// tagNames returns the actor's tag names in display order (v11
// ContentTaxonomyReader::tagNames for mid=8: content_tag.sort ASC).
func (s *Service) tagNames(ctx context.Context, id uint32) ([]string, error) {
	var rows []tagRow
	err := s.db.WithContext(ctx).Table("content_tag ct").
		Select("t.name").
		Joins("JOIN tag t ON t.id = ct.tag_id").
		Where("ct.mid = ? AND ct.rid = ?", MID, id).
		Order("ct.sort ASC").
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("actorpage: tag names: %w", err)
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Name)
	}
	return out, nil
}

// disabledTypeIDs returns the ascending taxonomy type ids whose content must
// not appear on the front end, mirroring v11 TypeVisibilityService::
// disabledTypeIds (issue #1700): every type with status != 1 plus every type
// whose immediate parent has status != 1 (single-level propagation, as-is).
func (s *Service) disabledTypeIDs(ctx context.Context) ([]int32, error) {
	var rows []struct {
		ID     int32 `gorm:"column:id"`
		Parent int32 `gorm:"column:pid"`
		Status int8  `gorm:"column:status"`
	}
	if err := s.db.WithContext(ctx).Table("type").Select("id", "pid", "status").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("actorpage: disabled type ids: %w", err)
	}
	directly := make(map[int32]bool)
	for _, r := range rows {
		if r.Status != 1 {
			directly[r.ID] = true
		}
	}
	seen := make(map[int32]bool, len(directly))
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

// excludeDisabledTypes appends the disabled-type ids to the exclusion set and
// returns the deduped, sorted list (v11 merges popedom hidden types with the
// type-visibility disabled set before a WHERE type_id NOT IN).
func excludeDisabledTypes(hidden, disabled []int32) []int32 {
	seen := make(map[int32]bool, len(hidden)+len(disabled))
	for _, id := range hidden {
		seen[id] = true
	}
	for _, id := range disabled {
		seen[id] = true
	}
	out := make([]int32, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// buildContentPath renders the url_rule content path for a detail kind + id +
// raw en alias (v11 UrlRuleService::build + resolveAlias). The path is
// unprefixed (no language segment); the SSR renderer prefixes the language
// where needed.
func (s *Service) buildContentPath(ctx context.Context, kind urlrule.Kind, id uint32, rawEn string) (string, error) {
	alias, err := s.urls.ResolveAlias(kind, int64(id), rawEn)
	if err != nil {
		return "", err
	}
	return s.urls.Build(ctx, kind, urlrule.Params{"id": int64(id), "en": alias})
}

// actorContentPath renders the actor detail content path.
func (s *Service) actorContentPath(ctx context.Context, row actorRow) (string, error) {
	return s.buildContentPath(ctx, urlrule.KindActor, row.ID, row.En)
}

// playContentPath renders the v11 url_play(id,1,1) path (url_rule.play) used by
// the kanju/lulu actor-list card target. sid/nid are fixed to 1 (the factory
// play shape /play/{id}/{sid}/{nid}.html).
func (s *Service) playContentPath(ctx context.Context, id uint32) (string, error) {
	return s.urls.Build(ctx, urlrule.KindPlay, urlrule.Params{"id": int64(id), "sid": int64(1), "nid": int64(1)})
}

// vodContentPath renders the vod detail content path.
func (s *Service) vodContentPath(ctx context.Context, row vodRow) (string, error) {
	return s.buildContentPath(ctx, urlrule.KindVod, row.ID, row.En)
}

// roleContentPath renders the role detail content path.
func (s *Service) roleContentPath(ctx context.Context, row roleRow) (string, error) {
	return s.buildContentPath(ctx, urlrule.KindRole, row.ID, row.En)
}

// relatedVods returns the actor's related works (v11
// VodPublicService::listForActor): visible vods (status=1, not recycled) with a
// role=1 vod_person whose name contains the actor name, excluding the popedom
// hidden type ids, ordered updated_at desc / id desc, capped at 100.
func (s *Service) relatedVods(ctx context.Context, actorName, lang string, hiddenTypeIDs []int32) ([]resolve.ActorCard, error) {
	if strings.TrimSpace(actorName) == "" {
		return []resolve.ActorCard{}, nil
	}
	pattern := "%" + escapeLike(actorName) + "%"
	q := s.db.WithContext(ctx).Table("vod").
		Where("status = ? AND recycled_at IS NULL", 1).
		Where("EXISTS (SELECT 1 FROM vod_person vp WHERE vp.vod_id = vod.id AND vp.role = 1 AND vp.name LIKE ? ESCAPE '!')", pattern)
	// v11 VodPublicService::list (issue #1700/#1345): exclude the popedom hidden
	// types AND the disabled types (status != 1 + their children).
	disabled, err := s.disabledTypeIDs(ctx)
	if err != nil {
		return nil, err
	}
	if exclude := excludeDisabledTypes(hiddenTypeIDs, disabled); len(exclude) > 0 {
		q = q.Where("type_id NOT IN ?", exclude)
	}
	var rows []vodRow
	err = q.Select("id", "type_id", "type_id_1", "name", "en", "status", "pic",
		"pic_thumb", "remarks", "area", "year", "updated_at", "recycled_at").
		Order("updated_at DESC").Order("id DESC").
		Limit(actorWorksLimit).
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("actorpage: related vods: %w", err)
	}

	ids := make([]uint32, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	i18n, err := s.vodI18n(ctx, ids, lang)
	if err != nil {
		return nil, err
	}

	out := make([]resolve.ActorCard, 0, len(rows))
	for _, r := range rows {
		card, err := s.projectRelatedVod(ctx, r, i18n[r.ID])
		if err != nil {
			return nil, err
		}
		card.URL = s.langPrefix(lang) + card.URL
		out = append(out, card)
	}
	return out, nil
}

// relatedRoles returns the actor's 参演角色 list (v11
// RolePublicService::listForActor): visible roles (status=1, not recycled)
// whose actor_id equals id or actor_name equals the (language-resolved) actor
// name, ordered updated_at desc / id desc, capped at 120. Each role carries its
// vod_name only when the film is visible and not in a hidden type.
func (s *Service) relatedRoles(ctx context.Context, actorID uint32, actorName, lang string, hiddenTypeIDs []int32) ([]resolve.ActorCard, error) {
	q := s.db.WithContext(ctx).Table("role").
		Where("status = ? AND recycled_at IS NULL", 1).
		Where("(actor_id = ? OR actor_name = ?)", actorID, actorName)
	var rows []roleRow
	err := q.Select("id", "vod_id", "actor_id", "actor_name", "name", "en", "status",
		"remarks", "pic", "sort", "updated_at", "recycled_at").
		Order("updated_at DESC").Order("id DESC").
		Limit(actorRoleLimit).
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("actorpage: related roles: %w", err)
	}

	roleIDs := make([]uint32, len(rows))
	vodIDs := make([]uint32, 0, len(rows))
	for i, r := range rows {
		roleIDs[i] = r.ID
		if r.VodID > 0 {
			vodIDs = append(vodIDs, r.VodID)
		}
	}
	roleI18n, err := s.roleI18n(ctx, roleIDs, lang)
	if err != nil {
		return nil, err
	}
	vodNames, err := s.vodNamesFor(ctx, vodIDs, lang, hiddenTypeIDs)
	if err != nil {
		return nil, err
	}

	out := make([]resolve.ActorCard, 0, len(rows))
	for _, r := range rows {
		card, err := s.projectRole(ctx, r, roleI18n[r.ID], vodNames[r.VodID])
		if err != nil {
			return nil, err
		}
		card.URL = s.langPrefix(lang) + card.URL
		out = append(out, card)
	}
	return out, nil
}

// vodNamesFor returns id -> visible film name (i18n-resolved) for the roles'
// vod_name, excluding the popedom hidden type ids (v11
// VodPublicService::visibleNames).
func (s *Service) vodNamesFor(ctx context.Context, vodIDs []uint32, lang string, hiddenTypeIDs []int32) (map[uint32]string, error) {
	out := map[uint32]string{}
	if len(vodIDs) == 0 {
		return out, nil
	}
	q := s.db.WithContext(ctx).Table("vod").
		Where("id IN ? AND status = ? AND recycled_at IS NULL", vodIDs, 1)
	// v11 VodPublicService::visibleNames (issue #1700/#1345): also exclude the
	// disabled types (status != 1 + their children).
	disabled, err := s.disabledTypeIDs(ctx)
	if err != nil {
		return nil, err
	}
	if exclude := excludeDisabledTypes(hiddenTypeIDs, disabled); len(exclude) > 0 {
		q = q.Where("type_id NOT IN ?", exclude)
	}
	var rows []vodRow
	err = q.Select("id", "name", "en").Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("actorpage: role vod names: %w", err)
	}

	ids := make([]uint32, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	i18n, err := s.vodI18n(ctx, ids, lang)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.ID] = pickText(lang == s.cfg.defaultLang(), r.Name, i18nName(i18n[r.ID]))
	}
	return out, nil
}
