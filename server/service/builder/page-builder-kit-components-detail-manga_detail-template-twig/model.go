package mangadetail

import (
	"fmt"
	"html/template"
	"strings"
)

// Props is the typed manga_detail props. The two show_* fields are pointers so
// an explicit false is distinguished from "unset": the v11 template uses
// `p.show_chapters is defined ? p.show_chapters : true` (not `|default`), so a
// designer can turn a toggle off while the absent key falls back to the default.
//
// card/ratio are plain strings with the scaffold defaults applied by
// DefaultProps (v11 PageBuilderKitScaffoldDefaults merges card=poster-v and
// ratio=3-4 before the template runs; the "card is not defined" branch of the
// template is defensive and only taken when a caller supplies a bare props map).
type Props struct {
	// ShowChapters toggles the 章节 (chapter) panel; nil means unset (default
	// true).
	ShowChapters *bool `json:"show_chapters,omitempty"`
	// ShowIntro toggles the 简介 (intro) panel; nil means unset (default true).
	ShowIntro *bool `json:"show_intro,omitempty"`
	// Card is the cover frame: poster-h|poster-v (default poster-v).
	Card string `json:"card,omitempty"`
	// Ratio is the cover-ratio token (default "3-4" via the scaffold; the
	// component.json designer default is "default" — see SchemaRatioDefault).
	Ratio string `json:"ratio,omitempty"`
}

// boolPtr returns a pointer to v, for building explicit-false props.
func boolPtr(v bool) *bool { return &v }

// DefaultProps returns the scaffold defaults, mirroring v11
// PageBuilderKitScaffoldDefaults::map()['manga_detail']: show_chapters and
// show_intro true, card poster-v, ratio "3-4". These are the effective runtime
// defaults (distinct from the component.json designer defaults, where ratio is
// "default").
func DefaultProps() Props {
	return Props{
		ShowChapters: boolPtr(true),
		ShowIntro:    boolPtr(true),
		Card:         CardPosterV,
		Ratio:        DefaultRatio,
	}
}

// Normalize applies the render-time defaults, mirroring the v11 template's
// `p.show_chapters is defined ? ... : true` chain plus the `{% elseif p.card is
// not defined %}` merge: nil show_* becomes true; a blank card becomes
// poster-v AND (only when the card key itself was absent) a blank ratio
// becomes "3-4". When card is present but ratio is absent, ratio stays empty so
// the cover macros resolve it to their own "default" — exactly like the v11
// template, which leaves p.ratio untouched in that branch. An unknown card
// value is left for Validate to reject (Render does not silently coerce enums).
// It never mutates the input.
func (p Props) Normalize() Props {
	out := p
	if out.ShowChapters == nil {
		out.ShowChapters = boolPtr(true)
	}
	if out.ShowIntro == nil {
		out.ShowIntro = boolPtr(true)
	}
	out.Card = strings.TrimSpace(out.Card)
	out.Ratio = strings.TrimSpace(out.Ratio)
	if out.Card == "" {
		// v11 `{% elseif p.card is not defined %}`: card defaults to poster-v
		// and ratio to `p.ratio|default('3-4')`.
		out.Card = CardPosterV
		if out.Ratio == "" {
			out.Ratio = DefaultRatio
		}
	}
	return out
}

// Validate performs a strict schema check on the designer-facing props: card
// must be one of the enum values. ratio is a free-form cover-ratio token (no
// enum), and show_chapters/show_intro are booleans (nothing to reject).
func (p Props) Validate() error {
	if p.Card != "" && p.Card != CardPosterH && p.Card != CardPosterV {
		return fmt.Errorf("props.card: %q not in %v", p.Card, CardValues)
	}
	return nil
}

