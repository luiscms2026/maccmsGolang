// Package usergrouppage implements the USERGROUP01 member user-group read
// service: the authenticated member's group names + type_rules/popedom for the
// member-center group/permission page. It reads user_group (via user_group_map
// for the member, default group otherwise). The group CRUD is D08 member/admin
// (API-side).
package usergrouppage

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
	ErrUnauthorized = errors.New("usergrouppage: unauthenticated")
	ErrNotFound     = errors.New("usergrouppage: not_found")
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

type Group struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Status       int    `json:"status,omitempty"`
	TypeRules    string `json:"type_rules,omitempty"`
	Popedom      string `json:"popedom,omitempty"`
	PointsExempt int    `json:"points_exempt,omitempty"`
}

type UserGroupData struct {
	SiteName      string  `json:"site_name,omitempty"`
	Lang          string  `json:"lang,omitempty"`
	Authenticated bool    `json:"authenticated"`
	Groups        []Group `json:"groups,omitempty"`
}

type Service struct {
	db  *gorm.DB
	cfg Config
}

func New(db *gorm.DB, cfg Config) *Service { return &Service{db: db, cfg: cfg} }

func (s *Service) Groups(ctx context.Context, lang string, identity Identity) (UserGroupData, error) {
	if err := s.requireLang(lang); err != nil {
		return UserGroupData{}, err
	}
	if identity.UserID <= 0 || !identity.Authenticated {
		return UserGroupData{SiteName: s.cfg.SiteName, Lang: lang, Authenticated: false}, ErrUnauthorized
	}
	// member group ids from user_group_map (fallback to default group 2).
	var groupIDs []int64
	if err := s.db.WithContext(ctx).Table("user_group_map").Where("user_id = ?", identity.UserID).Pluck("group_id", &groupIDs).Error; err != nil {
		return UserGroupData{}, err
	}
	if len(groupIDs) == 0 {
		groupIDs = []int64{2}
	}
	var rows []struct {
		ID           int64  `gorm:"column:id"`
		Name         string `gorm:"column:name"`
		Status       int    `gorm:"column:status"`
		TypeRules    string `gorm:"column:type_rules"`
		Popedom      string `gorm:"column:popedom"`
		PointsExempt int    `gorm:"column:points_exempt"`
	}
	if err := s.db.WithContext(ctx).Table("user_group").
		Select("id", "name", "status", "type_rules", "popedom", "points_exempt").
		Where("id IN ?", groupIDs).Find(&rows).Error; err != nil {
		return UserGroupData{}, err
	}
	groups := make([]Group, 0, len(rows))
	for _, r := range rows {
		groups = append(groups, Group{ID: r.ID, Name: r.Name, Status: r.Status, TypeRules: r.TypeRules, Popedom: r.Popedom, PointsExempt: r.PointsExempt})
	}
	return UserGroupData{SiteName: s.cfg.SiteName, Lang: lang, Authenticated: true, Groups: groups}, nil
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
