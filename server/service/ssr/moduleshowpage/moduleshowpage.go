// Package moduleshowpage implements the MODULESHOW01 module-level filtered
// list pages (/vod/show, /art/show, /manga/show): the real GORM-backed all-site
// list (no type_id) for vod/art/manga. It mirrors v11 ModuleShow controller
// which reuses the per-module public list services.
package moduleshowpage

import (
	"context"
	"errors"
	"strings"

	"gorm.io/gorm"
)

const (
	CodeNotFound         = "not_found"
	CodeValidationFailed = "validation_failed"
)

var (
	ErrNotFound         = errors.New("moduleshowpage: not_found")
	ErrValidationFailed = errors.New("moduleshowpage: validation_failed")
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

type Item struct {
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

type Pagination struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

type ModuleShowData struct {
	SiteName   string     `json:"site_name,omitempty"`
	Lang       string     `json:"lang,omitempty"`
	Module     string     `json:"module,omitempty"`
	Items      []Item     `json:"items,omitempty"`
	Pagination Pagination `json:"pagination"`
}

type Service struct {
	db  *gorm.DB
	cfg Config
}

func New(db *gorm.DB, cfg Config) *Service { return &Service{db: db, cfg: cfg} }

func (s *Service) List(ctx context.Context, lang, module string, page, perPage int) (ModuleShowData, error) {
	if err := s.requireLang(lang); err != nil {
		return ModuleShowData{}, err
	}
	if page < 1 || perPage < 1 || perPage > 100 {
		return ModuleShowData{}, ErrValidationFailed
	}
	table := module
	switch module {
	case "vod", "art", "manga":
	default:
		return ModuleShowData{}, ErrNotFound
	}

	q := s.db.WithContext(ctx).Table(table).Where("status = ? AND recycled_at IS NULL", 1)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return ModuleShowData{}, err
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
		return ModuleShowData{}, err
	}
	items := make([]Item, 0, len(rows))
	for _, r := range rows {
		items = append(items, Item{ID: int64(r.ID), TypeID: int64(r.TypeID), Name: r.Name, Sub: r.Sub, En: r.En, Pic: r.Pic, PicThumb: r.PicThumb, Remarks: r.Remarks, URL: "/" + table + "/" + itoa(r.ID) + ".html"})
	}
	return ModuleShowData{
		SiteName: s.cfg.SiteName, Lang: lang, Module: module,
		Items: items, Pagination: Pagination{Page: page, PerPage: perPage, Total: total, TotalPages: totalPages(total, perPage)},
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
	return strings.TrimSpace(string(b[i:]))
}

func totalPages(total int64, p int) int {
	if p <= 0 {
		return 0
	}
	return int((total + int64(p) - 1) / int64(p))
}
