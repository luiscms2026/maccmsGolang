// Package typepage implements the TYPE01 category-page read service: the real
// GORM-backed category page (/type/:en) — the category row by en, its children
// (flattened), its parent reference and the filtered vod list. It mirrors v11
// TypeService::webPage + buildWebPage + contentList.
package typepage

import (
	"context"
	"errors"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
	"gorm.io/gorm"
)

const (
	CodeNotFound         = "not_found"
	CodeValidationFailed = "validation_failed"
)

var (
	ErrNotFound         = errors.New("typepage: not_found")
	ErrValidationFailed = errors.New("typepage: validation_failed")
)

func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	default:
		return ""
	}
}

type Config struct {
	SiteName    string
	DefaultLang string
}

func (c Config) defaultLang() string {
	if c.DefaultLang == "" {
		return "zh-Hans"
	}
	return c.DefaultLang
}

type TypeRef struct {
	ID           int64  `json:"id"`
	En           string `json:"en,omitempty"`
	Name         string `json:"name"`
	NameFallback bool   `json:"name_fallback,omitempty"`
}

type TypeNode struct {
	TypeRef
	Children []TypeRef `json:"children,omitempty"`
}

type TypeItem struct {
	ID       int64  `json:"id"`
	TypeID   int64  `json:"type_id,omitempty"`
	Name     string `json:"name"`
	Sub      string `json:"sub,omitempty"`
	En       string `json:"en,omitempty"`
	Pic      string `json:"pic,omitempty"`
	PicThumb string `json:"pic_thumb,omitempty"`
	Remarks  string `json:"remarks,omitempty"`
	URL      string `json:"url,omitempty"`
}

type TypePagination struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

type TypeData struct {
	SiteName   string          `json:"site_name,omitempty"`
	Lang       string          `json:"lang,omitempty"`
	Type       *TypeNode       `json:"type,omitempty"`
	Parent     *TypeRef        `json:"parent,omitempty"`
	Items      []TypeItem      `json:"items,omitempty"`
	Pagination TypePagination  `json:"pagination"`
	Alternates []TypeAlternate `json:"alternates,omitempty"`
}

type TypeAlternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

type Service struct {
	db  *gorm.DB
	cfg Config
}

func New(db *gorm.DB, cfg Config) *Service { return &Service{db: db, cfg: cfg} }

func (s *Service) Page(ctx context.Context, en, lang string, page, perPage int) (TypeData, error) {
	if err := s.requireLang(lang); err != nil {
		return TypeData{}, err
	}
	en = strings.ToLower(strings.TrimSpace(en))
	if en == "" {
		return TypeData{}, ErrNotFound
	}
	if page < 1 || perPage < 1 || perPage > 100 {
		return TypeData{}, ErrValidationFailed
	}

	var t struct {
		ID   uint16 `gorm:"column:id"`
		Pid  uint16 `gorm:"column:pid"`
		Mid  int8   `gorm:"column:mid"`
		En   string `gorm:"column:en"`
		Name string `gorm:"column:name"`
	}
	if err := visibility.Exclude(s.db.WithContext(ctx).Table("type"), "id", visibility.From(ctx).PublicIDs()).Select("id", "pid", "mid", "en", "name").Where("status = ? AND LOWER(en) = ?", 1, en).First(&t).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return TypeData{}, ErrNotFound
		}
		return TypeData{}, err
	}
	// disabled parent -> 404.
	if t.Pid != 0 {
		var parent struct {
			Status uint8 `gorm:"column:status"`
		}
		if err := visibility.Exclude(s.db.WithContext(ctx).Table("type"), "id", visibility.From(ctx).PublicIDs()).Select("status").Where("id = ?", t.Pid).First(&parent).Error; err == nil && parent.Status != 1 {
			return TypeData{}, ErrNotFound
		}
	}

	typeRef := TypeRef{ID: int64(t.ID), En: t.En, Name: t.Name}
	typeNode := &TypeNode{TypeRef: typeRef}

	var parentRef *TypeRef
	if t.Pid != 0 {
		var p struct {
			ID   uint16 `gorm:"column:id"`
			En   string `gorm:"column:en"`
			Name string `gorm:"column:name"`
		}
		if err := visibility.Exclude(s.db.WithContext(ctx).Table("type"), "id", visibility.From(ctx).PublicIDs()).Select("id", "en", "name").Where("id = ?", t.Pid).First(&p).Error; err == nil {
			parentRef = &TypeRef{ID: int64(p.ID), En: p.En, Name: p.Name}
		}
	}

	// children (same mid, pid = type id, status=1).
	var kids []struct {
		ID   uint16 `gorm:"column:id"`
		En   string `gorm:"column:en"`
		Name string `gorm:"column:name"`
	}
	if err := visibility.Exclude(s.db.WithContext(ctx).Table("type"), "id", visibility.From(ctx).PublicIDs()).Select("id", "en", "name").Where("mid = ? AND pid = ? AND status = ?", t.Mid, t.ID, 1).Order("sort ASC").Order("id ASC").Find(&kids).Error; err != nil {
		return TypeData{}, err
	}
	for _, k := range kids {
		typeNode.Children = append(typeNode.Children, TypeRef{ID: int64(k.ID), En: k.En, Name: k.Name})
	}

	// content list (vod in this type or type_id_1).
	q := visibility.Exclude(s.db.WithContext(ctx).Table("vod"), "type_id", visibility.From(ctx).PublicIDs()).
		Where("status = ? AND recycled_at IS NULL AND (type_id = ? OR type_id_1 = ?)", 1, t.ID, t.ID)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return TypeData{}, err
	}
	var rows []struct {
		ID       uint32 `gorm:"column:id"`
		TypeID   uint16 `gorm:"column:type_id"`
		Name     string `gorm:"column:name"`
		Sub      string `gorm:"column:sub"`
		En       string `gorm:"column:en"`
		Pic      string `gorm:"column:pic"`
		PicThumb string `gorm:"column:pic_thumb"`
		Remarks  string `gorm:"column:remarks"`
	}
	if err := q.Select("id", "type_id", "name", "sub", "en", "pic", "pic_thumb", "remarks").
		Order("updated_at DESC").Order("id DESC").
		Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return TypeData{}, err
	}
	items := make([]TypeItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, TypeItem{ID: int64(r.ID), TypeID: int64(r.TypeID), Name: r.Name, Sub: r.Sub, En: r.En, Pic: r.Pic, PicThumb: r.PicThumb, Remarks: r.Remarks, URL: "/vod/" + itoa(r.ID) + ".html"})
	}

	return TypeData{
		SiteName: s.cfg.SiteName, Lang: lang, Type: typeNode, Parent: parentRef,
		Items: items, Pagination: TypePagination{Page: page, PerPage: perPage, Total: total, TotalPages: totalPages(total, perPage)},
		Alternates: []TypeAlternate{{Lang: s.cfg.defaultLang(), Href: "/type/" + en + ".html"}},
	}, nil
}

func (s *Service) requireLang(lang string) error {
	if lang == "" {
		lang = s.cfg.defaultLang()
	}
	return nil
}

func itoa(n uint32) string {
	if n == 0 {
		return "0"
	}
	var b [10]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func totalPages(total int64, p int) int {
	if p <= 0 {
		return 0
	}
	return int((total + int64(p) - 1) / int64(p))
}
