// Package userpage implements the MEMBER01 member-center read service: the
// real GORM-backed authenticated member profile for the SSR member-center
// first screen. It mirrors v11 UserSocialPage / member controllers' profile
// summary. Reads go through the `user` table; no in-memory store.
//
// The member center is private: it requires a trusted member identity and is
// never shared-cached (NoStore). Fail-closed: a missing identity or an
// unknown/disabled member yields ErrUnauthorized/ErrNotFound.
package userpage

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

const (
	CodeUnauthorized          = "unauthenticated"
	CodeNotFound              = "not_found"
	CodeDependencyUnavailable = "dependency_unavailable"
)

var (
	ErrUnauthorized          = errors.New("userpage: unauthenticated")
	ErrNotFound              = errors.New("userpage: not_found")
	ErrDependencyUnavailable = errors.New("userpage: dependency_unavailable")
)

func Code(err error) string {
	switch {
	case errors.Is(err, ErrUnauthorized):
		return CodeUnauthorized
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrDependencyUnavailable):
		return CodeDependencyUnavailable
	default:
		return ""
	}
}

type Identity struct {
	UserID        int64
	GroupIDs      []int32
	Authenticated bool
}

var Guest = Identity{}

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

type Profile struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	NickName    string `json:"nick_name,omitempty"`
	Portrait    string `json:"portrait,omitempty"`
	Points      int64  `json:"points,omitempty"`
	PointsFroze int64  `json:"points_froze,omitempty"`
}

type UserData struct {
	SiteName      string   `json:"site_name,omitempty"`
	Lang          string   `json:"lang,omitempty"`
	Authenticated bool     `json:"authenticated"`
	Profile       *Profile `json:"profile,omitempty"`
}

type Service struct {
	db  *gorm.DB
	cfg Config
}

func New(db *gorm.DB, cfg Config) *Service { return &Service{db: db, cfg: cfg} }

// Profile returns the member profile for an authenticated identity. A guest
// (or missing identity) fails closed with ErrUnauthorized.
func (s *Service) Profile(ctx context.Context, lang string, identity Identity) (UserData, error) {
	if err := s.requireLang(lang); err != nil {
		return UserData{}, err
	}
	if identity.UserID <= 0 || !identity.Authenticated {
		return UserData{SiteName: s.cfg.SiteName, Lang: lang, Authenticated: false}, ErrUnauthorized
	}
	var row struct {
		ID          int64  `gorm:"column:id"`
		Name        string `gorm:"column:name"`
		NickName    string `gorm:"column:nick_name"`
		Portrait    string `gorm:"column:portrait"`
		Points      int64  `gorm:"column:points"`
		PointsFroze int64  `gorm:"column:points_froze"`
		Status      uint8  `gorm:"column:status"`
	}
	err := s.db.WithContext(ctx).Table("user").
		Select("id", "name", "nick_name", "portrait", "points", "points_froze", "status").
		Where("id = ? AND status = ?", identity.UserID, 1).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return UserData{}, ErrNotFound
	}
	if err != nil {
		return UserData{}, err
	}
	return UserData{
		SiteName: s.cfg.SiteName, Lang: lang, Authenticated: true,
		Profile: &Profile{ID: row.ID, Name: row.Name, NickName: row.NickName, Portrait: row.Portrait, Points: row.Points, PointsFroze: row.PointsFroze},
	}, nil
}

func (s *Service) requireLang(lang string) error {
	if lang == "" {
		lang = s.cfg.defaultLang()
	}
	return nil
}
