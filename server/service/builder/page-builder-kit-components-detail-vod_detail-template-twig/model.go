package voddetailtemplate

import (
	"html"
	"regexp"
	"strings"
	"unicode"
)

// Context mirrors the runtime content object (obj.*) and request (param.*) the
// v11 template reads. It is self-contained: the SSR/theme bridge flattens
// obj.type.type_name into TypeName, so this package imports no domain model.
// Fields carry the v11 `obj.*` / `param.*` name in their JSON tag.
type Context struct {
	// VodID is obj.vod_id, the render guard (context.requires "obj.vod_id").
	VodID int `json:"vod_id"`
	// VodName is obj.vod_name (the title).
	VodName string `json:"vod_name"`
	// VodPic is obj.vod_pic (the cover path, resolved by ImgURL).
	VodPic string `json:"vod_pic"`
	// VodBlurb is obj.vod_blurb (raw; may contain HTML/entities).
	VodBlurb string `json:"vod_blurb"`
	// VodContent is obj.vod_content (raw; its plain-text form is the intro
	// fallback and its raw non-emptiness toggles the 剧情简介 panel).
	VodContent string `json:"vod_content"`
	// VodClass is obj.vod_class (comma-separated category names).
	VodClass string `json:"vod_class"`
	// VodTag is obj.vod_tag (comma-separated tags).
	VodTag string `json:"vod_tag"`
	// TypeID is obj.type_id (used by mac_type_cover).
	TypeID int `json:"type_id"`
	// TypeName is obj.type.type_name (the flattened category name; the
	// breadcrumb uses it raw, the title tag uses it trimmed).
	TypeName string `json:"type_name"`
	// VodHits is obj.vod_hits (the 播放 stat).
	VodHits int64 `json:"vod_hits"`
	// VodHitsWeek is obj.vod_hits_week (the 周榜 stat).
	VodHitsWeek int64 `json:"vod_hits_week"`
	// VodArea is obj.vod_area.
	VodArea string `json:"vod_area"`
	// VodLang is obj.vod_lang.
	VodLang string `json:"vod_lang"`
	// VodRemarks is obj.vod_remarks (rendered via episode_remarks).
	VodRemarks string `json:"vod_remarks"`
	// VodTime is obj.vod_time (unix seconds; the updated date, preferred over
	// VodTimeAdd). 0 = unset.
	VodTime int64 `json:"vod_time"`
	// VodTimeAdd is obj.vod_time_add (unix seconds; the updated date fallback).
	VodTimeAdd int64 `json:"vod_time_add"`

	// Mid is maccms.mid (the current module id, e.g. 1 vod); the comment module
	// id fallback chain is comment_mid -> maccms.mid -> 1.
	Mid int `json:"mid"`

	// ParamSID is param.sid (the current play source id, for the is-cur marker).
	ParamSID int `json:"param_sid"`
	// ParamNID is param.nid (the current episode id, for the is-cur marker).
	ParamNID int `json:"param_nid"`
}

// Episode is one episode entry inside an EpisodeGroup.URLs list (v11
// group.urls[nid] = {url, name}).
type Episode struct {
	// NID is the episode id (the urls map key).
	NID int `json:"nid"`
	// Name is the episode link text.
	Name string `json:"name"`
	// URL is the pre-resolved download URL (ep.url). It is only read for the
	// "down" list; the "play" list resolves its href via PlayURLFor instead.
	URL string `json:"url,omitempty"`
}

// EpisodeGroup is one vod_play_list / vod_down_list source group (v11
// groups[sid] = {from, from_name, note, urls}).
type EpisodeGroup struct {
	// SID is the source id (the groups map key).
	SID int `json:"sid"`
	// From is the source code (the group title fallback).
	From string `json:"from"`
	// FromName is the source display name (preferred group title).
	FromName string `json:"from_name"`
	// Note is the source note (appended to the group title).
	Note string `json:"note"`
	// URLs is the ordered episode list.
	URLs []Episode `json:"urls"`
}

// TypeCover is the resolved category cover classification (v11 TypeCover /
// mac_type_cover). See CoverResolver.
type TypeCover struct {
	// Ratio is the ratio token ("16-9", "3-4", or a normalized custom "w-h").
	Ratio string
	// W / H are the parsed ratio sides.
	W int
	H int
	// Orient is "h" (landscape, w > h) or "v" (portrait, w <= h incl. 1-1).
	Orient string
}

// Cover orientations (v11 TypeCover::orientFromWh: w > h -> h, otherwise v).
const (
	OrientHorizontal = "h"
	OrientVertical   = "v"
)

