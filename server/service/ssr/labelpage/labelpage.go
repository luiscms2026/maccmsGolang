// Package labelpage implements the LABEL01 ranking/label read service: the
// real GORM-backed ranking page (/label/rank) with the three tabs
// (week/month/all) grouped by up-to-6 permitted top-level vod categories, and
// the label page (/label/{file}) categories tree. It mirrors v11
// LabelPageService + the web Label controller.
package labelpage

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
	"gorm.io/gorm"
)

const (
	CodeNotFound         = "not_found"
	CodeValidationFailed = "validation_failed"
)

var (
	ErrNotFound         = errors.New("labelpage: not_found")
	ErrValidationFailed = errors.New("labelpage: validation_failed")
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

type Service struct {
	db  *gorm.DB
	cfg Config
}

func New(db *gorm.DB, cfg Config) *Service { return &Service{db: db, cfg: cfg} }

type RankType struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	En   string `json:"en,omitempty"`
}

type RankItem struct {
	ID       int64  `json:"id"`
	TypeID   int64  `json:"type_id,omitempty"`
	Name     string `json:"name"`
	Sub      string `json:"sub,omitempty"`
	En       string `json:"en,omitempty"`
	Pic      string `json:"pic,omitempty"`
	PicThumb string `json:"pic_thumb,omitempty"`
	Remarks  string `json:"remarks,omitempty"`
	Hits     int64  `json:"hits,omitempty"`
	URL      string `json:"url,omitempty"`
}

type RankRowGroup struct {
	Type  RankType   `json:"type"`
	Items []RankItem `json:"items,omitempty"`
}

type TypeNode struct {
	ID       int64      `json:"id"`
	En       string     `json:"en,omitempty"`
	Name     string     `json:"name"`
	Children []TypeNode `json:"children,omitempty"`
}

type LabelData struct {
	SiteName   string                    `json:"site_name,omitempty"`
	Lang       string                    `json:"lang,omitempty"`
	RankTypes  []RankType                `json:"rank_types,omitempty"`
	RankNum    int                       `json:"rank_num,omitempty"`
	RankTitle  string                    `json:"rank_title,omitempty"`
	RankRows   map[string][]RankRowGroup `json:"rank_rows,omitempty"`
	Categories []TypeNode                `json:"categories,omitempty"`
	Alternates []LabelAlternate          `json:"alternates,omitempty"`
}

type LabelAlternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

// Rank returns the ranking page data (v11 LabelPageService::rank).
func (s *Service) Rank(ctx context.Context, lang string) (LabelData, error) {
	if err := s.requireLang(lang); err != nil {
		return LabelData{}, err
	}
	types, err := s.topVodTypes(ctx)
	if err != nil {
		return LabelData{}, err
	}
	if len(types) > 6 {
		types = types[:6]
	}
	if len(types) == 0 {
		types = []RankType{{ID: 0, Name: "全站"}}
	}

	num := 6
	rows := map[string][]RankRowGroup{}
	for _, tab := range []struct{ key, order string }{{"week", "hits_week"}, {"month", "hits_month"}, {"all", "hits"}} {
		groups := make([]RankRowGroup, 0, len(types))
		for _, t := range types {
			items, err := s.rankVods(ctx, t.ID, tab.order, num)
			if err != nil {
				return LabelData{}, err
			}
			groups = append(groups, RankRowGroup{Type: t, Items: items})
		}
		rows[tab.key] = groups
	}

	return LabelData{
		SiteName: s.cfg.SiteName, Lang: lang,
		RankTypes: types, RankNum: num, RankTitle: "排行榜", RankRows: rows,
		Alternates: s.alternates("rank"),
	}, nil
}

// Page returns the label page data (v11 LabelPageService::page): the categories
// tree + alternates.
func (s *Service) Page(ctx context.Context, lang, file string) (LabelData, error) {
	if err := s.requireLang(lang); err != nil {
		return LabelData{}, err
	}
	cats, err := s.categoryTree(ctx)
	if err != nil {
		return LabelData{}, err
	}
	return LabelData{SiteName: s.cfg.SiteName, Lang: lang, Categories: cats, Alternates: s.alternates(file)}, nil
}

func (s *Service) topVodTypes(ctx context.Context) ([]RankType, error) {
	var rows []struct {
		ID   uint16 `gorm:"column:id"`
		En   string `gorm:"column:en"`
		Name string `gorm:"column:name"`
	}
	err := visibility.Exclude(s.db.WithContext(ctx).Table("type"), "id", visibility.From(ctx).PublicIDs()).
		Select("id", "en", "name").
		Where("mid = ? AND status = ? AND pid = ?", 1, 1, 0).
		Order("sort ASC").Order("id ASC").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]RankType, 0, len(rows))
	for _, r := range rows {
		out = append(out, RankType{ID: int64(r.ID), En: r.En, Name: r.Name})
	}
	return out, nil
}

func (s *Service) rankVods(ctx context.Context, typeID int64, order string, num int) ([]RankItem, error) {
	q := visibility.Exclude(s.db.WithContext(ctx).Table("vod"), "type_id", visibility.From(ctx).PublicIDs()).Where("status = ? AND recycled_at IS NULL", 1)
	if typeID > 0 {
		q = q.Where("(type_id = ? OR type_id_1 = ?)", typeID, typeID)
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
		Hits     uint32 `gorm:"column:hits"`
	}
	if err := q.Select("id", "type_id", "name", "sub", "en", "pic", "pic_thumb", "remarks", "hits").
		Order(order + " DESC").Order("id DESC").Limit(num).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]RankItem, 0, len(rows))
	for _, r := range rows {
		out = append(out, RankItem{ID: int64(r.ID), TypeID: int64(r.TypeID), Name: r.Name, Sub: r.Sub, En: r.En, Pic: r.Pic, PicThumb: r.PicThumb, Remarks: r.Remarks, Hits: int64(r.Hits), URL: "/vod/" + itoa(r.ID) + ".html"})
	}
	return out, nil
}

func (s *Service) categoryTree(ctx context.Context) ([]TypeNode, error) {
	var rows []struct {
		ID   uint16 `gorm:"column:id"`
		Pid  uint16 `gorm:"column:pid"`
		En   string `gorm:"column:en"`
		Name string `gorm:"column:name"`
	}
	if err := visibility.Exclude(s.db.WithContext(ctx).Table("type"), "id", visibility.From(ctx).PublicIDs()).Select("id", "pid", "en", "name").Where("status = ?", 1).Order("sort ASC").Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	byPid := map[uint16][]TypeNode{}
	for _, r := range rows {
		byPid[r.Pid] = append(byPid[r.Pid], TypeNode{ID: int64(r.ID), En: r.En, Name: r.Name})
	}
	var build func(pid uint16) []TypeNode
	build = func(pid uint16) []TypeNode {
		nodes := byPid[pid]
		for i := range nodes {
			nodes[i].Children = build(uint16(nodes[i].ID))
		}
		return nodes
	}
	return build(0), nil
}

func (s *Service) alternates(file string) []LabelAlternate {
	out := make([]LabelAlternate, 0, len(s.cfg.enabledLangs()))
	for _, alt := range s.cfg.enabledLangs() {
		base := "/label/" + file
		if alt != s.cfg.defaultLang() {
			base = "/" + alt + base
		}
		out = append(out, LabelAlternate{Lang: alt, Href: base})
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