// Manga is the current manga detail object (obj.*) the template reads. It is
// the minimal resolved view the component needs; the SSR layer populates it
// from the manga aggregate (main row + manga_chapter rows + type row).
type Manga struct {
	// ID is obj.manga_id. 0 means "no manga": Render emits nothing (the v11
	// `{% if obj.manga_id|default(0) %}` guard).
	ID int64 `json:"id,omitempty"`
	// TypeID is obj.type_id (used by mac_type_cover).
	TypeID int `json:"type_id,omitempty"`
	// Pic is obj.manga_pic (the cover path, resolved by the ImgURL resolver).
	Pic string `json:"pic,omitempty"`
	// Name is obj.manga_name (the <h1> title and img alt).
	Name string `json:"name,omitempty"`
	// Blurb is obj.manga_blurb (short description; plain_text fallback for the
	// hero intro line).
	Blurb string `json:"blurb,omitempty"`
	// Content is obj.manga_content (raw HTML shown verbatim in the 简介 panel).
	Content string `json:"content,omitempty"`
	// Class is obj.manga_class (comma-separated extended class tags).
	Class string `json:"class,omitempty"`
	// Tag is obj.manga_tag (comma-separated tags; merged into Class by
	// mac_txt_merge).
	Tag string `json:"tag,omitempty"`
	// TypeName is obj.type.type_name (raw; trimmed for the type tag, raw for
	// the breadcrumb link text).
	TypeName string `json:"type_name,omitempty"`
	// Hits is obj.manga_hits (the 阅读 stat value; 0 = absent).
	Hits int64 `json:"hits,omitempty"`
	// HitsWeek is obj.manga_hits_week (the 周榜 stat value; 0 = absent).
	HitsWeek int64 `json:"hits_week,omitempty"`
	// Author is obj.manga_author (the hero meta author).
	Author string `json:"author,omitempty"`
	// Remarks is obj.manga_remarks (the hero meta remarks, rendered via the
	// chapter_remarks shared fragment for 共N话/更新至N话/连载至N话).
	Remarks string `json:"remarks,omitempty"`
	// Time is obj.manga_time (unix ts:updated_at); 0 = unset. Shown as the
	// "更新 Y-m-d" meta, preferred over TimeAdd.
	Time int64 `json:"time,omitempty"`
	// TimeAdd is obj.manga_time_add (unix ts:created_at); 0 = unset.
	TimeAdd int64 `json:"time_add,omitempty"`
	// PageList is obj.manga_page_list, ordered by sid (the v11 map keys are
	// 1..N in insertion order; a slice preserves that order).
	PageList []Group `json:"page_list,omitempty"`
}

// Group is one manga_page_list entry (a source/line group), keyed by sid.
type Group struct {
	// SID is the source line id (data-sid).
	SID int `json:"sid,omitempty"`
	// From is group.from (the raw source flag).
	From string `json:"from,omitempty"`
	// FromName is group.from_name (the resolved display name; the template
	// falls back to From when it is empty).
	FromName string `json:"from_name,omitempty"`
	// Episodes is group.urls, ordered by nid.
	Episodes []Episode `json:"episodes,omitempty"`
}

// Episode is one group.urls entry ({name, nid}).
type Episode struct {
	// NID is the episode number (data-nid).
	NID int `json:"nid,omitempty"`
	// Name is the chapter title; empty falls back to the nid.
	Name string `json:"name,omitempty"`
}

// ModuleLabel is the resolved mac_module_label(12) result: the manga module
// entry text and its i18n key (empty when the admin renamed the module, so the
// breadcrumb link drops its data-lang).
type ModuleLabel struct {
	Name string `json:"name"`
	Lang string `json:"lang"`
}

// Ads carries the already-rendered theme_ads slot HTML the template includes
// verbatim (v11 `{% include "page-builder-components/theme_ads/template.twig"
// with {props:{slot:'icon1'|'all'|'banner1'}} %}`). Each field is trusted,
// contextually-escaped markup produced by the theme_ads component's own render;
// empty/whitespace means the slot is off or unconfigured.
type Ads struct {
	Icon1   template.HTML
	All     template.HTML
	Banner1 template.HTML
}

