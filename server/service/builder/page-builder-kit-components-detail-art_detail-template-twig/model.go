package artdetailtemplate

import (
	"fmt"
	"html/template"
)

// Page is one chapter row of obj.art_page_list. The template reads only the
// chapter number and the (optional) chapter title.
type Page struct {
	// Page is the chapter number (p.page).
	Page int `json:"page"`
	// Title is the chapter title; empty renders the fallback "第N章" label.
	Title string `json:"title"`
}

// Art is the v11 obj context for the article detail page. Only the fields
// template.twig reads are modelled; the URL/date/favourite/like/type-cover
// values are expected to be pre-resolved by the SSR/bridge (see the field docs
// and Resolvers).
type Art struct {
	// ArtID is obj.art_id; 0 means "no article" and renders nothing.
	ArtID int `json:"art_id"`
	// TypeID is obj.type_id, the input to mac_type_cover (the TypeCover
	// resolver). 0 means "no category".
	TypeID int `json:"type_id"`
	// ArtName is obj.art_name (the title).
	ArtName string `json:"art_name"`
	// ArtPic is the raw cover path (obj.art_pic); Resolve trims it and passes it
	// to the CoverURL resolver (default: trimmed verbatim).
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
	// ArtHits is obj.art_hits (阅读 count); the hits stat renders only when
	// non-zero.
	ArtHits int64 `json:"art_hits"`
	// ArtRemarks is obj.art_remarks; rendered as a hero-meta span via the
	// chapter_remarks shared partial (chapter-count remarks get a data-lang
	// key, other remarks render verbatim).
	ArtRemarks string `json:"art_remarks"`
	// ArtAuthor is obj.art_author; empty falls back to ArtFrom.
	ArtAuthor string `json:"art_author"`
	// ArtFrom is obj.art_from; used when ArtAuthor is empty.
	ArtFrom string `json:"art_from"`
	// ArtTime is the bridge-resolved `obj.art_time ? mac_day(obj.art_time)|
	// striptags : ''` label (empty when obj.art_time is absent).
	ArtTime string `json:"art_time"`
	// TypeName is obj.type.type_name (trimmed); empty renders no type tag.
	TypeName string `json:"type_name"`
	// TypeURL is the bridge-resolved mac_url_type(obj.type); empty renders the
	// type name as text without a link.
	TypeURL string `json:"type_url"`
	// FavID is the bridge-resolved mac_user_fav_id(obj.art_id, 2); 0 means not
	// favourited.
	FavID int64 `json:"fav_id"`
	// LikeID is the bridge-resolved mac_user_like_id(obj.art_id, 2); 0 means not
	// liked.
	LikeID int64 `json:"like_id"`
	// LikeCount is the bridge-resolved mac_content_like_count(obj.art_id, 2).
	LikeCount int64 `json:"like_count"`
	// PageList is obj.art_page_list (the chapter list).
	PageList []Page `json:"art_page_list"`
}

// Ads carries the four already-rendered theme_ads includes, in template order.
// Each slot is the escaped HTML of the theme_ads component for that slot (empty
// when the slot is off or not configured) and is emitted verbatim, mirroring
// Twig's safe-Markup capture semantics (same contract as the art_detail_novel
// and header_decor components).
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

// TypeCover is the resolved category cover classification (v11
// TypeCover::forType / mac_type_cover). Only the two fields the template reads
// are modelled: the template sets the cover card from `orient` and the ratio
// from `ratio`, and pins ratio_w/ratio_h to 0, so the w/h sides are irrelevant
// to art_detail's render.
type TypeCover struct {
	// Ratio is the ratio token ("16-9", "3-4", or a normalized custom "w-h").
	Ratio string `json:"ratio"`
	// Orient is "h" (landscape) or "v" (portrait, incl. 1-1).
	Orient string `json:"orient"`
}

// Orient values (v11 TypeCover::orientFromWh: w > h -> h, otherwise v).
const (
	OrientHorizontal = "h"
	OrientVertical   = "v"
)

// Crumb is the breadcrumb/site context. It carries the three fixed links and
// the module label the art_detail template reads from maccms.path /
// mac_url('art/index') / mac_module_label(2) plus the component-asset base
// (maccms.path_tpl) used by the play button's channel-art icon.
type Crumb struct {
	// HomeURL is maccms.path (the breadcrumb home href); empty defaults to "/".
	HomeURL string `json:"home_url,omitempty"`
	// ArtIndexURL is mac_url('art/index'); empty defaults to "/art".
	ArtIndexURL string `json:"art_index_url,omitempty"`
	// ModuleName is mac_module_label(2).name; empty defaults to "小说".
	ModuleName string `json:"module_name,omitempty"`
	// ModuleLang is mac_module_label(2).lang; empty defaults to "string_art".
	ModuleLang string `json:"module_lang,omitempty"`
	// PathTpl is maccms.path_tpl (the component asset base prefix); empty
	// defaults to "" (relative asset path).
	PathTpl string `json:"path_tpl,omitempty"`
}

// Resolvers are the optional mac_* bridges. A nil resolver falls back to the
// documented default (see Resolve). They are the SSR/theme-layer concerns this
// component does not own; they are not part of the JSON contract.
type Resolvers struct {
	// ReadURL resolves mac_url('art/read', {id, page}); nil falls back to
	// DefaultReadURL.
	ReadURL func(id, page int) string
	// CoverURL resolves mac_url_img(art_pic); nil returns the trimmed art_pic.
	CoverURL func(pic string) string
	// TypeCover resolves mac_type_cover(obj.type_id); nil (or a nil result)
	// means "no category cover configured" and the block follows its own
	// card/ratio props.
	TypeCover func(typeID int) *TypeCover
}

// Config is the full render input for art_detail: designer props, the resolved
// obj context, the ad-slot HTML, the breadcrumb/site context and the optional
// URL/type-cover bridges.
type Config struct {
	Props Props `json:"props"`
	Art   Art   `json:"art"`
	Ads   Ads   `json:"ads"`
	Crumb Crumb `json:"crumb"`
	// Resolvers are functions and therefore excluded from JSON.
	Resolvers Resolvers `json:"-"`
}

// URL defaults, mirroring the v11 fixed routes (V10UrlBuilder FIXED map + the
// artReadLink bridge) — they do not vary with url_rule.
const (
	// DefaultHomeURL is the breadcrumb home href when Crumb.HomeURL is empty.
	DefaultHomeURL = "/"
	// DefaultArtIndexURL is mac_url('art/index') (V10UrlBuilder FIXED:
	// 'art/index' => '/art').
	DefaultArtIndexURL = "/art"
	// DefaultModuleName is mac_module_label(2).name for the art module.
	DefaultModuleName = "小说"
	// DefaultModuleLang is mac_module_label(2).lang for the art module.
	DefaultModuleLang = "string_art"
	// IconAssetPath is the channel-art.svg path relative to maccms.path_tpl,
	// matching component_icon.twig's mode=img src.
	IconAssetPath = "page-builder-components/art_detail/icons/channel-art.svg"
)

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
