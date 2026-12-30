// Package tradepage implements the TRADE01 member trade/pay-config read
// service: the authenticated member's points balance for the /user/trade and
// /user/pay member-center pages. Payment is config-only (A02, no real payment).
// The 6-channel/40-key payconfig (masked) is D09 trade/payconfig, not this
// slice.
package tradepage

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

const (
	CodeUnauthorized = "unauthenticated"
	CodeNotFound     = "not_found"
)

var (
	ErrUnauthorized = errors.New("tradepage: unauthenticated")
	ErrNotFound     = errors.New("tradepage: not_found")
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

type TradeData struct {
	SiteName      string `json:"site_name,omitempty"`
	Lang          string `json:"lang,omitempty"`
	Authenticated bool   `json:"authenticated"`
	Points        int64  `json:"points,omitempty"`
	PointsFroze   int64  `json:"points_froze,omitempty"`
}

type Service struct {
	db  *gorm.DB
	cfg Config
}

func New(db *gorm.DB, cfg Config) *Service { return &Service{db: db, cfg: cfg} }

func (s *Service) Balance(ctx context.Context, lang string, identity Identity) (TradeData, error) {
	if err := s.requireLang(lang); err != nil {
		return TradeData{}, err
	}
	if identity.UserID <= 0 || !identity.Authenticated {
		return TradeData{SiteName: s.cfg.SiteName, Lang: lang, Authenticated: false}, ErrUnauthorized
	}
	var row struct {
		Points      int64 `gorm:"column:points"`
		PointsFroze int64 `gorm:"column:points_froze"`
		Status      uint8 `gorm:"column:status"`
	}
	if err := s.db.WithContext(ctx).Table("user").
		Select("points", "points_froze", "status").
		Where("id = ? AND status = ?", identity.UserID, 1).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return TradeData{}, ErrNotFound
		}
		return TradeData{}, err
	}
	return TradeData{
		SiteName: s.cfg.SiteName, Lang: lang, Authenticated: true,
		Points: row.Points, PointsFroze: row.PointsFroze,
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
