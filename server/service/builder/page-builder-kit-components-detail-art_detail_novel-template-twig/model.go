package artdetailnoveltemplate

import (
	"fmt"
	"html/template"
)

// Props is the typed v11 component.json "props" schema for art_detail_novel.
// Both fields are pointers so that an explicit false is distinguished from
// "unset": the v11 template uses `p.show_toc is defined ? p.show_toc : true`
// (not `|default`), so a designer can turn a section off while the absent key
// falls back to the default true.
type Props struct {
	// ShowToc toggles the chapter TOC panel; nil means unset (default true).
	ShowToc *bool `json:"show_toc,omitempty"`
	// ShowIntro toggles the intro (简介) panel; nil means unset (default true).
	ShowIntro *bool `json:"show_intro,omitempty"`
}

func boolPtr(v bool) *bool { return &v }

// DefaultProps returns the component.json props defaults (show_toc/show_intro
// true).
func DefaultProps() Props {
	return Props{ShowToc: boolPtr(true), ShowIntro: boolPtr(true)}
}

// Page is one chapter row of obj.art_page_list. The template reads only the
// chapter number and the (optional) chapter title.
type Page struct {
	// Page is the chapter number (p.page).
	Page int `json:"page"`
	// Title is the chapter title; empty renders the fallback "第N章" label.
	Title string `json:"title"`
}

// Art is the v11 obj context for the art (novel) detail page. Only the fields
// template.twig reads are modelled; the URL/date/favourite values are expected
// to be pre-resolved by the SSR/bridge (see the field docs).
type Art struct {
	// ArtID is obj.art_id; 0 means "no article" and renders nothing.
	ArtID int `json:"art_id"`
	// ArtName is obj.art_name (the title).
	ArtName string `json:"art_name"`
	// ArtPic is the raw cover path (obj.art_pic); Resolve passes it to the
	// CoverURL resolver (default: trimmed verbatim).
	ArtPic string `json:"art_pic"`
	// ArtBlurb is obj.art_blurb (may contain HTML/entities); plain-texted for
	// the teaser and the intro panel.
	ArtBlurb string `json:"art_blurb"`
	// ArtContent is obj.art_content — trusted body HTML, emitted verbatim as the
	// 正文 panel when there is no chapter list (v11 `|raw`).
	ArtContent string `json:"art_content"`
	// ArtClass is obj.art_class (comma-separated tags).
	ArtClass string `json:"art_class"`
	// ArtTag is obj.art_tag (comma-separated tags), merged after ArtClass.
	ArtTag string `json:"art_tag"`
	// ArtHits is obj.art_hits (阅读 count).
	ArtHits int64 `json:"art_hits"`
	// ArtUp is obj.art_up (点赞 count).
	ArtUp int64 `json:"art_up"`
	// ArtAuthor is obj.art_author; empty falls back to ArtFrom.
	ArtAuthor string `json:"art_author"`
	// ArtFrom is obj.art_from; used when ArtAuthor is empty.
	ArtFrom string `json:"art_from"`
	// ArtTime is the bridge-resolved `obj.art_time|date('Y-m-d')` (empty when
	// obj.art_time is absent).
	ArtTime string `json:"art_time"`
	// TypeName is obj.type.type_name (trimmed); empty renders no type tag.
	TypeName string `json:"type_name"`
	// TypeURL is the bridge-resolved mac_url_type(obj.type); empty renders the
	// type name as text without a link.
	TypeURL string `json:"type_url"`
	// FavID is the bridge-resolved mac_user_fav_id(obj.art_id, 2); 0 means not
	// favourited.
	FavID int64 `json:"fav_id"`
	// PageList is obj.art_page_list (the chapter list).
	PageList []Page `json:"art_page_list"`
}

// Ads carries the four already-rendered theme_ads includes, in template order.
// Each slot is the escaped HTML of the theme_ads component for that slot (empty
// when the slot is off or not configured) and is emitted verbatim, mirroring
// Twig's safe-Markup capture semantics (same contract as header_decor's
// Banner1HTML).
type Ads struct {
	// Icon1 is theme_ads slot "icon1".
	Icon1 template.HTML `json:"icon1"`
	// All is theme_ads slot "all".
	All template.HTML `json:"all"`
	// ArtW is theme_ads slot "art_w".
	ArtW template.HTML `json:"art_w"`
	// Banner1 is theme_ads slot "banner1".
	Banner1 template.HTML `json:"banner1"`
}

// Resolvers are the optional mac_* bridges. A nil resolver falls back to the
// documented default (see Resolve).
type Resolvers struct {
	// ReadURL resolves mac_url('art/read', {id, page}); nil falls back to
	// DefaultReadURL.
	ReadURL func(id, page int) string
	// CoverURL resolves mac_url_img(art_pic); nil returns the trimmed art_pic.
	CoverURL func(pic string) string
}

// Config is the full render input for art_detail_novel: designer props, the
// resolved obj context, the ad-slot HTML and the optional URL bridges.
type Config struct {
	Props Props `json:"props"`
	Art   Art   `json:"art"`
	Ads   Ads   `json:"ads"`
	// Resolvers are functions and therefore excluded from JSON.
	Resolvers Resolvers `json:"-"`
}

// DefaultReadURL mirrors the v11 artReadLink route: "/art/{id}/{page}" with
// page clamped to >= 1, empty when id < 1. It is a fixed route that does not
// vary with url_rule (app/common/service/legacyapi/LegacyApiSupport.php).
func DefaultReadURL(id, page int) string {
	if id < 1 {
		return ""
	}
	if page < 1 {
		page = 1
	}
	return fmt.Sprintf("/art/%d/%d", id, page)
}
