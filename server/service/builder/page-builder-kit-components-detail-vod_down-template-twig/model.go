package voddown

import (
	"html"
	"regexp"
	"strings"
)

// PlayerInfo mirrors the v11 src.player_info sub-object. It is present on the
// play list (parseSourceList sets show/from to the source flag); the download
// list omits it, so the label falls back from src.player_info.show to src.from
// (see sourceLabel).
type PlayerInfo struct {
	Show string `json:"show"`
	From string `json:"from"`
}

// DownURL is one download resource (u) inside a source: a display name and the
// download URL. Mirrors the v11 parseSourceList episode shape {name, url}
// (LegacyVodApiService::parseSourceList).
type DownURL struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// DownSource is one download source group (src) of obj.vod_down_list. The v11
// shape is {from, urls:[{name,url}]} (player_info is absent for the download
// list and optional in the shared render model).
type DownSource struct {
	PlayerInfo *PlayerInfo `json:"player_info,omitempty"`
	From       string      `json:"from"`
	URLs       []DownURL   `json:"urls"`
}

// Popedom mirrors the v11 popedom context handed to the detail/play page. A
// code <= 1 means the download list is visible; code > 1 renders the gate
// (template: `_popedom.code|default(1) > 1`).
type Popedom struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
}

// Vod mirrors the obj fields the template reads (the v11 detail context).
type Vod struct {
	// DownList is obj.vod_down_list.
	DownList []DownSource `json:"vod_down_list"`
	// Pic is obj.vod_pic (the cover image URL, resolved by mac_url_img).
	Pic string `json:"vod_pic"`
	// Name is obj.vod_name (the cover alt text).
	Name string `json:"vod_name"`
	// Content is obj.vod_content (the long description, HTML).
	Content string `json:"vod_content"`
	// Blurb is obj.vod_blurb (the short description, HTML), the intro fallback
	// when vod_content strips to empty.
	Blurb string `json:"vod_blurb"`
}

// Config is the full render input for vod_down: the designer props plus the
// runtime popedom, the resolved vod context and the bridge values the template
// reads through shared helpers (mac_url_img, mac_lazy_placeholder,
// mac_url_vod_detail).
type Config struct {
	Props   Props
	Popedom Popedom
	Vod     Vod

	// Placeholder is mac_lazy_placeholder() result (the <img src> lazy
	// placeholder). Empty falls back to DefaultPlaceholder.
	Placeholder string
	// DetailURL is mac_url_vod_detail(obj) result, the empty-state "返回详情"
	// CTA target. Empty falls back to DefaultDetailURL ("/").
	DetailURL string
	// ImgURL is mac_url_img: it resolves the cover data-original. nil passes
	// the raw vod_pic through unchanged (the SSR/bridge resolves it).
	ImgURL func(string) string
}

// DefaultConfig returns the kit defaults: default props (show_intro true), a
// bare popedom (code 0, allowed), an empty vod, the default lazy placeholder,
// the default detail URL and a nil ImgURL.
func DefaultConfig() Config {
	return Config{
		Props:       DefaultProps(),
		Popedom:     Popedom{},
		Vod:         Vod{},
		Placeholder: DefaultPlaceholder,
		DetailURL:   DefaultDetailURL,
		ImgURL:      nil,
	}
}

// sourceLabel mirrors the template's source-label derivation:
//
//	{% set src_label = src.player_info.show|default(src.from|default('')) %}
//	{% set src_label_lang = src_label ? '' : 'string_play_xl' %}
//	{% set src_label = src_label|default('线路', true) %}
//
// It returns the visible label and the data-lang key ("" when the label is the
// source's own name).
func sourceLabel(src DownSource) (label, lang string) {
	label = ""
	if src.PlayerInfo != nil {
		label = src.PlayerInfo.Show
	}
	if label == "" {
		label = src.From
	}
	if label == "" {
		return srcLabelFallback, srcLabelLang
	}
	return label, ""
}

// urlName mirrors the template's download-name derivation:
//
//	{% set u_name = u.name|default('') %}
//	{% set u_name_lang = u_name ? '' : 'vod_down_resource_default' %}
//	{% set u_name = u_name|default('资源', true) %}
//
// It returns the visible name, the data-lang key and the raw name (the
// title attribute, which the template emits as the raw u.name, empty when
// absent).
func urlName(u DownURL) (name, lang, raw string) {
	if u.Name == "" {
		return urlNameFallback, urlNameLang, ""
	}
	return u.Name, "", u.Name
}

// urlHref mirrors the template's `u.url|default('#')`: an empty download URL
// renders as href="#".
func urlHref(u DownURL) string {
	if u.URL == "" {
		return "#"
	}
	return u.URL
}

// resolveImg mirrors mac_url_img at the component boundary: a non-nil ImgURL
// resolves the value (the SSR/bridge supplies the production normalisation);
// nil passes the raw value through unchanged (mirroring header_decor's
// ResolveImageSrc split of shared helpers).
func resolveImg(img string, fn func(string) string) string {
	if fn != nil {
		return fn(img)
	}
	return img
}

// introBody mirrors the template's plot derivation:
//
//	{% set plot_txt = obj.vod_content|default('')|plain_text
//	    ?: obj.vod_blurb|default('')|plain_text %}
//	{{ plot_txt|slice(0, 280) }}{% if plot_txt|length > 280 %}…{% endif %}
func introBody(v Vod) string {
	txt := plainText(v.Content)
	if txt == "" {
		txt = plainText(v.Blurb)
	}
	return truncateRunes(txt, IntroLimit)
}

// truncateRunes mirrors Twig `slice(0, limit)` (needs_charset, multibyte) plus
// the `length > limit` ellipsis: the result is at most limit runes, suffixed
// with "…" when the source was longer.
func truncateRunes(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit]) + "…"
}

// tagPattern mirrors DisplayText::plain's tag/comment strip regex
// `#<!--.*?-->|</?[a-zA-Z][a-zA-Z0-9-]*(?:\s[^<>]*)?/?>#s`. It matches HTML
// comments and open/close tags whose name starts with an ASCII letter, so
// book-title angle brackets such as `<速度与激情>` are preserved (the
// `[a-zA-Z]` first char).
var tagPattern = regexp.MustCompile(`(?s)<!--.*?-->|</?[a-zA-Z][a-zA-Z0-9-]*(?:\s[^<>]*)?/?>`)

// wsPattern collapses ASCII whitespace runs after the two v11 explicit
// replacements (NBSP U+00A0, ideographic space U+3000).
var wsPattern = regexp.MustCompile(`[ \t\r\n\f\v]+`)

// plainText mirrors v11 DisplayText::plain(): up to three rounds of HTML entity
// decoding, strip comments/tags (replaced with a space), replace NBSP and the
// ideographic space with a plain space, collapse whitespace runs and trim.
// html.UnescapeString decodes the HTML5 entity set plus numeric character
// references, the Go equivalent of html_entity_decode(…, ENT_QUOTES |
// ENT_HTML5, 'UTF-8').
func plainText(s string) string {
	if s == "" {
		return ""
	}
	str := s
	for i := 0; i < 3; i++ {
		decoded := html.UnescapeString(str)
		if decoded == str {
			break
		}
		str = decoded
	}
	str = tagPattern.ReplaceAllString(str, " ")
	str = strings.ReplaceAll(str, "\u00a0", " ")
	str = strings.ReplaceAll(str, "\u3000", " ")
	str = wsPattern.ReplaceAllString(str, " ")
	return strings.TrimSpace(str)
}
