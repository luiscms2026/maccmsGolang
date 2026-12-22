// Package commentpage implements the COMMENT01 comment read service: the real
// GORM-backed public comment list (status=1, top-level pid=0) by (mid, rid)
// with pagination. The submit path is the API-side POST /api/comment (D11).
package commentpage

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
	ErrNotFound         = errors.New("commentpage: not_found")
	ErrValidationFailed = errors.New("commentpage: validation_failed")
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
	SiteName     string
	DefaultLang  string
	EnabledLangs []string
}

func (c Config) defaultLang() string {
	if c.DefaultLang == "" {
		return "zh-Hans"
	}
	return c.DefaultLang
}
func (c Config) enabledLangs() []string {
	if len(c.EnabledLangs) == 0 {
		return []string{c.defaultLang()}
	}
	return c.EnabledLangs
}

type CommentItem struct {
	ID         int64  `json:"id"`
	Mid        int64  `json:"mid,omitempty"`
	Rid        int64  `json:"rid,omitempty"`
	Pid        int64  `json:"pid,omitempty"`
	UserID     int64  `json:"user_id,omitempty"`
	Name       string `json:"name"`
	Content    string `json:"content"`
	Up         int64  `json:"up,omitempty"`
	Down       int64  `json:"down,omitempty"`
	ReplyCount int64  `json:"reply_count,omitempty"`
	CreatedAt  string `json:"created_at,omitempty"`
}

type CommentPagination struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

type CommentData struct {
	SiteName   string             `json:"site_name,omitempty"`
	Lang       string             `json:"lang,omitempty"`
	Mid        int                `json:"mid,omitempty"`
	Rid        int                `json:"rid,omitempty"`
	Items      []CommentItem      `json:"items,omitempty"`
	Pagination CommentPagination  `json:"pagination"`
	Alternates []CommentAlternate `json:"alternates,omitempty"`
}

type CommentAlternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

type Service struct {
	db  *gorm.DB
	cfg Config
}

func New(db *gorm.DB, cfg Config) *Service { return &Service{db: db, cfg: cfg} }

func (s *Service) List(ctx context.Context, lang string, mid, rid, page, perPage int) (CommentData, error) {
	if err := s.requireLang(lang); err != nil {
		return CommentData{}, err
	}
	if page < 1 || perPage < 1 || perPage > 100 {
		return CommentData{}, ErrValidationFailed
	}
	q := s.db.WithContext(ctx).Table("comment").Where("mid = ? AND rid = ? AND pid = ? AND status = ?", mid, rid, 0, 1)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return CommentData{}, err
	}
	var rows []struct {
		ID         int64      `gorm:"column:id"`
		Mid        int64      `gorm:"column:mid"`
		Rid        int64      `gorm:"column:rid"`
		Pid        int64      `gorm:"column:pid"`
		UserID     int64      `gorm:"column:user_id"`
		Name       string     `gorm:"column:name"`
		Content    string     `gorm:"column:content"`
		Up         int64      `gorm:"column:up"`
		Down       int64      `gorm:"column:down"`
		ReplyCount int64      `gorm:"column:reply_count"`
		CreatedAt  *time.Time `gorm:"column:created_at"`
	}
	if err := q.Select("id", "mid", "rid", "pid", "user_id", "name", "content", "up", "down", "reply_count", "created_at").
		Order("created_at DESC").Order("id DESC").
		Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return CommentData{}, err
	}
	items := make([]CommentItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, CommentItem{ID: r.ID, Mid: r.Mid, Rid: r.Rid, Pid: r.Pid, UserID: r.UserID, Name: r.Name, Content: r.Content, Up: r.Up, Down: r.Down, ReplyCount: r.ReplyCount, CreatedAt: fmtTime(r.CreatedAt)})
	}
	return CommentData{
		SiteName: s.cfg.SiteName, Lang: lang, Mid: mid, Rid: rid,
		Items: items, Pagination: CommentPagination{Page: page, PerPage: perPage, Total: total, TotalPages: totalPages(total, perPage)},
		Alternates: s.alternates(),
	}, nil
}

func (s *Service) alternates() []CommentAlternate {
	out := make([]CommentAlternate, 0, len(s.cfg.enabledLangs()))
	for _, alt := range s.cfg.enabledLangs() {
		path := "/comment"
		if alt != s.cfg.defaultLang() {
			path = "/" + alt + "/comment"
		}
		out = append(out, CommentAlternate{Lang: alt, Href: path})
	}
	return out
}

func (s *Service) requireLang(lang string) error {
	if lang == "" {
		lang = s.cfg.defaultLang()
	}
	for _, l := range s.cfg.enabledLangs() {
		if l == lang {
			return nil
		}
	}
	return ErrNotFound
}

func fmtTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format("2006-01-02 15:04:05")
}
func totalPages(total int64, perPage int) int {
	if perPage <= 0 {
		return 0
	}
	return int((total + int64(perPage) - 1) / int64(perPage))
}
