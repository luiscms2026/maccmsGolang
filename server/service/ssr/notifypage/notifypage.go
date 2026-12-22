// Package notifypage implements the NOTIFY01 member notification-center read
// service: the authenticated member's notification timeline (targeted +
// broadcast) for the /user/notify member-center page. It reads the `notify`
// table directly; the D12 notify/inbox Store has no GORM adapter yet, and the
// `notify`/`notify_read` tables have no Go schema slice (see handoff). The
// page is private (NoStore).
package notifypage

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
	ErrUnauthorized = errors.New("notifypage: unauthenticated")
	ErrNotFound     = errors.New("notifypage: not_found")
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

type NotifyItem struct {
	ID          int64  `json:"id"`
	Type        string `json:"type,omitempty"`
	Title       string `json:"title"`
	Content     string `json:"content,omitempty"`
	Link        string `json:"link,omitempty"`
	IsRead      bool   `json:"is_read"`
	IsBroadcast bool   `json:"is_broadcast"`
	CreatedAt   string `json:"created_at,omitempty"`
}

type NotifyPagination struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

type NotifyData struct {
	SiteName      string           `json:"site_name,omitempty"`
	Lang          string           `json:"lang,omitempty"`
	Authenticated bool             `json:"authenticated"`
	Items         []NotifyItem     `json:"items,omitempty"`
	Pagination    NotifyPagination `json:"pagination"`
}

type Service struct {
	db  *gorm.DB
	cfg Config
}

func New(db *gorm.DB, cfg Config) *Service { return &Service{db: db, cfg: cfg} }

func (s *Service) List(ctx context.Context, lang string, identity Identity, page, perPage int) (NotifyData, error) {
	if err := s.requireLang(lang); err != nil {
		return NotifyData{}, err
	}
	if identity.UserID <= 0 || !identity.Authenticated {
		return NotifyData{SiteName: s.cfg.SiteName, Lang: lang, Authenticated: false}, ErrUnauthorized
	}
	if page < 1 || perPage < 1 || perPage > 100 {
		return NotifyData{}, ErrNotFound
	}
	q := s.db.WithContext(ctx).Table("notify").Where("user_id = ? OR user_id = ?", identity.UserID, 0)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return NotifyData{}, err
	}
	var rows []struct {
		ID        int64     `gorm:"column:id"`
		UserID    int64     `gorm:"column:user_id"`
		Type      string    `gorm:"column:type"`
		Title     string    `gorm:"column:title"`
		Content   string    `gorm:"column:content"`
		Link      string    `gorm:"column:link"`
		IsRead    bool      `gorm:"column:is_read"`
		CreatedAt time.Time `gorm:"column:created_at"`
	}
	if err := q.Select("id", "user_id", "type", "title", "content", "link", "is_read", "created_at").
		Order("created_at DESC").Order("id DESC").
		Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return NotifyData{}, err
	}
	items := make([]NotifyItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, NotifyItem{ID: r.ID, Type: r.Type, Title: r.Title, Content: r.Content, Link: r.Link, IsRead: r.IsRead, IsBroadcast: r.UserID == 0, CreatedAt: r.CreatedAt.Format("2006-01-02 15:04:05")})
	}
	return NotifyData{
		SiteName: s.cfg.SiteName, Lang: lang, Authenticated: true,
		Items: items, Pagination: NotifyPagination{Page: page, PerPage: perPage, Total: total, TotalPages: totalPages(total, perPage)},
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

func totalPages(total int64, perPage int) int {
	if perPage <= 0 {
		return 0
	}
	return int((total + int64(perPage) - 1) / int64(perPage))
}
