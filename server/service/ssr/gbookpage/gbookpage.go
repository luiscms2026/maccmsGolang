// Package gbookpage implements the COMMENT01 guestbook read service: the real
// GORM-backed public guestbook list (status=1) by partition (rid) with
// pagination. The submit path is the API-side POST /api/gbook (D11
// GbookService), not the SSR page.
package gbookpage

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

const (
	CodeNotFound         = "not_found"
	CodeValidationFailed = "validation_failed"
	CodeGbookDisabled    = "gbook_disabled"
)

var (
	ErrNotFound         = errors.New("gbookpage: not_found")
	ErrValidationFailed = errors.New("gbookpage: validation_failed")
	ErrGbookDisabled    = errors.New("gbookpage: gbook_disabled")
)

func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrGbookDisabled):
		return CodeGbookDisabled
	default:
		return ""
	}
}

type Config struct {
	SiteName     string
	DefaultLang  string
	EnabledLangs []string
	Status       bool
	Audit        bool
	Login        bool
	Verify       bool
	Timespan     int
	MaxLen       int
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

type GbookItem struct {
	ID        int64  `json:"id"`
	Rid       int64  `json:"rid,omitempty"`
	UserID    int64  `json:"user_id,omitempty"`
	Name      string `json:"name"`
	Content   string `json:"content"`
	Reply     string `json:"reply,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}

type GbookPagination struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

type GbookData struct {
	SiteName   string           `json:"site_name,omitempty"`
	Lang       string           `json:"lang,omitempty"`
	Gbook      map[string]any   `json:"gbook,omitempty"`
	GbookRid   int              `json:"gbook_rid,omitempty"`
	Items      []GbookItem      `json:"items,omitempty"`
	Pagination GbookPagination  `json:"pagination"`
	Alternates []GbookAlternate `json:"alternates,omitempty"`
}

type GbookAlternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

type Service struct {
	db  *gorm.DB
	cfg Config
}

func New(db *gorm.DB, cfg Config) *Service { return &Service{db: db, cfg: cfg} }

func (s *Service) List(ctx context.Context, lang string, rid int, page, perPage int) (GbookData, error) {
	if err := s.requireLang(lang); err != nil {
		return GbookData{}, err
	}
	if page < 1 || perPage < 1 || perPage > 100 {
		return GbookData{}, ErrValidationFailed
	}
	q := s.db.WithContext(ctx).Table("gbook").Where("rid = ? AND status = ?", rid, 1)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return GbookData{}, err
	}
	var rows []struct {
		ID        int64      `gorm:"column:id"`
		Rid       int64      `gorm:"column:rid"`
		UserID    int64      `gorm:"column:user_id"`
		Name      string     `gorm:"column:name"`
		Content   string     `gorm:"column:content"`
		Reply     string     `gorm:"column:reply"`
		CreatedAt *time.Time `gorm:"column:created_at"`
	}
	if err := q.Select("id", "rid", "user_id", "name", "content", "reply", "created_at").
		Order("created_at DESC").Order("id DESC").
		Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return GbookData{}, err
	}
	items := make([]GbookItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, GbookItem{ID: r.ID, Rid: r.Rid, UserID: r.UserID, Name: r.Name, Content: r.Content, Reply: r.Reply, CreatedAt: fmtTime(r.CreatedAt)})
	}
	return GbookData{
		SiteName: s.cfg.SiteName, Lang: lang, GbookRid: rid,
		Gbook: map[string]any{"status": s.cfg.Status, "audit": s.cfg.Audit, "login": s.cfg.Login, "verify": s.cfg.Verify, "timespan": s.cfg.Timespan, "content_max_len": s.cfg.MaxLen},
		Items: items, Pagination: GbookPagination{Page: page, PerPage: perPage, Total: total, TotalPages: totalPages(total, perPage)},
		Alternates: s.alternates(),
	}, nil
}

func (s *Service) alternates() []GbookAlternate {
	out := make([]GbookAlternate, 0, len(s.cfg.enabledLangs()))
	for _, alt := range s.cfg.enabledLangs() {
		path := "/gbook"
		if alt != s.cfg.defaultLang() {
			path = "/" + alt + "/gbook"
		}
		out = append(out, GbookAlternate{Lang: alt, Href: path})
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
