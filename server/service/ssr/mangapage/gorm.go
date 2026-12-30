package mangapage

import (
	"context"
	"fmt"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"gorm.io/gorm"
)

var mangaListColumns = []string{
	"id", "type_id", "type_id_1", "name", "sub", "en", "letter", "author",
	"pic", "pic_thumb", "remarks", "blurb", "score", "hits", "hits_day",
	"hits_week", "hits_month", "created_at", "updated_at", "recycled_at", "status",
}

var mangaDetailColumns = []string{
	"id", "type_id", "type_id_1", "name", "sub", "en", "status", "letter", "color",
	"source_name", "author", "pic", "pic_thumb", "pic_slide", "blurb", "remarks",
	"jump_url", "level", "points", "points_detail", "up", "down", "hits",
	"hits_day", "hits_week", "hits_month", "score", "score_num", "pwd", "pwd_url",
	"content", "serial", "total", "chapter_from", "age_rating", "is_vip",
	"copyright_info", "created_at", "updated_at", "recycled_at",
}

var orderColumns = map[string]string{
	"time": "updated_at", "time_add": "created_at", "id": "id", "hits": "hits",
	"hits_day": "hits_day", "hits_week": "hits_week", "hits_month": "hits_month",
	"score": "score", "up": "up", "down": "down", "level": "level",
}

type listQuery struct {
	Page, PerPage int
	Order, Sort   string
	TypeID        *int32
	WD, Author    *string
	Class, Tag    *string
	IsVip, Age    *int32
	Letters       []string
	Levels        []int
	IDs           []int32
	Names         []string
	Tid           *int32
}

func (s *Service) queryList(ctx context.Context, lq listQuery, hidden []int32) ([]mangaRow, int64, error) {
	q := visibility.From(ctx).ExcludeDisabled(s.db.WithContext(ctx).Table("manga"), "type_id").Where("status = ? AND recycled_at IS NULL", 1)
	if len(hidden) > 0 {
		q = q.Where("type_id NOT IN ?", hidden)
	}
	if lq.TypeID != nil {
		q = q.Where("(type_id = ? OR type_id_1 = ?)", *lq.TypeID, *lq.TypeID)
	}
	if lq.Author != nil {
		q = q.Where("author = ?", *lq.Author)
	}
	if lq.IsVip != nil {
		q = q.Where("is_vip = ?", *lq.IsVip)
	}
	if lq.Age != nil {
		q = q.Where("age_rating = ?", *lq.Age)
	}
	if lq.WD != nil {
		p := "%" + escapeLike(*lq.WD) + "%"
		q = q.Where("(name LIKE ? ESCAPE '\\' OR en LIKE ? ESCAPE '\\' OR sub LIKE ? ESCAPE '\\')", p, p, p)
	}
	if lq.Class != nil {
		q = q.Where("EXISTS (SELECT 1 FROM content_class cc JOIN class c ON c.id = cc.class_id WHERE cc.mid = ? AND cc.rid = manga.id AND c.name = ?)", MID, *lq.Class)
	}
	if lq.Tag != nil {
		q = q.Where("EXISTS (SELECT 1 FROM content_tag ct JOIN tag t ON t.id = ct.tag_id WHERE ct.mid = ? AND ct.rid = manga.id AND t.name = ?)", MID, *lq.Tag)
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

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("mangapage: count: %w", err)
	}
	q = applyOrder(q, lq, s.db)

	var rows []mangaRow
	err := q.Select(mangaListColumns).Offset((lq.Page - 1) * lq.PerPage).Limit(lq.PerPage).Find(&rows).Error
	if err != nil {
		return nil, 0, fmt.Errorf("mangapage: list: %w", err)
	}
	return rows, total, nil
}

func applyOrder(q *gorm.DB, lq listQuery, db *gorm.DB) *gorm.DB {
	if lq.Order == "rnd" {
		if db.Dialector.Name() == "sqlite" {
			return q.Order("RANDOM()")
		}
		return q.Order("RAND()")
	}
	col := orderColumns[lq.Order]
	if col == "" {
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

func (s *Service) findVisibleManga(ctx context.Context, id uint32) (*mangaRow, error) {
	var row mangaRow
	err := visibility.From(ctx).ExcludeDisabled(s.db.WithContext(ctx).Table("manga"), "type_id").Select(mangaDetailColumns).
		Where("id = ? AND status = ? AND recycled_at IS NULL", id, 1).First(&row).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("mangapage: find manga: %w", err)
	}
	return &row, nil
}

func (s *Service) mangaI18n(ctx context.Context, ids []uint32, lang string) (map[uint32]mangaI18nRow, error) {
	out := map[uint32]mangaI18nRow{}
	if len(ids) == 0 || lang == s.cfg.defaultLang() {
		return out, nil
	}
	var rows []mangaI18nRow
	err := s.db.WithContext(ctx).Table("manga_i18n").Where("manga_id IN ? AND lang = ?", ids, lang).Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("mangapage: manga_i18n: %w", err)
	}
	for _, r := range rows {
		out[r.MangaID] = r
	}
	return out, nil
}

