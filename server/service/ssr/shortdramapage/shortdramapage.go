// Package shortdramapage implements the SHORTDRAMA01 short-drama feed read
// service: the real GORM-backed short-drama vod list for the kanju/lulu
// short-drama first screen. It reads the `vod` table.
//
// NOTE: v11 has no ShortDrama web controller — the short-drama feed is a kanju/
// lulu theme plugin (ShortDramaFeedService / LuluShortDramaFeedService) with a
// pool plan, cursor pagination and comment counts. This slice provides the base
// vod list (updated_at DESC); the pool plan / cursor / comment counts are theme
// plugin (D07) concerns for W07 to wire.
package shortdramapage

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

const (
	CodeNotFound         = "not_found"
	CodeValidationFailed = "validation_failed"
)

var (
	ErrNotFound         = errors.New("shortdramapage: not_found")
	ErrValidationFailed = errors.New("shortdramapage: validation_failed")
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

type ShortDramaItem struct {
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

type ShortDramaPagination struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

type ShortDramaData struct {
	SiteName   string                `json:"site_name,omitempty"`
	Lang       string                `json:"lang,omitempty"`
	Module     string                `json:"module,omitempty"`
	Items      []ShortDramaItem      `json:"items,omitempty"`
	Pagination ShortDramaPagination  `json:"pagination"`
	Alternates []ShortDramaAlternate `json:"alternates,omitempty"`
}

type ShortDramaAlternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

type Service struct {
	db  *gorm.DB
	cfg Config
}

func New(db *gorm.DB, cfg Config) *Service { return &Service{db: db, cfg: cfg} }

func (s *Service) List(ctx context.Context, lang string, page, perPage int) (ShortDramaData, error) {
	if err := s.requireLang(lang); err != nil {
		return ShortDramaData{}, err
	}
	if page < 1 || perPage < 1 || perPage > 100 {
		return ShortDramaData{}, ErrValidationFailed
	}
	q := s.db.WithContext(ctx).Table("vod").Where("status = ? AND recycled_at IS NULL", 1)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return ShortDramaData{}, err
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
		return ShortDramaData{}, err
	}
	items := make([]ShortDramaItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, ShortDramaItem{ID: int64(r.ID), TypeID: int64(r.TypeID), Name: r.Name, Sub: r.Sub, En: r.En, Pic: r.Pic, PicThumb: r.PicThumb, Remarks: r.Remarks, URL: "/vod/" + itoa(r.ID) + ".html"})
	}
	return ShortDramaData{
		SiteName: s.cfg.SiteName, Lang: lang, Module: "short_drama",
		Items: items, Pagination: ShortDramaPagination{Page: page, PerPage: perPage, Total: total, TotalPages: totalPages(total, perPage)},
		Alternates: []ShortDramaAlternate{{Lang: s.cfg.defaultLang(), Href: "/short_drama"}},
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
