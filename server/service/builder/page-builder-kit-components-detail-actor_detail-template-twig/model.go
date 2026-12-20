package actordetail

import (
	"fmt"
	"io"
	"strings"
)

// Props is the typed v11 component.json "props" schema for actor_detail.
// ShowIntro is a pointer so that an explicit false is distinguished from
// "unset": the v11 template uses `p.show_intro is defined ? p.show_intro : true`
// (not `|default`), so a designer can turn the intro off while the absent key
// falls back to the default true. num/vod_title/vod_title_lang use the
// template's `|default` chain (0/empty falls back to the default).
type Props struct {
	// ShowIntro toggles the 介绍 panel; nil means unset (default true).
	ShowIntro *bool `json:"show_intro,omitempty"`
	// Num is the related-vod count (the mac_vod limit); 0 means unset and
	// falls back to 12. The [4,48] bound is the sanitizer's contract (Validate).
	Num int `json:"num,omitempty"`
	// VodTitle is the vod panel title; empty falls back to "相关推荐".
	VodTitle string `json:"vod_title,omitempty"`
	// VodTitleLang is the vod panel title i18n key; empty falls back to
	// "string_xgtj".
	VodTitleLang string `json:"vod_title_lang,omitempty"`
}

// boolPtr returns a pointer to v, for building explicit-false props.
func boolPtr(v bool) *bool { return &v }

// DefaultVodTitle is the effective default vod panel title, mirroring the
// template's `p.vod_title|default('相关推荐')` (the component.json designer
// default is the empty string — see SchemaVodTitleDefault).
const DefaultVodTitle = "相关推荐"

// DefaultProps returns the effective runtime defaults, mirroring the template's
// `|default` chain: show_intro true, num 12, vod_title "相关推荐",
// vod_title_lang "string_xgtj". These are distinct from the component.json
// designer default for vod_title (the empty string), which is what Schema()
// reports.
func DefaultProps() Props {
	return Props{
		ShowIntro:    boolPtr(true),
		Num:          NumDefault,
		VodTitle:     DefaultVodTitle,
		VodTitleLang: DefaultVodTitleLang,
	}
}

// Normalize applies the render-time defaults, mirroring the v11 template's
// `is defined ? : ` / `|default` chain: a nil show_intro becomes true, a
// non-positive num becomes 12, a blank vod_title becomes "相关推荐", and a
// blank vod_title_lang becomes "string_xgtj". It never mutates the input.
func (p Props) Normalize() Props {
	out := p
	if out.ShowIntro == nil {
		out.ShowIntro = boolPtr(true)
	}
	if out.Num < 1 {
		out.Num = NumDefault
	}
	out.VodTitle = strings.TrimSpace(out.VodTitle)
	if out.VodTitle == "" {
		out.VodTitle = DefaultVodTitle
	}
	out.VodTitleLang = strings.TrimSpace(out.VodTitleLang)
	if out.VodTitleLang == "" {
		out.VodTitleLang = DefaultVodTitleLang
	}
	return out
}

// Validate performs a strict schema check on the designer-facing props. It
// mirrors the drop conditions of the v11 props sanitizer for num: a number
// below NumMin or above NumMax is dropped by the sanitizer (a data-loss
// signal), so it is reported as an error rather than silently clamped. Unset
// (0) num is valid here — the default chain applies 12 at render time, exactly
// like the template's `|default` chain.
func (p Props) Validate() error {
	if p.Num < 0 {
		return fmt.Errorf("actor_detail: num must be >= 0, got %d", p.Num)
	}
	if p.Num > 0 && (p.Num < NumMin || p.Num > NumMax) {
		return fmt.Errorf("actor_detail: num %d out of range [%d,%d]", p.Num, NumMin, NumMax)
	}
	return nil
}

// Actor is the current actor detail object (obj.*) the template reads. Only the
// fields template.twig reads are modelled; the cover URL is expected to be
// resolved by the SSR/bridge (mac_url_img) through Resolvers.ImgURL.
type Actor struct {
	// ID is obj.actor_id; 0 means "no actor": Render emits nothing (the v11
	// `{% if obj.actor_id|default(0) %}` guard).
	ID int64 `json:"id,omitempty"`
	// Pic is obj.actor_pic (the raw avatar path; resolved by mac_url_img).
	Pic string `json:"pic,omitempty"`
	// Name is obj.actor_name (the <h1> title, img alt and breadcrumb text).
	Name string `json:"name,omitempty"`
	// Area is obj.actor_area (地区 meta row).
	Area string `json:"area,omitempty"`
	// Sex is obj.actor_sex (性别 meta row).
	Sex string `json:"sex,omitempty"`
	// Birthday is obj.actor_birthday (生日 meta row).
	Birthday string `json:"birthday,omitempty"`
	// Height is obj.actor_height (身高 meta row).
	Height string `json:"height,omitempty"`
	// Works is obj.actor_works (代表作 meta row).
	Works string `json:"works,omitempty"`
	// Content is obj.actor_content — trusted body HTML, emitted verbatim in the
	// 介绍 panel (v11 `|raw`).
	Content string `json:"content,omitempty"`
}

// Item is one already-fetched related-vod row (mac_vod(...).list element)
// passed opaquely to the card renderer. The component never reads row fields —
// the shared vod_card component does — so the concrete row type is owned by
// that card component and passed through here as-is.
type Item = any

// CardRenderer renders one related-vod card via the shared vod_card partial
// (page-builder-kit/shared/vod_card.twig in v11). It must write already-escaped
// HTML; actor_detail injects the result verbatim inside the grid.
type CardRenderer func(w io.Writer, item Item) error

// Resolvers bundles the SSR/shared concerns the template delegates to (the v11
// mac_* helpers and the shared vod_card partial). A nil Resolvers (or a nil
// field) means "shared data unavailable", in which case the component degrades
// exactly as the v11 template does with empty data: the raw image path, no card
// content, and the default i18n key resolution.
type Resolvers struct {
	// ImgURL resolves a cover path to a full URL (v11 mac_url_img). nil =
	// return the trimmed value unchanged.
	ImgURL func(string) string
	// Card renders one vod card (v11 shared vod_card partial). nil = render
	// empty grid items.
	Card CardRenderer
	// I18nKey resolves mac_i18n_key(text, key) (v11 PageBuilderMacBridge).
	// nil = use DefaultI18nKey.
	I18nKey func(text, key string) string
}

// Config is the full render input for actor_detail: the designer props, the
// current actor object, the resolved breadcrumb/context values (home path,
// actor index URL), the already-fetched related-vod items and the shared
// resolvers.
type Config struct {
	Props Props `json:"props"`
	Actor Actor `json:"actor"`

	// HomePath is maccms.path (the home breadcrumb href); empty -> "/".
	HomePath string `json:"home_path,omitempty"`
	// ActorIndexURL is mac_url('actor/index') (the 明星 breadcrumb href);
	// empty -> "/actor".
	ActorIndexURL string `json:"actor_index_url,omitempty"`
	// Items is mac_vod({num, actor, order:'desc', by:'time'}).list, already
	// fetched and limited to num by the SSR layer.
	Items []Item `json:"-"`
	// Resolvers are the shared mac_* helpers and the vod card renderer.
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults: the effective props, a bare actor
// (id 0) and the default breadcrumb routes.
func DefaultConfig() Config {
	return Config{
		Props:         DefaultProps(),
		HomePath:      "/",
		ActorIndexURL: "/actor",
	}
}
