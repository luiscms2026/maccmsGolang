// Package oauthpage implements the OAUTH01 member third-party binding read
// service: the authenticated member's bound providers for the /user/oauth and
// /user/bind member-center pages. It reads the user_oauth table directly. The
// bind/unbind writes are D08 member/oauth + member/binding (API-side), not the
// SSR page. Real third-party OAuth is not wired (synthetic data only).
package oauthpage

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
	ErrUnauthorized = errors.New("oauthpage: unauthenticated")
	ErrNotFound     = errors.New("oauthpage: not_found")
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

type Binding struct {
	Provider string `json:"provider"`
	Openid   string `json:"openid,omitempty"`
	Created  string `json:"created_at,omitempty"`
}

type OAuthData struct {
	SiteName      string    `json:"site_name,omitempty"`
	Lang          string    `json:"lang,omitempty"`
	Authenticated bool      `json:"authenticated"`
	Bindings      []Binding `json:"bindings,omitempty"`
}

type Service struct {
	db  *gorm.DB
	cfg Config
}

func New(db *gorm.DB, cfg Config) *Service { return &Service{db: db, cfg: cfg} }

func (s *Service) Bindings(ctx context.Context, lang string, identity Identity) (OAuthData, error) {
	if err := s.requireLang(lang); err != nil {
		return OAuthData{}, err
	}
	if identity.UserID <= 0 || !identity.Authenticated {
		return OAuthData{SiteName: s.cfg.SiteName, Lang: lang, Authenticated: false}, ErrUnauthorized
	}
	var rows []struct {
		Provider string `gorm:"column:provider"`
		Openid   string `gorm:"column:openid"`
	}
	if err := s.db.WithContext(ctx).Table("user_oauth").Select("provider", "openid").Where("uid = ?", identity.UserID).Find(&rows).Error; err != nil {
		return OAuthData{}, err
	}
	bindings := make([]Binding, 0, len(rows))
	for _, r := range rows {
		bindings = append(bindings, Binding{Provider: r.Provider, Openid: r.Openid})
	}
	return OAuthData{SiteName: s.cfg.SiteName, Lang: lang, Authenticated: true, Bindings: bindings}, nil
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
