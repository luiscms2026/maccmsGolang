// Package socialpage implements the SOCIAL01 member social read service: the
// authenticated member's follow/fans counts for the /user/social and
// /user/dynamics member-center pages. It reads the `user` table directly. The
// follow/unfollow and private-message writes are D11 social services (API-side).
package socialpage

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
	ErrUnauthorized = errors.New("socialpage: unauthenticated")
	ErrNotFound     = errors.New("socialpage: not_found")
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

type SocialData struct {
	SiteName      string `json:"site_name,omitempty"`
	Lang          string `json:"lang,omitempty"`
	Authenticated bool   `json:"authenticated"`
	FollowCount   int64  `json:"follow_count,omitempty"`
	FansCount     int64  `json:"fans_count,omitempty"`
}

type Service struct {
	db  *gorm.DB
	cfg Config
}

func New(db *gorm.DB, cfg Config) *Service { return &Service{db: db, cfg: cfg} }

func (s *Service) Status(ctx context.Context, lang string, identity Identity) (SocialData, error) {
	if err := s.requireLang(lang); err != nil {
		return SocialData{}, err
	}
	if identity.UserID <= 0 || !identity.Authenticated {
		return SocialData{SiteName: s.cfg.SiteName, Lang: lang, Authenticated: false}, ErrUnauthorized
	}
	var row struct {
		FollowCount int64 `gorm:"column:follow_count"`
		FansCount   int64 `gorm:"column:fans_count"`
		Status      uint8 `gorm:"column:status"`
	}
	if err := s.db.WithContext(ctx).Table("user").
		Select("follow_count", "fans_count", "status").
		Where("id = ? AND status = ?", identity.UserID, 1).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return SocialData{}, ErrNotFound
		}
		return SocialData{}, err
	}
	return SocialData{
		SiteName: s.cfg.SiteName, Lang: lang, Authenticated: true,
		FollowCount: row.FollowCount, FansCount: row.FansCount,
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
