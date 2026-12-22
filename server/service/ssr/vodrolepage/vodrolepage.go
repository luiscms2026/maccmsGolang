// Package vodrolepage implements the VODROLE01 film-roles page read service:
// the real GORM-backed list of a film's roles (/vod/role/{id}, sort DESC/id
// DESC, at most 999) plus the film/type reference. It mirrors v11 VodRole
// controller which reuses RolePublicService::listForVod + VodPublicService::
// webVodPage.
package vodrolepage

import (
	"context"
	"errors"
	"strings"

	"gorm.io/gorm"
)

const (
	CodeNotFound = "not_found"
)

var ErrNotFound = errors.New("vodrolepage: not_found")

func Code(err error) string {
	if errors.Is(err, ErrNotFound) {
		return CodeNotFound
	}
	return ""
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

type VodRef struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	En   string `json:"en,omitempty"`
	Pic  string `json:"pic,omitempty"`
}

type TypeRef struct {
	ID   int64  `json:"id"`
	En   string `json:"en,omitempty"`
	Name string `json:"name"`
}

type RoleItem struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	En   string `json:"en,omitempty"`
	Pic  string `json:"pic,omitempty"`
	URL  string `json:"url,omitempty"`
}

type VodRoleData struct {
	SiteName string     `json:"site_name,omitempty"`
	Lang     string     `json:"lang,omitempty"`
	Module   string     `json:"module,omitempty"`
	Vod      *VodRef    `json:"vod,omitempty"`
	Type     *TypeRef   `json:"type,omitempty"`
	Roles    []RoleItem `json:"roles,omitempty"`
	Total    int        `json:"total,omitempty"`
}

type Service struct {
	db  *gorm.DB
	cfg Config
}

func New(db *gorm.DB, cfg Config) *Service { return &Service{db: db, cfg: cfg} }

func (s *Service) Page(ctx context.Context, lang, idRaw string) (VodRoleData, error) {
	if err := s.requireLang(lang); err != nil {
		return VodRoleData{}, err
	}
	id, err := parseID(idRaw)
	if err != nil {
		return VodRoleData{}, ErrNotFound
	}
	var vod struct {
		ID     uint32 `gorm:"column:id"`
		TypeID uint16 `gorm:"column:type_id"`
		Name   string `gorm:"column:name"`
		En     string `gorm:"column:en"`
		Pic    string `gorm:"column:pic"`
	}
	if err := s.db.WithContext(ctx).Table("vod").Select("id", "type_id", "name", "en", "pic").Where("id = ? AND status = ? AND recycled_at IS NULL", id, 1).First(&vod).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return VodRoleData{}, ErrNotFound
		}
		return VodRoleData{}, err
	}
	var typeRow struct {
		ID   uint16 `gorm:"column:id"`
		En   string `gorm:"column:en"`
		Name string `gorm:"column:name"`
	}
	_ = s.db.WithContext(ctx).Table("type").Select("id", "en", "name").Where("id = ?", vod.TypeID).First(&typeRow).Error

	var roles []struct {
		ID   uint32 `gorm:"column:id"`
		Name string `gorm:"column:name"`
		En   string `gorm:"column:en"`
		Pic  string `gorm:"column:pic"`
	}
	if err := s.db.WithContext(ctx).Table("role").
		Select("id", "name", "en", "pic").
		Where("vod_id = ? AND status = ? AND recycled_at IS NULL", id, 1).
		Order("sort DESC").Order("id DESC").Limit(999).Find(&roles).Error; err != nil {
		return VodRoleData{}, err
	}
	items := make([]RoleItem, 0, len(roles))
	for _, r := range roles {
		items = append(items, RoleItem{ID: int64(r.ID), Name: r.Name, En: r.En, Pic: r.Pic, URL: "/role/" + itoa(r.ID) + ".html"})
	}
	return VodRoleData{
		SiteName: s.cfg.SiteName, Lang: lang, Module: "vod",
		Vod:   &VodRef{ID: int64(vod.ID), Name: vod.Name, En: vod.En, Pic: vod.Pic},
		Type:  &TypeRef{ID: int64(typeRow.ID), En: typeRow.En, Name: typeRow.Name},
		Roles: items, Total: len(items),
	}, nil
}

func (s *Service) requireLang(lang string) error {
	if lang == "" {
		lang = s.cfg.defaultLang()
	}
	return nil
}

func parseID(raw string) (uint32, error) {
	if raw == "" {
		return 0, ErrNotFound
	}
	var n uint32
	for _, c := range raw {
		if c < '0' || c > '9' {
			return 0, ErrNotFound
		}
		n = n*10 + uint32(c-'0')
	}
	if n == 0 {
		return 0, ErrNotFound
	}
	return n, nil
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
