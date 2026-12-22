package commentfeed

import (
	"html/template"
	"io"
	"time"
)

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "comment_feed"
	LabelKey    = "admin/themedesign/pb_block_comment_feed"
	Category    = "list"
	Kind        = "list"
	CSSAsset    = "style.css"
	JSAsset     = "script.js"
)

// Defaults (component.json / template fallbacks).
const (
	DefaultNum     = 20
	DefaultPageURL = "comment/index"
)

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"list", "detail", "gbook"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// Reply is one nested reply (vo.sub element).
type Reply struct {
	// Name is comment_name; empty renders nothing before the time/body.
	Name string `json:"name,omitempty"`
	// Time is comment_time (unix seconds); 0 = absent.
	Time int64 `json:"time,omitempty"`
	// Content is comment_content (em-replaced by the EmReplace resolver).
	Content string `json:"content,omitempty"`
}

// Comment is one comment row (mac_comment list element).
type Comment struct {
	// UserID is user_id (avatar resolver input).
	UserID int `json:"user_id,omitempty"`
	// Name is comment_name; empty renders the 匿名 fallback.
	Name string `json:"name,omitempty"`
	// Time is comment_time (unix seconds); 0 = absent.
	Time int64 `json:"time,omitempty"`
	// Content is comment_content (em-replaced by the EmReplace resolver).
	Content string `json:"content,omitempty"`
	// Sub is the nested replies.
	Sub []Reply `json:"sub,omitempty"`
}

// Props is the typed component.json "props" schema for comment_feed. Paging is
// a plain bool defaulted to true by DefaultProps (the v11 `is defined ? : true`
// semantics, materialised by the sanitizer).
type Props struct {
	// Num is the item count; 0 means unset (falls back to Context.Pagesize,
	// then 20).
	Num int `json:"num"`
	// Paging toggles the paging footer (default true).
	Paging bool `json:"paging"`
	// PageURL is the paging target route (default comment/index).
	PageURL string `json:"pageurl"`
}

// DefaultProps returns the component.json defaults (num 20, paging true,
// pageurl comment/index).
func DefaultProps() Props {
	return Props{Num: DefaultNum, Paging: true, PageURL: DefaultPageURL}
}

// Normalize applies the render-time defaults: pageurl defaults to
// comment/index, paging stays as-is (already-defaulted), num stays as-is (the
// resolveNum chain applies the pagesize/20 fallback).
func (p Props) Normalize() Props {
	if p.PageURL == "" {
		p.PageURL = DefaultPageURL
	}
	return p
}

// Validate performs a strict schema check. num has no component.json min/max
// (only a default), and the other props are boolean/string, so any Props is
// valid.
func (Props) Validate() error { return nil }

// PropSchema is one component.json props entry.
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Trait   string `json:"trait,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"num":     {Type: "number", Default: DefaultNum},
		"paging":  {Type: "boolean", Default: true},
		"pageurl": {Type: "string", Default: DefaultPageURL},
	}
}

// ContextSchema mirrors component.json context.
type ContextSchema struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta mirrors the component.json-equivalent definition.
type Meta struct {
	ID         string                `json:"id"`
	LabelKey   string                `json:"label_key"`
	Category   string                `json:"category"`
	Kind       string                `json:"kind"`
	Palette    bool                  `json:"palette"`
	PeerStyles []string              `json:"peer_styles"`
	Assets     map[string]string     `json:"assets"`
	Props      map[string]PropSchema `json:"props"`
	Context    ContextSchema         `json:"context"`
}

// Component returns the full component.json-equivalent metadata.
func Component() Meta {
	return Meta{
		ID:         ComponentID,
		LabelKey:   LabelKey,
		Category:   Category,
		Kind:       Kind,
		Palette:    false,
		PeerStyles: []string{},
		Assets:     map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:      Schema(),
		Context: ContextSchema{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}

// Context mirrors the runtime values the template reads.
type Context struct {
	// Pagesize is comment.pagesize (the num fallback; 0 = unset).
	Pagesize int
	// HomePath is maccms.path (the empty-state CTA url; default "/").
	HomePath string
}

// resolveNum mirrors `p.num|default(comment.pagesize|default(20))`.
func resolveNum(p Props, c Context) int {
	if p.Num > 0 {
		return p.Num
	}
	if c.Pagesize > 0 {
		return c.Pagesize
	}
	return DefaultNum
}

// Resolvers bundles the SSR/shared concerns the template delegates to. A nil
// Resolvers (or a nil field) means "shared data unavailable".
type Resolvers struct {
	// Portrait resolves mac_get_user_portrait(user_id, name) → avatar src.
	Portrait func(userID int, name string) string
	// DateFmt mirrors date('Y-m-d H:i') on a unix timestamp.
	DateFmt func(unix int64) string
	// EmReplace mirrors mac_em_replace(content) → safe HTML.
	EmReplace func(content string) template.HTML
	// Empty renders the shared empty_state partial.
	Empty func(w io.Writer) error
	// Paging renders the shared paging partial.
	Paging func(w io.Writer) error
}

// Config is the full render input for comment_feed.
type Config struct {
	Props     Props      `json:"props"`
	Context   Context    `json:"context"`
	Items     []Comment  `json:"-"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults.
func DefaultConfig() Config {
	return Config{Props: DefaultProps(), Context: Context{HomePath: "/"}}
}

// DateFmtDefault formats a unix timestamp as "2006-01-02 15:04" in UTC,
// mirroring the v11 `|date('Y-m-d H:i')` default (no timezone).
func DateFmtDefault(unix int64) string {
	return time.Unix(unix, 0).UTC().Format("2006-01-02 15:04")
}
