// Package gbooklist is the Go rendering component for the v11
// page-builder-kit gbook_list list block (PB48). gbook_list is the guestbook
// message list: a header (title + count), one item per message (avatar, name,
// relative time, content, optional official reply), an inline empty state, and
// an optional paging footer. The runtime message data (mac_gbook), the paging
// (mac_paging), the avatar URL (mac_url_img) and the relative-time formatter
// (mac_day) are injected through Items, Context and Resolvers; nil seams
// degrade rather than fabricating data. See doc.go for scope and W07 gaps.
package gbooklist

import (
	"fmt"
	"html/template"
	"io"
)

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "gbook_list"
	LabelKey    = "admin/themedesign/pb_block_gbook_list"
	Category    = "list"
	Kind        = "content"
	CSSAsset    = "style.css"
	JSAsset     = "script.js"
)

// Defaults (component.json props / template defaults).
const (
	DefaultPageURL = "gbook/index"
	DefaultNum     = 20
)

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"gbook"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// avatarHues mirror the template's avatar_hues palette.
var avatarHues = []string{"var(--c-accent)", "var(--c-link)", "#ff7f24", "#9c6ade", "#6bcf7f"}

// GbookItem is one guestbook message (mac_gbook list element).
type GbookItem struct {
	// GbookID is g.gbook_id (the li id suffix).
	GbookID int `json:"gbook_id"`
	// UserID is g.user_id (0 = guest).
	UserID int `json:"user_id"`
	// UserPortrait is g.user_portrait.
	UserPortrait string `json:"user_portrait"`
	// GbookName is g.gbook_name (empty renders 访客).
	GbookName string `json:"gbook_name"`
	// GbookTime is g.gbook_time (datetime string).
	GbookTime string `json:"gbook_time"`
	// GbookContent is g.gbook_content.
	GbookContent string `json:"gbook_content"`
	// GbookReply is g.gbook_reply (empty = no reply block).
	GbookReply string `json:"gbook_reply"`
	// GbookReplyTime is g.gbook_reply_time (datetime string; ""/0 = absent).
	GbookReplyTime string `json:"gbook_reply_time"`
}

// Props is the typed component.json "props" schema for gbook_list. HideTitle is
// the runtime-injected props.hide_title override (not in component.json).
type Props struct {
	// Title is the header title; empty renders the default 全部留言.
	Title string `json:"title"`
	// Num is the page size; 0 means unset (falls back to Context.Pagesize,
	// then 20).
	Num int `json:"num"`
	// Paging toggles the paging footer (default true).
	Paging bool `json:"paging"`
	// PageURL is the paging target route (default gbook/index).
	PageURL string `json:"pageurl"`
	// HideTitle hides the header (props.hide_title|default(false)).
	HideTitle bool `json:"hide_title,omitempty"`
}

// DefaultProps returns the component.json defaults (title "", num unset,
// paging true, pageurl gbook/index), mirroring fixtures/default.json (num is
// absent there; the render-time chain resolves it via pagesize then 20).
func DefaultProps() Props {
	return Props{Paging: true, PageURL: DefaultPageURL}
}

// Normalize applies the render-time defaults: pageurl defaults to
// gbook/index. num stays 0 (the resolveNum chain applies pagesize/20).
func (p Props) Normalize() Props {
	if p.PageURL == "" {
		p.PageURL = DefaultPageURL
	}
	return p
}

// Validate performs a strict schema check. num has component.json min 1 / max
// 50: an out-of-range value is a data-loss signal (the sanitizer clamps), so it
// is reported as an error. title/pageurl are free strings and paging is
// boolean.
func (p Props) Validate() error {
	if p.Num != 0 && (p.Num < 1 || p.Num > 50) {
		return fmt.Errorf("gbook_list: num %d out of [1,50]", p.Num)
	}
	return nil
}

// PropSchema is one component.json props entry.
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Trait   string `json:"trait,omitempty"`
	Min     *int   `json:"min,omitempty"`
	Max     *int   `json:"max,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"title":   {Type: "string", Default: "", Trait: "title"},
		"num":     {Type: "number", Min: intPtr(1), Max: intPtr(50), Trait: "count"},
		"paging":  {Type: "boolean", Default: true, Trait: "paging"},
		"pageurl": {Type: "string", Default: DefaultPageURL, Trait: "pageurl"},
	}
}

// ContextSchema mirrors component.json context.
type ContextSchema struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta mirrors the component.json-equivalent definition.
type Meta struct {
	ID            string                `json:"id"`
	LabelKey      string                `json:"label_key"`
	Category      string                `json:"category"`
	Kind          string                `json:"kind"`
	Palette       bool                  `json:"palette"`
	PaletteInject bool                  `json:"palette_inject"`
	PeerStyles    []string              `json:"peer_styles"`
	Assets        map[string]string     `json:"assets"`
	Props         map[string]PropSchema `json:"props"`
	Context       ContextSchema         `json:"context"`
}

// Component returns the full component.json-equivalent metadata.
func Component() Meta {
	return Meta{
		ID:            ComponentID,
		LabelKey:      LabelKey,
		Category:      Category,
		Kind:          Kind,
		Palette:       false,
		PaletteInject: true,
		PeerStyles:    []string{},
		Assets:        map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:         Schema(),
		Context: ContextSchema{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}

// Context mirrors the runtime globals the template reads.
type Context struct {
	// Pagesize is gbook.pagesize (the num fallback; 0 = unset).
	Pagesize int
}

// resolveNum mirrors `props.num|default(gbook.pagesize|default(20))`.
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
	// ImgURL resolves mac_url_img(portrait) → avatar src.
	ImgURL func(portrait string) string
	// DayFmt mirrors mac_day(datetime) → relative-time HTML (already safe).
	DayFmt func(datetime string) template.HTML
	// Paging renders the shared paging partial (mac_paging).
	Paging func(w io.Writer) error
}

// Config is the full render input for gbook_list.
type Config struct {
	Props     Props       `json:"props"`
	Context   Context     `json:"context"`
	Items     []GbookItem `json:"-"`
	Total     int         `json:"-"`
	Resolvers *Resolvers  `json:"-"`
}

// DefaultConfig returns the kit defaults.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}

func intPtr(v int) *int { return &v }