// Resolvers bundles the shared/SSR concerns the template delegates to (the v11
// mac_* helpers). A nil Resolvers (or a nil field) means "shared data
// unavailable", in which case the component degrades exactly as the v11
// template does with empty data: no cover override, the raw image path, and the
// kit-default play URL.
type Resolvers struct {
	// Cover resolves the subject's category cover (v11 mac_type_cover). nil =
	// use the card/ratio props.
	Cover func(typeID int) *TypeCover
	// ImgURL resolves a cover path to a full URL (v11 mac_url_img). nil =
	// return the trimmed value unchanged.
	ImgURL func(string) string
	// PlayURL resolves the manga chapter play URL for a (sid, nid) pair (v11
	// mac_url_manga_play(obj, {sid,nid})). nil = use DefaultPlayURL.
	PlayURL func(sid, nid int) string
}

// Config is the full render input for manga_detail: the designer props, the
// current manga object, the resolved breadcrumb/context values (home path,
// manga index URL, type URL, module label), the resolved user-interaction
// values (fav/like ids, like count), the theme asset base (path_tpl), the
// pre-rendered ad slots and the shared resolvers.
type Config struct {
	Props Props `json:"props"`
	Manga Manga `json:"manga"`

	// HomePath is maccms.path (the home breadcrumb href); empty -> "/".
	HomePath string `json:"home_path,omitempty"`
	// MangaIndexURL is mac_url('manga/index') (the module breadcrumb href);
	// empty -> "/manga".
	MangaIndexURL string `json:"manga_index_url,omitempty"`
	// TypeURL is mac_url_type(obj.type) (the type breadcrumb/tag href).
	TypeURL string `json:"type_url,omitempty"`
	// ModuleLabel is mac_module_label(12); empty Name+Lang -> {"漫画",
	// "string_manga"}.
	ModuleLabel ModuleLabel `json:"module_label,omitempty"`
	// FavID is mac_user_fav_id(manga_id, 12); 0 = not favorited.
	FavID int `json:"fav_id,omitempty"`
	// LikeID is mac_user_like_id(manga_id, 12); 0 = not liked.
	LikeID int `json:"like_id,omitempty"`
	// LikeCount is mac_content_like_count(manga_id, 12).
	LikeCount int64 `json:"like_count,omitempty"`
	// PathTpl is maccms.path_tpl (the theme asset base for the play icon);
	// empty -> "/".
	PathTpl string `json:"path_tpl,omitempty"`

	// Resolvers are the shared mac_* helpers; nil fields use kit defaults.
	Resolvers *Resolvers `json:"-"`
	// Ads are the pre-rendered theme_ads slots.
	Ads Ads `json:"ads"`
}

// DefaultConfig returns the kit defaults: the scaffold props, a bare manga
// (id 0), the default breadcrumb routes, the default module label and path_tpl.
func DefaultConfig() Config {
	return Config{
		Props:         DefaultProps(),
		HomePath:      "/",
		MangaIndexURL: "/manga",
		ModuleLabel:   ModuleLabel{Name: "漫画", Lang: "string_manga"},
		PathTpl:       "/",
	}
}

// DefaultPlayURL mirrors the v11 mac_url_manga_play result for a manga id and a
// (sid, nid) pair under the default url_rule: "/manga/{id}/{sid}/{nid}.html"
// with sid/nid clamped to >= 1 (v11 ConfigService default for `manga_chapter`
// is `/manga/{id}/{sid}/{nid}.html`, and the same rule lives in
// server/service/ssr/urlrule/service.go). The SSR layer overrides this through
// Resolvers.PlayURL when url_rule/alias resolution differs.
func DefaultPlayURL(id int64, sid, nid int) string {
	if sid < 1 {
		sid = 1
	}
	if nid < 1 {
		nid = 1
	}
	return fmt.Sprintf("/manga/%d/%d/%d.html", id, sid, nid)
}
