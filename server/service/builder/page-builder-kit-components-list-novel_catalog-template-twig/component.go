// Package novelcatalog is the Go rendering component for the v11
// page-builder-kit novel_catalog list block (PB53). novel_catalog is the novel
// channel home catalog: a top gradient big-category tab strip, a floating
// filter card (sub-category pills + sort row), an optional search form, an
// optional count line, and a horizontal list of novel book cards. The
// category/sub-category data (mac_top_types / mac_type), the novel rows
// (mac_art), and the shared card/footer partials are injected through Items and
// Resolvers; the tab/pill/sort URL construction (nv_url) and the sort-item
// table are component-owned. See doc.go for scope and W07 gaps.
package novelcatalog

import (
	"fmt"
	"strings"
)

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "novel_catalog"
	Category    = "list"
	Kind        = "list"
)

// DefaultBy values (component.json props.default_by.options).
const (
	ByLevel = "level"
	ByTime  = "time"
	ByHits  = "hits"
	ByScore = "score"
)

// DefaultByValues are the allowed default_by select options.
var DefaultByValues = []string{ByLevel, ByTime, ByHits, ByScore}

// Defaults and bounds (component.json).
const (
	DefaultNum = 20
	NumMin     = 6
	NumMax     = 50
)

// TypeItem is one category/sub-category entry.
type TypeItem struct {
	TypeID   int    `json:"type_id"`
	TypeName string `json:"type_name"`
}

// Filter mirrors the runtime novel_filter (nf.tid / nf.sub / nf.by).
type Filter struct {
	Tid int    `json:"tid"`
	Sub int    `json:"sub"`
	By  string `json:"by"`
}

// Props is the typed component.json "props" schema for novel_catalog.
// ShowSearch/ShowCount are pointers so an explicit false is distinguished from
// "unset" (`is defined` semantics).
type Props struct {
	// Num is the page size (integer, default 20, min 6, max 50; values < 6
	// fall back to 20 at render time).
	Num int `json:"num"`
	// DefaultBy is the default sort (select, default time).
	DefaultBy string `json:"default_by"`
	// ShowSearch toggles the search button/bar; nil means unset (default true).
	ShowSearch *bool `json:"show_search,omitempty"`
	// ShowCount toggles the count line; nil means unset (default true).
	ShowCount *bool `json:"show_count,omitempty"`
}

// BoolPtr returns a pointer to v, for building explicit-false props.
func BoolPtr(v bool) *bool { return &v }

// DefaultProps returns the component.json defaults (num 20, default_by time,
// show_search/show_count unset → true).
func DefaultProps() Props {
	return Props{Num: DefaultNum, DefaultBy: ByTime}
}

// Normalize applies the render-time default chain. num below 6 falls back to
// 20 (the template's `if num < 6 then 20`), default_by defaults to time.
func (p Props) Normalize() Props {
	if p.Num == 0 {
		p.Num = DefaultNum
	}
	if p.Num < NumMin {
		p.Num = DefaultNum
	}
	if p.DefaultBy == "" {
		p.DefaultBy = ByTime
	}
	return p
}

// Validate performs a strict schema check. num is 6..50 and default_by is a
// select value.
func (p Props) Validate() error {
	if p.Num < NumMin || p.Num > NumMax {
		return fmt.Errorf("novel_catalog: num %d out of range [%d,%d]", p.Num, NumMin, NumMax)
	}
	if !containsString(DefaultByValues, p.DefaultBy) {
		return fmt.Errorf("novel_catalog: default_by %q not in %v", p.DefaultBy, DefaultByValues)
	}
	return nil
}

// PropSchema is one component.json props entry.
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Label   string `json:"label,omitempty"`
	Options []any  `json:"options,omitempty"`
	Min     *int   `json:"min,omitempty"`
	Max     *int   `json:"max,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"num":         {Type: "integer", Default: DefaultNum, Min: intPtr(NumMin), Max: intPtr(NumMax), Label: "每页数量"},
		"default_by":  {Type: "select", Default: ByTime, Options: toAny(DefaultByValues), Label: "默认排序"},
		"show_search": {Type: "boolean", Default: true, Label: "显示右上搜索按钮"},
		"show_count":  {Type: "boolean", Default: true, Label: "显示总数统计"},
	}
}

// Meta mirrors the component.json-equivalent definition (novel_catalog uses the
// newer name/description/version form).
type Meta struct {
	ID          string                `json:"id"`
	Name        string                `json:"name"`
	Category    string                `json:"category"`
	Kind        string                `json:"kind"`
	Version     string                `json:"version"`
	Description string                `json:"description"`
	PeerStyles  []string              `json:"peer_styles"`
	Props       map[string]PropSchema `json:"props"`
}

// Component returns the full component.json-equivalent metadata.
func Component() Meta {
	return Meta{
		ID:          ComponentID,
		Name:        "小说书库（沉浸筛选卡片）",
		Category:    Category,
		Kind:        Kind,
		Version:     "1.0.0",
		Description: "小说频道首页书库：顶部渐变大类 Tab + 悬浮筛选卡片（子分类/排序）+ 横排书封简介卡片列表",
		PeerStyles:  []string{"shared/js/nv-cat-cover.js"},
		Props:       Schema(),
	}
}

// sortItem mirrors the template's sort_items table.
type sortItem struct {
	Key   string
	Label string
	Lang  string
}

var sortItems = []sortItem{
	{ByLevel, "推荐", "string_vod_recommend"},
	{ByTime, "最新", "string_zuixin"},
	{ByHits, "热门", "string_hot_dy"},
	{ByScore, "评分", "string_vod_rating_label"},
}

// nvURL mirrors the nv_url macro: appends tid/sub/by as query params.
func nvURL(base string, tid, sub int, by string) string {
	var qs []string
	if tid > 0 {
		qs = append(qs, "tid="+itoa(tid))
	}
	if sub > 0 {
		qs = append(qs, "sub="+itoa(sub))
	}
	if by != "" {
		qs = append(qs, "by="+by)
	}
	if len(qs) == 0 {
		return base
	}
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	return base + sep + strings.Join(qs, "&")
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func toAny(list []string) []any {
	out := make([]any, len(list))
	for i, v := range list {
		out[i] = v
	}
	return out
}

func intPtr(v int) *int { return &v }

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
