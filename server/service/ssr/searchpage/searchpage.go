// Package searchpage projects D04 public catalog hits for the SSR search page.
package searchpage

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/query"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/rebuild"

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
	Module   string `json:"module"`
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

	params, err := query.NormalizeList(map[string]string{"wd": wd, "module": module, "page": strconv.Itoa(page), "per_page": strconv.Itoa(perPage)}, query.ListOptions{})
	if err != nil {
		return SearchData{}, ErrValidationFailed
	}
	catalog := rebuild.New(rebuild.NewGormProvider(s.db))
	ids, err := catalog.QueryOrderedIDs(ctx, params.Modules, params.Wd, rebuild.MaxCachedIDs)
	if err != nil {
		return SearchData{}, err
	}
	rows, err := catalog.FetchRowsForPage(ctx, ids)
	if err != nil {
		return SearchData{}, err
	}
	rows = slices.DeleteFunc(rows, func(row rebuild.Row) bool {
		return slices.Contains(hiddenTypeIDs, int32(row.TypeID))
	})
	total := int64(len(rows))
	start := min(len(rows), (page-1)*perPage)
	var items []SearchItem
	for _, row := range rows[start:min(start+perPage, len(rows))] {
		kind := rebuild.ModuleForMid(row.Mid)
		items = append(items, SearchItem{
			Module: kind, ID: int64(row.ID), TypeID: int64(row.TypeID), Name: row.Name, Pic: row.Pic,
			PicThumb: row.PicThumb, Remarks: row.Remarks, Hits: int64(row.Hits),
			URL: "/" + kind + "/" + strconv.Itoa(int(row.ID)),
		})
	}

	return SearchData{
		SiteName: s.cfg.SiteName, Lang: lang, Wd: wd, Module: module,
		Items: items, Pagination: SearchPagination{Page: page, PerPage: perPage, Total: total, TotalPages: totalPages(total, perPage)},
		HotWords: []string{}, Alternates: s.alternates(),
	}, nil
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

func totalPages(total int64, perPage int) int {
	if perPage <= 0 {
		return 0
	}
	return int((total + int64(perPage) - 1) / int64(perPage))
}
