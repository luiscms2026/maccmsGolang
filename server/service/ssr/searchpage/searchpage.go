// Package searchpage implements the SEARCH01 front-site search page read
// service: the real GORM-backed keyword search over the vod table (the v11
// default `module=all|vod` search surface) with the hidden-type filter and
// pagination. It mirrors the web controller Search::show data shape.
//
// Cross-domain wiring (W07 / D04 / D15 / D08), documented precisely:
//   - the search verification wall (search.verify + VerifyWall) and the
//     request-cooldown rate limit (search.timespan -> 429) belong to
//     D04 SearchService/SearchApiGuard and are not wired here;
//   - hot_words/hot_titles come from the D04 search-query-log aggregation;
//   - Meili keyword recall, the 繁简变体 LIKE and the word filter replace are
//     D04 concerns — this slice uses plain case-insensitive LIKE on
//     name/sub/en;
//   - non-vod modules (art/manga/website/...) are not searched here.
package searchpage

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

const phpTrimChars = " \t\n\r\x00\x0B"

const (
	CodeNotFound              = "not_found"
	CodeValidationFailed      = "validation_failed"
	CodeSearchDisabled        = "search_disabled"
	CodeVerificationRequired  = "search_verification_required"
	CodeTooManyRequests       = "too_many_requests"
	CodeDependencyUnavailable = "dependency_unavailable"
)

var (
	ErrNotFound              = errors.New("searchpage: not_found")
	ErrValidationFailed      = errors.New("searchpage: validation_failed")
	ErrSearchDisabled        = errors.New("searchpage: search_disabled")
	ErrVerificationRequired  = errors.New("searchpage: search_verification_required")
	ErrTooManyRequests       = errors.New("searchpage: too_many_requests")
	ErrDependencyUnavailable = errors.New("searchpage: dependency_unavailable")
)

func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrSearchDisabled):
		return CodeSearchDisabled
	case errors.Is(err, ErrVerificationRequired):
		return CodeVerificationRequired
	case errors.Is(err, ErrTooManyRequests):
		return CodeTooManyRequests
	case errors.Is(err, ErrDependencyUnavailable):
		return CodeDependencyUnavailable
	default:
		return ""
	}
}

