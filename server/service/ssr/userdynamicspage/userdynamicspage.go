// Package userdynamicspage implements the USERDYNAMICS01 member dynamics read
// service: the authenticated member's favorites (user_record type=2) and
// browsing history (type=1/4) for the /user/favs and /user/ulog member-center
// pages. It reads the user_record table directly. The page is private (NoStore).
//
// NOTE: content name/cover enrichment (join vod/art/manga by mid+rid) and the
// D08 member/recordread aggregation (type 2/3/4 merge, hide-finished) are not
// wired here; this slice returns the raw record rows.
package userdynamicspage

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
	ErrUnauthorized = errors.New("userdynamicspage: unauthenticated")
	ErrNotFound     = errors.New("userdynamicspage: not_found")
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

type RecordItem struct {
	ID        int64  `json:"id"`
	Mid       int64  `json:"mid,omitempty"`
	Type      int64  `json:"type,omitempty"`
	Rid       int64  `json:"rid,omitempty"`
	Sid       int64  `json:"sid,omitempty"`
	Nid       int64  `json:"nid,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}

type RecordPagination struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

type RecordData struct {
	SiteName      string           `json:"site_name,omitempty"`
	Lang          string           `json:"lang,omitempty"`
	Authenticated bool             `json:"authenticated"`
	Items         []RecordItem     `json:"items,omitempty"`
	Pagination    RecordPagination `json:"pagination"`
}

type Service struct {
	db  *gorm.DB
	cfg Config
}

func New(db *gorm.DB, cfg Config) *Service { return &Service{db: db, cfg: cfg} }

func (s *Service) Favs(ctx context.Context, lang string, identity Identity, page, perPage int) (RecordData, error) {
	return s.list(ctx, lang, identity, page, perPage, []int{2})
}

func (s *Service) History(ctx context.Context, lang string, identity Identity, page, perPage int) (RecordData, error) {
	return s.list(ctx, lang, identity, page, perPage, []int{1, 4})
}

func (s *Service) Records(ctx context.Context, lang string, identity Identity, page, perPage, kind int) (RecordData, error) {
	switch kind {
	case 2, 4, 5:
		return s.list(ctx, lang, identity, page, perPage, []int{kind})
	}
	return RecordData{}, ErrNotFound
}

func (s *Service) list(ctx context.Context, lang string, identity Identity, page, perPage int, types []int) (RecordData, error) {
	if err := s.requireLang(lang); err != nil {
		return RecordData{}, err
	}
	if identity.UserID <= 0 || !identity.Authenticated {
		return RecordData{SiteName: s.cfg.SiteName, Lang: lang, Authenticated: false}, ErrUnauthorized
	}
	if page < 1 || perPage < 1 || perPage > 100 {
		return RecordData{}, ErrNotFound
	}
	q := s.db.WithContext(ctx).Table("user_record").Where("user_id = ? AND type IN ?", identity.UserID, types)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return RecordData{}, err
	}
	var rows []struct {
		ID        int64     `gorm:"column:id"`
		Mid       int64     `gorm:"column:mid"`
		Type      int64     `gorm:"column:type"`
		Rid       int64     `gorm:"column:rid"`
		Sid       int64     `gorm:"column:sid"`
		Nid       int64     `gorm:"column:nid"`
		CreatedAt time.Time `gorm:"column:created_at"`
	}
	if err := q.Select("id", "mid", "type", "rid", "sid", "nid", "created_at").
		Order("created_at DESC").Order("id DESC").
		Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return RecordData{}, err
	}
	items := make([]RecordItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, RecordItem{ID: r.ID, Mid: r.Mid, Type: r.Type, Rid: r.Rid, Sid: r.Sid, Nid: r.Nid, CreatedAt: r.CreatedAt.Format("2006-01-02 15:04:05")})
	}
	return RecordData{
		SiteName: s.cfg.SiteName, Lang: lang, Authenticated: true,
		Items: items, Pagination: RecordPagination{Page: page, PerPage: perPage, Total: total, TotalPages: totalPages(total, perPage)},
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
