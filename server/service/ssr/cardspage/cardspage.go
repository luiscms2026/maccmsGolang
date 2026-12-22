// Package cardspage implements the CARDS01 member-card read service: the
// authenticated member's used cards (redeem history) for the /user/cards
// member-center page. The redeem (核销) is D09 trade/cards Consume (API-side),
// not the SSR page.
package cardspage

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

const (
	CodeUnauthorized = "unauthenticated"
	CodeNotFound     = "not_found"
)

var (
	ErrUnauthorized = errors.New("cardspage: unauthenticated")
	ErrNotFound     = errors.New("cardspage: not_found")
)

func Code(err error) string {
	switch {
	case errors.Is(err, ErrUnauthorized):
		return CodeUnauthorized
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	default:
		return ""
	}
}

type Identity struct {
	UserID        int64
	Authenticated bool
}

var Guest = Identity{}

type Config struct {
	SiteName    string
	DefaultLang string
}

type Card struct {
	ID     int64  `json:"id"`
	No     string `json:"no"`
	Points int64  `json:"points,omitempty"`
	UsedAt string `json:"used_at,omitempty"`
}

type Pagination struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

type CardsData struct {
	SiteName      string     `json:"site_name,omitempty"`
	Lang          string     `json:"lang,omitempty"`
	Authenticated bool       `json:"authenticated"`
	Items         []Card     `json:"items,omitempty"`
	Pagination    Pagination `json:"pagination"`
}

type Service struct {
	db  *gorm.DB
	cfg Config
}

func New(db *gorm.DB, cfg Config) *Service { return &Service{db: db, cfg: cfg} }

func (s *Service) Cards(ctx context.Context, lang string, identity Identity, page, perPage int) (CardsData, error) {
	if err := s.requireLang(lang); err != nil {
		return CardsData{}, err
	}
	if identity.UserID <= 0 || !identity.Authenticated {
		return CardsData{SiteName: s.cfg.SiteName, Lang: lang, Authenticated: false}, ErrUnauthorized
	}
	if page < 1 || perPage < 1 || perPage > 100 {
		return CardsData{}, ErrNotFound
	}
	q := s.db.WithContext(ctx).Table("card").Where("user_id = ? AND use_status = ?", identity.UserID, 1)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return CardsData{}, err
	}
	var rows []struct {
		ID     int64      `gorm:"column:id"`
		No     string     `gorm:"column:no"`
		Points int64      `gorm:"column:points"`
		UsedAt *time.Time `gorm:"column:used_at"`
	}
	if err := q.Select("id", "no", "points", "used_at").
		Order("used_at DESC").Order("id DESC").
		Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return CardsData{}, err
	}
	items := make([]Card, 0, len(rows))
	for _, r := range rows {
		usedAt := ""
		if r.UsedAt != nil {
			usedAt = r.UsedAt.Format("2006-01-02 15:04:05")
		}
		items = append(items, Card{ID: r.ID, No: r.No, Points: r.Points, UsedAt: usedAt})
	}
	return CardsData{
		SiteName: s.cfg.SiteName, Lang: lang, Authenticated: true,
		Items: items, Pagination: Pagination{Page: page, PerPage: perPage, Total: total, TotalPages: totalPages(total, perPage)},
	}, nil
}

func (s *Service) requireLang(lang string) error {
	if lang == "" {
		lang = s.cfg.DefaultLang
		if lang == "" {
			lang = "zh-Hans"
		}
	}
	return nil
}

func totalPages(total int64, p int) int {
	if p <= 0 {
		return 0
	}
	return int((total + int64(p) - 1) / int64(p))
}
