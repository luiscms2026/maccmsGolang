// Package seriespage implements the SERIES01 series/ongoing-drama channel read
// service: the real GORM-backed list of series vods (those with a non-empty
// non-"0" `serial` column — v11's 连载/系列 marker) ordered by update time.
//
// NOTE: v11 has no dedicated Series web controller; "series" maps to the vod
// `serial` column (e.g. "更新至12集" / short-drama grouping) surfaced by the
// kanju short-drama / series listing. If W07 has a different v11 source, this
// slice is the seam to adjust.
package seriespage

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
	ErrNotFound         = errors.New("seriespage: not_found")
	ErrValidationFailed = errors.New("seriespage: validation_failed")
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

type SeriesItem struct {
	ID       int64  `json:"id"`
	TypeID   int64  `json:"type_id,omitempty"`
	Name     string `json:"name"`
	Sub      string `json:"sub,omitempty"`
	En       string `json:"en,omitempty"`
	Pic      string `json:"pic,omitempty"`
	PicThumb string `json:"pic_thumb,omitempty"`
	Serial   string `json:"serial,omitempty"`
	URL      string `json:"url,omitempty"`
}

type SeriesPagination struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

type SeriesData struct {
	SiteName   string            `json:"site_name,omitempty"`
	Lang       string            `json:"lang,omitempty"`
	Module     string            `json:"module,omitempty"`
	Items      []SeriesItem      `json:"items,omitempty"`
	Pagination SeriesPagination  `json:"pagination"`
	Alternates []SeriesAlternate `json:"alternates,omitempty"`
}

type SeriesAlternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

type Service struct {
	db  *gorm.DB
	cfg Config
}

func New(db *gorm.DB, cfg Config) *Service { return &Service{db: db, cfg: cfg} }

func (s *Service) List(ctx context.Context, lang string, page, perPage int) (SeriesData, error) {
	if err := s.requireLang(lang); err != nil {
		return SeriesData{}, err
	}
	if page < 1 || perPage < 1 || perPage > 100 {
		return SeriesData{}, ErrValidationFailed
	}
	q := s.db.WithContext(ctx).Table("vod").
		Where("status = ? AND recycled_at IS NULL AND serial != ? AND serial != ''", 1, "0")
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return SeriesData{}, err
	}
	var rows []struct {
		ID       uint32 `gorm:"column:id"`
		TypeID   uint16 `gorm:"column:type_id"`
		Name     string `gorm:"column:name"`
		Sub      string `gorm:"column:sub"`
		En       string `gorm:"column:en"`
		Pic      string `gorm:"column:pic"`
		PicThumb string `gorm:"column:pic_thumb"`
		Serial   string `gorm:"column:serial"`
	}
	if err := q.Select("id", "type_id", "name", "sub", "en", "pic", "pic_thumb", "serial").
		Order("updated_at DESC").Order("id DESC").
		Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return SeriesData{}, err
	}
	items := make([]SeriesItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, SeriesItem{ID: int64(r.ID), TypeID: int64(r.TypeID), Name: r.Name, Sub: r.Sub, En: r.En, Pic: r.Pic, PicThumb: r.PicThumb, Serial: r.Serial, URL: "/vod/" + itoa(r.ID) + ".html"})
	}
	return SeriesData{
		SiteName: s.cfg.SiteName, Lang: lang, Module: "series",
		Items: items, Pagination: SeriesPagination{Page: page, PerPage: perPage, Total: total, TotalPages: totalPages(total, perPage)},
		Alternates: []SeriesAlternate{{Lang: s.cfg.defaultLang(), Href: "/series"}},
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