// CoverResolver resolves the category cover for a type id (v11 mac_type_cover).
// It returns nil when the type has no configured cover (follow the component's
// own card/ratio props). A nil CoverResolver means "no cover data available".
type CoverResolver func(typeID int) *TypeCover

// Resolvers bundles the SSR/shared concerns the template delegates to (the v11
// mac_* helpers and shared partials). A nil Resolvers (or a nil field) means
// "shared data unavailable", in which case the component degrades exactly as
// the v11 template does with an empty bridge: image unchanged, no data-lang,
// empty ad/comment slots, empty per-episode play URLs.
type Resolvers struct {
	// TypeCover resolves the subject's category cover (v11 mac_type_cover). nil
	// = use the card/ratio props.
	TypeCover CoverResolver
	// ImgURL is the mac_url_img equivalent. nil returns the trimmed value
	// unchanged.
	ImgURL func(string) string
	// DateFmt mirrors the Twig `|date('Y-m-d')` filter on a unix timestamp. nil
	// uses the UTC default.
	DateFmt func(unix int64) string
	// LangKnown reports whether the i18n key (label, lang) is known (v11
	// mac_i18n_key). nil = never; data-lang is only emitted for known keys.
	LangKnown func(label, lang string) bool
	// PlayURLFor mirrors mac_url_vod_play(obj, {sid, nid}) for a play-list
	// episode. nil = "".
	PlayURLFor func(sid, nid int) string
	// Ads renders the shared theme_ads component for a slot (v11
	// page-builder-components/theme_ads/template.twig). nil = empty slot.
	Ads func(slot string) string
	// Comment renders the shared comment_block partial (v11
	// page-builder-kit/shared/comment_block.twig) for (mid, rid, csrf). nil =
	// empty section body.
	Comment func(mid, rid int, csrf string) string
}

// Config is the full render input for vod_detail: the designer props, the
// runtime vod object + request, the already-resolved play/down source lists,
// the resolved URLs and user state, and the resolvers for the SSR/shared
// concerns.
type Config struct {
	Props   Props   `json:"props"`
	Context Context `json:"context"`

	// PlayList is obj.vod_play_list (the 选集 sources).
	PlayList []EpisodeGroup `json:"play_list,omitempty"`
	// DownList is obj.vod_down_list (the 下载 sources).
	DownList []EpisodeGroup `json:"down_list,omitempty"`

	// Path is maccms.path (the breadcrumb home href); empty defaults to "/".
	Path string `json:"path,omitempty"`
	// PathTpl is maccms.path_tpl (the theme asset base URL; the play-icon src).
	// Empty defaults to "/".
	PathTpl string `json:"path_tpl,omitempty"`
	// CoverURL is mac_url_img(obj.vod_pic). Empty falls back to ImgURL(obj.vod_pic).
	CoverURL string `json:"cover_url,omitempty"`
	// TypeURL is mac_url_type(obj.type).
	TypeURL string `json:"type_url,omitempty"`
	// PlayURL is mac_url_vod_play(obj, "first"); empty means "no play source".
	PlayURL string `json:"play_url,omitempty"`

	// FavID is mac_user_fav_id(obj.vod_id, 1); 0 = not favourited.
	FavID int64 `json:"fav_id,omitempty"`
	// LikeID is mac_user_like_id(obj.vod_id, 1); 0 = not liked.
	LikeID int64 `json:"like_id,omitempty"`
	// LikeCount is mac_content_like_count(obj.vod_id, 1).
	LikeCount int64 `json:"like_count,omitempty"`

	// CommentMid is the comment module id override (v11 comment_mid); when < 1
	// the template falls back to maccms.mid (Context.Mid), then to 1.
	CommentMid int `json:"comment_mid,omitempty"`
	// CommentCSRF is the csrf_token handed to the comment_block partial.
	CommentCSRF string `json:"comment_csrf,omitempty"`

	// Resolvers are the SSR/shared concerns; nil = degrade (see Resolvers).
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults: the component.json props, a bare
// (zero-id) context, no lists, path "/", and nil resolvers.
func DefaultConfig() Config {
	return Config{
		Props:   DefaultProps(),
		Context: Context{},
		Path:    "/",
		PathTpl: "/",
	}
}

// ---------------------------------------------------------------------------
// Shared-helper mirrors (self-contained; the same logic the other detail
// components reproduce from DisplayText::plain / mac_txt_merge /
// episode_remarks.twig).
// ---------------------------------------------------------------------------

// plainTextTagStrip mirrors DisplayText::plain's tag/comment strip regex
// (`#<!--.*?-->|</?[a-zA-Z][a-zA-Z0-9-]*(?:\s[^<>]*)?/?>#s`).
var plainTextTagStrip = regexp.MustCompile(`(?s)<!--.*?-->|</?[a-zA-Z][a-zA-Z0-9-]*(?:\s[^<>]*)?/?>`)

// PlainText mirrors the v11 `plain_text` filter (DisplayText::plain): decode
// HTML entities up to three passes, strip HTML tags and comments (replaced with
// a space), convert NBSP / full-width space to a regular space, collapse
// whitespace runs and trim.
func PlainText(value string) string {
	if value == "" {
		return ""
	}
	str := value
	for i := 0; i < 3; i++ {
		decoded := html.UnescapeString(str)
		if decoded == str {
			break
		}
		str = decoded
	}
	str = plainTextTagStrip.ReplaceAllString(str, " ")
	str = strings.ReplaceAll(str, "\u00A0", " ")
	str = strings.ReplaceAll(str, "\u3000", " ")
	return collapseSpace(str)
}

// collapseSpace collapses every run of Unicode whitespace to a single ASCII
// space and trims.
func collapseSpace(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inSpace := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !inSpace {
				b.WriteByte(' ')
				inSpace = true
			}
			continue
		}
		b.WriteRune(r)
		inSpace = false
	}
	return strings.TrimSpace(b.String())
}

