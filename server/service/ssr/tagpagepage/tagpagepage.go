// Package tagpagepage implements the TAGPAGE01 tag-aggregation read service:
// the tag wall (tag dictionary list) and the tag-filtered vod list. v11 has no
// dedicated Tag web controller/route — tag aggregation surfaces as the `tag`
// filter on content list pages and the tagwall widget. This slice reads `tag`
// and `content_tag` directly.
package tagpagepage

import (
	"context"
	"errors"
	"strings"

	"gorm.io/gorm"
)

const (
	CodeNotFound         = "not_found"
	CodeValidationFailed = "validation_failed"
)

var (
	ErrNotFound         = errors.New("tagpagepage: not_found")
	ErrValidationFailed = errors.New("tagpagepage: validation_failed")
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

type TagItem struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Slug     string `json:"slug,omitempty"`
	UseCount int64  `json:"use_count,omitempty"`
}

type ContentItem struct {
	ID       int64  `json:"id"`
	TypeID   int64  `json:"type_id,omitempty"`
	Name     string `json:"name"`
	Sub      string `json:"sub,omitempty"`
	En       string `json:"en,omitempty"`
	Pic      string `json:"pic,omitempty"`
	PicThumb string `json:"pic_thumb,omitempty"`
	Remarks  string `json:"remarks,omitempty"`
	URL      string `json:"url,omitempty"`
}

type Pagination struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

type TagData struct {
	SiteName   string        `json:"site_name,omitempty"`
	Lang       string        `json:"lang,omitempty"`
	Tag        *TagItem      `json:"tag,omitempty"`
	Tags       []TagItem     `json:"tags,omitempty"`
	Items      []ContentItem `json:"items,omitempty"`
	Pagination Pagination    `json:"pagination"`
}

type Service struct {
	db  *gorm.DB
	cfg Config
}

func New(db *gorm.DB, cfg Config) *Service { return &Service{db: db, cfg: cfg} }

func (s *Service) Wall(ctx context.Context, lang string, page, perPage int) (TagData, error) {
	if err := s.requireLang(lang); err != nil {
		return TagData{}, err
	}
	if page < 1 || perPage < 1 || perPage > 100 {
		return TagData{}, ErrValidationFailed
	}
	q := s.db.WithContext(ctx).Table("tag")
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return TagData{}, err
	}
	var rows []struct {
		ID       int64  `gorm:"column:id"`
		Name     string `gorm:"column:name"`
		Slug     string `gorm:"column:slug"`
		UseCount int64  `gorm:"column:use_count"`
	}
	if err := q.Select("id", "name", "slug", "use_count").
		Order("use_count DESC").Order("id ASC").
		Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return TagData{}, err
	}
	tags := make([]TagItem, 0, len(rows))
	for _, r := range rows {
		tags = append(tags, TagItem{ID: r.ID, Name: r.Name, Slug: r.Slug, UseCount: r.UseCount})
	}
	return TagData{SiteName: s.cfg.SiteName, Lang: lang, Tags: tags, Pagination: Pagination{Page: page, PerPage: perPage, Total: total, TotalPages: totalPages(total, perPage)}}, nil
}

func (s *Service) List(ctx context.Context, lang, tagName string, mid int, page, perPage int) (TagData, error) {
	if err := s.requireLang(lang); err != nil {
		return TagData{}, err
	}
	tagName = strings.TrimSpace(tagName)
	if tagName == "" {
		return TagData{}, ErrNotFound
	}
	if page < 1 || perPage < 1 || perPage > 100 {
		return TagData{}, ErrValidationFailed
	}
	var tag struct {
		ID   int64  `gorm:"column:id"`
		Name string `gorm:"column:name"`
		Slug string `gorm:"column:slug"`
	}
	if err := s.db.WithContext(ctx).Table("tag").Select("id", "name", "slug").Where("name = ? OR slug = ?", tagName, tagName).First(&tag).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return TagData{}, ErrNotFound
		}
		return TagData{}, err
	}

	table := "vod"
	if mid != 0 && mid != 1 {
		switch mid {
		case 2:
			table = "art"
		case 12:
			table = "manga"
		default:
			table = "vod"
		}
	}
	q := s.db.WithContext(ctx).Table(table).
		Where("status = ? AND recycled_at IS NULL", 1).
		Where("EXISTS (SELECT 1 FROM content_tag ct WHERE ct.mid = ? AND ct.rid = "+table+".id AND ct.tag_id = ?)", midOf(mid), tag.ID)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return TagData{}, err
	}
	var rows []struct {
		ID       uint32 `gorm:"column:id"`
		TypeID   uint16 `gorm:"column:type_id"`
		Name     string `gorm:"column:name"`
		Sub      string `gorm:"column:sub"`
		En       string `gorm:"column:en"`
		Pic      string `gorm:"column:pic"`
		PicThumb string `gorm:"column:pic_thumb"`
		Remarks  string `gorm:"column:remarks"`
	}
	if err := q.Select("id", "type_id", "name", "sub", "en", "pic", "pic_thumb", "remarks").
		Order("updated_at DESC").Order("id DESC").
		Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return TagData{}, err
	}
	items := make([]ContentItem, 0, len(rows))
	prefix := "/" + table + "/"
	for _, r := range rows {
		items = append(items, ContentItem{ID: int64(r.ID), TypeID: int64(r.TypeID), Name: r.Name, Sub: r.Sub, En: r.En, Pic: r.Pic, PicThumb: r.PicThumb, Remarks: r.Remarks, URL: prefix + itoa(r.ID) + ".html"})
	}
	return TagData{
		SiteName: s.cfg.SiteName, Lang: lang, Tag: &TagItem{ID: tag.ID, Name: tag.Name, Slug: tag.Slug},
		Items: items, Pagination: Pagination{Page: page, PerPage: perPage, Total: total, TotalPages: totalPages(total, perPage)},
	}, nil
}

func midOf(mid int) int {
	if mid == 0 {
		return 1
	}
	return mid
}

func (s *Service) requireLang(lang string) error {
	if lang == "" {
		lang = s.cfg.defaultLang()
	}
	return nil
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
	return string(b[i:])
}

func totalPages(total int64, p int) int {
	if p <= 0 {
		return 0
	}
	return int((total + int64(p) - 1) / int64(p))
}