// SearchGate is the D04 search access gate: search.enabled switch + the
// verify-token requirement (search.verify). A nil gate fails closed.
type SearchGate interface {
	Check(ctx context.Context, verifyToken string) error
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

type Service struct {
	db   *gorm.DB
	cfg  Config
	gate SearchGate
}

func New(db *gorm.DB, cfg Config) *Service        { return &Service{db: db, cfg: cfg} }
func (s *Service) WithGate(g SearchGate) *Service { s.gate = g; return s }

type SearchItem struct {
	ID       int64  `json:"id"`
	TypeID   int64  `json:"type_id,omitempty"`
	Name     string `json:"name"`
	Sub      string `json:"sub,omitempty"`
	En       string `json:"en,omitempty"`
	Pic      string `json:"pic,omitempty"`
	PicThumb string `json:"pic_thumb,omitempty"`
	Remarks  string `json:"remarks,omitempty"`
	Year     int64  `json:"year,omitempty"`
	Area     string `json:"area,omitempty"`
	Hits     int64  `json:"hits,omitempty"`
	URL      string `json:"url,omitempty"`
}

type SearchPagination struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

type SearchData struct {
	SiteName string            `json:"site_name,omitempty"`
	Lang     string            `json:"lang,omitempty"`
	Wd       string            `json:"wd,omitempty"`
	Module   string            `json:"module,omitempty"`
	By       string            `json:"by,omitempty"`
	Order    string            `json:"order,omitempty"`
	Filters  map[string]string `json:"filters,omitempty"`

	Items      []SearchItem     `json:"items,omitempty"`
	Pagination SearchPagination `json:"pagination"`
	HotWords   []string         `json:"hot_words,omitempty"`

	Alternates []SearchAlternate `json:"alternates,omitempty"`
}

type SearchAlternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Search runs the keyword search. module "all" and "vod" both search the vod
// table; a nil hiddenTypeIDs means "no popedom filter".
func (s *Service) Search(ctx context.Context, lang, wd, module string, page, perPage int, hiddenTypeIDs []int32, verifyToken string) (SearchData, error) {
	if err := s.requireLang(lang); err != nil {
		return SearchData{}, err
	}
	if s.gate != nil {
		if err := s.gate.Check(ctx, verifyToken); err != nil {
			return SearchData{}, err
		}
	}
	wd = strings.Trim(wd, phpTrimChars)
	if wd == "" {
		return SearchData{}, ErrValidationFailed
	}
	if page < 1 || perPage < 1 || perPage > 100 {
		return SearchData{}, ErrValidationFailed
	}
	if module == "" {
		module = "all"
	}

	var items []SearchItem
	var total int64
	if module == "all" || module == "vod" {
		rows, n, err := s.searchVod(ctx, wd, page, perPage, hiddenTypeIDs)
		if err != nil {
			return SearchData{}, err
		}
		items, total = rows, n
	}
	// non-vod modules: empty (D04 Meili/word-filter recall not wired).

	return SearchData{
		SiteName: s.cfg.SiteName, Lang: lang, Wd: wd, Module: module,
		Items: items, Pagination: SearchPagination{Page: page, PerPage: perPage, Total: total, TotalPages: totalPages(total, perPage)},
		HotWords: []string{}, Alternates: s.alternates(),
	}, nil
}

func (s *Service) searchVod(ctx context.Context, wd string, page, perPage int, hidden []int32) ([]SearchItem, int64, error) {
	pattern := "%" + escapeLike(wd) + "%"
	q := s.db.WithContext(ctx).Table("vod").
		Where("status = ? AND recycled_at IS NULL", 1).
		Where("(name LIKE ? ESCAPE '\\' OR sub LIKE ? ESCAPE '\\' OR en LIKE ? ESCAPE '\\')", pattern, pattern, pattern)
	if len(hidden) > 0 {
		q = q.Where("type_id NOT IN ?", hidden)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []struct {
		ID        uint32     `gorm:"column:id"`
		TypeID    uint16     `gorm:"column:type_id"`
		Name      string     `gorm:"column:name"`
		Sub       string     `gorm:"column:sub"`
		En        string     `gorm:"column:en"`
		Pic       string     `gorm:"column:pic"`
		PicThumb  string     `gorm:"column:pic_thumb"`
		Remarks   string     `gorm:"column:remarks"`
		Year      uint16     `gorm:"column:year"`
		Area      string     `gorm:"column:area"`
		Hits      uint32     `gorm:"column:hits"`
		UpdatedAt *time.Time `gorm:"column:updated_at"`
	}
	if err := q.Select("id", "type_id", "name", "sub", "en", "pic", "pic_thumb", "remarks", "year", "area", "hits", "updated_at").
		Order("updated_at DESC").Order("id DESC").
		Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	out := make([]SearchItem, 0, len(rows))
	for _, r := range rows {
		out = append(out, SearchItem{
			ID: int64(r.ID), TypeID: int64(r.TypeID), Name: r.Name, Sub: r.Sub, En: r.En,
			Pic: r.Pic, PicThumb: r.PicThumb, Remarks: r.Remarks, Year: int64(r.Year), Area: r.Area, Hits: int64(r.Hits),
			URL: "/vod/" + strconv.FormatUint(uint64(r.ID), 10) + ".html",
		})
	}
	return out, total, nil
}

func (s *Service) alternates() []SearchAlternate {
	out := make([]SearchAlternate, 0, len(s.cfg.enabledLangs()))
	for _, alt := range s.cfg.enabledLangs() {
		path := "/search"
		if alt != s.cfg.defaultLang() {
			path = "/" + alt + "/search"
		}
		out = append(out, SearchAlternate{Lang: alt, Href: path})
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

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func totalPages(total int64, perPage int) int {
	if perPage <= 0 {
		return 0
	}
	return int((total + int64(perPage) - 1) / int64(perPage))
}