// MergeTags mirrors the v11 mac_txt_merge(txt, str) bridge: when str is empty
// the txt is returned verbatim; otherwise the two comma-separated lists are
// split, empty entries dropped, concatenated and de-duplicated preserving
// first-occurrence order.
func MergeTags(txt, str string) string {
	if str == "" {
		return txt
	}
	a := splitNonEmpty(txt)
	b := splitNonEmpty(str)
	if len(a) == 0 && len(b) == 0 {
		return ""
	}
	merged := append(a, b...)
	seen := make(map[string]struct{}, len(merged))
	out := make([]string, 0, len(merged))
	for _, s := range merged {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return strings.Join(out, ",")
}

func splitNonEmpty(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" {
			continue
		}
		out = append(out, p)
	}
	return out
}

// keywordTags mirrors the v11 `class_tags|slice(0, 4)` + per-tag filter: the
// merged tag source is split on comma, sliced to the first `limit` entries,
// then each entry is trimmed and dropped when empty or equal to typeName.
func keywordTags(tagSrc, typeName string, limit int) []string {
	if tagSrc == "" {
		return nil
	}
	parts := strings.Split(tagSrc, ",")
	if len(parts) > limit {
		parts = parts[:limit]
	}
	out := make([]string, 0, limit)
	for _, tag := range parts {
		t := strings.TrimSpace(tag)
		if t == "" {
			continue
		}
		if typeName != "" && t == typeName {
			continue
		}
		out = append(out, t)
	}
	return out
}

// runeLen returns the character count (the Twig `|length` on a string).
func runeLen(s string) int { return len([]rune(s)) }

// sliceRunes returns the first n characters (the multibyte-safe `|slice(0, n)`).
func sliceRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// episodeRemarksPattern mirrors the v11 episode_remarks.twig guard
// `/^(全|共|更新至|连载至)第?\d+集$/u`.
var episodeRemarksPattern = regexp.MustCompile(`^(?:全|共|更新至|连载至)第?\d+集$`)

// episodeRemarksReplacer mirrors episode_remarks.twig's removal of the
// 全 / 共 / 更新至 / 连载至 / 第 / 集 characters.
var episodeRemarksReplacer = strings.NewReplacer(
	"全", "",
	"共", "",
	"更新至", "",
	"连载至", "",
	"第", "",
	"集", "",
)

// remarksView is the render model for the episode_remarks include: the trimmed
// remarks text plus, when it matches the episode-count pattern, the i18n key
// and argument for the data-lang/data-lang-arg span.
type remarksView struct {
	Text    string
	LangKey string
	Arg     string
}

// episodeRemarks mirrors v11 page-builder-kit/shared/episode_remarks.twig.
func episodeRemarks(remarks string) remarksView {
	rm := strings.TrimSpace(remarks)
	rv := remarksView{Text: rm}
	if !episodeRemarksPattern.MatchString(rm) {
		return rv
	}
	p := "serial"
	switch {
	case strings.HasPrefix(rm, "全"):
		p = "all"
	case strings.HasPrefix(rm, "共"):
		p = "total"
	case strings.HasPrefix(rm, "更新至"):
		p = "upto"
	}
	key := "vod_remarks_ep_" + p
	if strings.Contains(rm, "第") {
		key += "_nth"
	}
	rv.LangKey = key
	rv.Arg = episodeRemarksReplacer.Replace(rm)
	return rv
}