func (s *Service) translatedLangs(ctx context.Context, id uint32) ([]string, error) {
	langs := []string{s.cfg.defaultLang()}
	var rows []struct {
		Lang string `gorm:"column:lang"`
		Name string `gorm:"column:name"`
	}
	err := s.db.WithContext(ctx).Table("manga_i18n").Select("lang", "name").Where("manga_id = ?", id).Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("mangapage: translated langs: %w", err)
	}
	for _, r := range rows {
		if r.Lang != s.cfg.defaultLang() && r.Name != "" {
			langs = append(langs, r.Lang)
		}
	}
	return langs, nil
}

func (s *Service) chapterRows(ctx context.Context, mangaID uint32) ([]mangaChapterRow, error) {
	var rows []mangaChapterRow
	err := s.db.WithContext(ctx).Table("manga_chapter").
		Select("sid", "nid", "name", "url", "pages").
		Where("manga_id = ?", mangaID).
		Order("sid ASC").Order("nid ASC").
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("mangapage: manga_chapter: %w", err)
	}
	return rows, nil
}

func (s *Service) namesFor(ctx context.Context, mangaID uint32, relTable, dictTable, dictCol string) ([]string, error) {
	var ids []uint32
	err := s.db.WithContext(ctx).Table(relTable).Where("mid = ? AND rid = ?", MID, mangaID).Order("sort ASC").Pluck(dictCol, &ids).Error
	if err != nil {
		return nil, fmt.Errorf("mangapage: %s ids: %w", relTable, err)
	}
	if len(ids) == 0 {
		return []string{}, nil
	}
	var names []string
	err = s.db.WithContext(ctx).Table(dictTable).Where("id IN ?", ids).Order("id ASC").Pluck("name", &names).Error
	if err != nil {
		return nil, fmt.Errorf("mangapage: %s names: %w", dictTable, err)
	}
	out := make([]string, 0, len(names))
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	return out, nil
}

func (s *Service) prevNext(ctx context.Context, id uint32, typeID uint16, lang string) (MangaPrevNext, error) {
	out := MangaPrevNext{}
	if id < 1 || typeID < 1 {
		return out, nil
	}
	type nav struct {
		ID   uint32 `gorm:"column:id"`
		Name string `gorm:"column:name"`
	}
	var p nav
	if err := visibility.From(ctx).ExcludeDisabled(s.db.WithContext(ctx).Table("manga"), "type_id").Select("id", "name").
		Where("status = ? AND recycled_at IS NULL AND type_id = ? AND id < ?", 1, typeID, id).
		Order("id DESC").First(&p).Error; err == nil {
		out.Prev = &MangaNav{ID: int64(p.ID), Name: p.Name}
	}
	var n nav
	if err := visibility.From(ctx).ExcludeDisabled(s.db.WithContext(ctx).Table("manga"), "type_id").Select("id", "name").
		Where("status = ? AND recycled_at IS NULL AND type_id = ? AND id > ?", 1, typeID, id).
		Order("id ASC").First(&n).Error; err == nil {
		out.Next = &MangaNav{ID: int64(n.ID), Name: n.Name}
	}
	return out, nil
}

func (s *Service) resolveTypeRef(ctx context.Context, typeID uint16, lang string) (MangaTypeRef, error) {
	var t typeRow
	err := s.db.WithContext(ctx).Table("type").Select("id", "en", "name").Where("id = ?", typeID).First(&t).Error
	if err == gorm.ErrRecordNotFound {
		return MangaTypeRef{ID: int64(typeID)}, nil
	}
	if err != nil {
		return MangaTypeRef{}, fmt.Errorf("mangapage: type: %w", err)
	}
	tr := typeI18nRow{}
	if lang != s.cfg.defaultLang() {
		_ = s.db.WithContext(ctx).Table("type_i18n").Select("type_id", "lang", "name").Where("type_id = ? AND lang = ?", typeID, lang).First(&tr).Error
	}
	return MangaTypeRef{ID: int64(t.ID), En: t.En, Name: overlay(tr.Name, t.Name), NameFallback: tr.Name == "" && tr.TypeID != 0}, nil
}

func (s *Service) buildMangaPath(ctx context.Context, id uint32, rawEn string) (string, error) {
	alias, err := s.urls.ResolveAlias(urlrule.KindManga, int64(id), rawEn)
	if err != nil {
		return "", err
	}
	return s.urls.Build(ctx, urlrule.KindManga, urlrule.Params{"id": int64(id), "en": alias})
}
