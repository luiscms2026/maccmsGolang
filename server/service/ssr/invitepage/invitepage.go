// Package invitepage implements the INVITE01 member-invite read service: the
// authenticated member's invite code / count / reward level for the
// /user/invite member-center page. It reads the `user` table directly. The
// invite write / reward is D08 member/invite (API-side), not the SSR page.
package invitepage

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
	ErrUnauthorized = errors.New("invitepage: unauthenticated")
	ErrNotFound     = errors.New("invitepage: not_found")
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

type InviteData struct {
	SiteName      string `json:"site_name,omitempty"`
	Lang          string `json:"lang,omitempty"`
	Authenticated bool   `json:"authenticated"`
	InviteCode    string `json:"invite_code,omitempty"`
	InviteCount   int64  `json:"invite_count,omitempty"`
	RewardLevel   int64  `json:"reward_level,omitempty"`
}

type Service struct {
	db  *gorm.DB
	cfg Config
}

func New(db *gorm.DB, cfg Config) *Service { return &Service{db: db, cfg: cfg} }

func (s *Service) Status(ctx context.Context, lang string, identity Identity) (InviteData, error) {
	if err := s.requireLang(lang); err != nil {
		return InviteData{}, err
	}
	if identity.UserID <= 0 || !identity.Authenticated {
		return InviteData{SiteName: s.cfg.SiteName, Lang: lang, Authenticated: false}, ErrUnauthorized
	}
	var row struct {
		InviteCode  string `gorm:"column:invite_code"`
		InviteCount int64  `gorm:"column:invite_count"`
		RewardLevel int64  `gorm:"column:invite_reward_level"`
		Status      uint8  `gorm:"column:status"`
	}
	if err := s.db.WithContext(ctx).Table("user").
		Select("invite_code", "invite_count", "invite_reward_level", "status").
		Where("id = ? AND status = ?", identity.UserID, 1).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return InviteData{}, ErrNotFound
		}
		return InviteData{}, err
	}
	return InviteData{
		SiteName: s.cfg.SiteName, Lang: lang, Authenticated: true,
		InviteCode: row.InviteCode, InviteCount: row.InviteCount, RewardLevel: row.RewardLevel,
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
