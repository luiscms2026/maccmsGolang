// Package mallpage implements the MALL01 points-mall read service: the real
// GORM-backed goods list for the /user/mall member-center page. The redeem/
// exchange is the D09 API-side (trade/mall Exchange), not the SSR page. The
// mall_goods table has no Go schema slice (D09 gap).
package mallpage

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
	ErrNotFound         = errors.New("mallpage: not_found")
	ErrValidationFailed = errors.New("mallpage: validation_failed")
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

type Goods struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Type   string `json:"type,omitempty"`
	Points int64  `json:"points,omitempty"`
	Stock  int64  `json:"stock,omitempty"`
}

type Pagination struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

type MallData struct {
	SiteName   string     `json:"site_name,omitempty"`
	Lang       string     `json:"lang,omitempty"`
	Items      []Goods    `json:"items,omitempty"`
	Pagination Pagination `json:"pagination"`
}

type Service struct {
	db  *gorm.DB
	cfg Config
}

func New(db *gorm.DB, cfg Config) *Service { return &Service{db: db, cfg: cfg} }

func (s *Service) Goods(ctx context.Context, lang string, page, perPage int) (MallData, error) {
	if err := s.requireLang(lang); err != nil {
		return MallData{}, err
	}
	if page < 1 || perPage < 1 || perPage > 100 {
		return MallData{}, ErrValidationFailed
	}
	q := s.db.WithContext(ctx).Table("mall_goods").Where("status = ?", 1)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return MallData{}, err
	}
	var rows []struct {
		ID     int64  `gorm:"column:id"`
		Name   string `gorm:"column:name"`
		Type   string `gorm:"column:type"`
		Points int64  `gorm:"column:points"`
		Stock  int64  `gorm:"column:stock"`
	}
	if err := q.Select("id", "name", "type", "points", "stock").
		Order("id ASC").
		Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return MallData{}, err
	}
	items := make([]Goods, 0, len(rows))
	for _, r := range rows {
		items = append(items, Goods{ID: r.ID, Name: r.Name, Type: r.Type, Points: r.Points, Stock: r.Stock})
	}
	return MallData{
		SiteName: s.cfg.SiteName, Lang: lang,
		Items: items, Pagination: Pagination{Page: page, PerPage: perPage, Total: total, TotalPages: totalPages(total, perPage)},
	}, nil
}

func (s *Service) requireLang(lang string) error {
	if lang == "" {
		lang = s.cfg.defaultLang()
	}
	return nil
}

func totalPages(total int64, p int) int {
	if p <= 0 {
		return 0
	}
	return int((total + int64(p) - 1) / int64(p))
}
