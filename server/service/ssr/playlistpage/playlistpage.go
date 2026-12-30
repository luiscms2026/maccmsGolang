// Package playlistpage implements the PLAYLIST01 playlist (片单) read service:
// the real GORM-backed public playlist explore list for the kanju playlists
// page. It reads the kanju plugin table plugin_kanjutheme_playlist.
//
// NOTE: v11 has no Playlist web controller — playlists are a kanju theme plugin
// (PlaylistService) using plugin_kanjutheme_playlist / _item / _favorite tables.
// Those tables have no Go schema slice (D07 gap). The full CRUD / favorite /
// share-code / midnight list is D07 plugin logic; this slice only provides the
// public explore list.
package playlistpage

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

const (
	CodeNotFound         = "not_found"
	CodeValidationFailed = "validation_failed"
)

var (
	ErrNotFound         = errors.New("playlistpage: not_found")
	ErrValidationFailed = errors.New("playlistpage: validation_failed")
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

type PlaylistItem struct {
	ID         int64  `json:"id"`
	UserID     int64  `json:"user_id,omitempty"`
	Name       string `json:"name"`
	Kind       string `json:"kind,omitempty"`
	Visibility int    `json:"visibility,omitempty"`
	FavCount   int64  `json:"fav_count,omitempty"`
	IsSystem   int    `json:"is_system,omitempty"`
	CreatedAt  string `json:"created_at,omitempty"`
}

type PlaylistPagination struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

type PlaylistData struct {
	SiteName   string              `json:"site_name,omitempty"`
	Lang       string              `json:"lang,omitempty"`
	Module     string              `json:"module,omitempty"`
	Items      []PlaylistItem      `json:"items,omitempty"`
	Pagination PlaylistPagination  `json:"pagination"`
	Alternates []PlaylistAlternate `json:"alternates,omitempty"`
}

type PlaylistAlternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

type Service struct {
	db  *gorm.DB
	cfg Config
}

func New(db *gorm.DB, cfg Config) *Service { return &Service{db: db, cfg: cfg} }

func (s *Service) Explore(ctx context.Context, lang, sort string, page, perPage int) (PlaylistData, error) {
	if err := s.requireLang(lang); err != nil {
		return PlaylistData{}, err
	}
	if page < 1 || perPage < 1 || perPage > 50 {
		return PlaylistData{}, ErrValidationFailed
	}
	if sort != "new" {
		sort = "hot"
	}
	q := s.db.WithContext(ctx).Table("plugin_kanjutheme_playlist").Where("visibility = ? AND kind = ? AND is_system = 0", 1, "movies")
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return PlaylistData{}, err
	}
	if sort == "new" {
		q = q.Order("created_at DESC").Order("id DESC")
	} else {
		q = q.Order("fav_count DESC").Order("id DESC")
	}
	var rows []struct {
		ID         int64     `gorm:"column:id"`
		UserID     int64     `gorm:"column:user_id"`
		Name       string    `gorm:"column:name"`
		Kind       string    `gorm:"column:kind"`
		Visibility int       `gorm:"column:visibility"`
		FavCount   int64     `gorm:"column:fav_count"`
		IsSystem   int       `gorm:"column:is_system"`
		CreatedAt  time.Time `gorm:"column:created_at"`
	}
	if err := q.Select("id", "user_id", "title AS name", "kind", "visibility", "fav_count", "is_system", "created_at").
		Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return PlaylistData{}, err
	}
	items := make([]PlaylistItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, PlaylistItem{ID: r.ID, UserID: r.UserID, Name: r.Name, Kind: r.Kind, Visibility: r.Visibility, FavCount: r.FavCount, IsSystem: r.IsSystem, CreatedAt: r.CreatedAt.Format("2006-01-02 15:04:05")})
	}
	return PlaylistData{
		SiteName: s.cfg.SiteName, Lang: lang, Module: "playlists",
		Items: items, Pagination: PlaylistPagination{Page: page, PerPage: perPage, Total: total, TotalPages: totalPages(total, perPage)},
		Alternates: []PlaylistAlternate{{Lang: s.cfg.defaultLang(), Href: "/playlists"}},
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
