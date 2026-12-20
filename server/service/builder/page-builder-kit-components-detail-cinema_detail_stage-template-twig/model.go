package cinemadetailstage

import (
	"html"
	"regexp"
	"strings"
)

// Detail is the vod detail context object the v11 template reads (obj.*). It
// is self-contained: the SSR/theme bridge flattens obj.type.type_name into
// TypeName and resolves all URLs into Config before calling Render, so this
// package imports no domain model. Fields carry the v11 `obj.*` name in their
// JSON tag for traceability.
type Detail struct {
	// VODID is obj.vod_id, the render guard (context.requires "obj.vod_id").
	VODID uint32 `json:"vod_id"`
	// Name is obj.vod_name (the title).
	Name string `json:"vod_name"`
	// Blurb is obj.vod_blurb (raw; may contain HTML/entities).
	Blurb string `json:"vod_blurb"`
	// Content is obj.vod_content (raw; its plain-text form is the intro
	// fallback and its raw non-emptiness toggles the 简介 tab).
	Content string `json:"vod_content"`
	// Class is obj.vod_class (comma-separated category names).
	Class string `json:"vod_class"`
	// Tag is obj.vod_tag (comma-separated tags).
	Tag string `json:"vod_tag"`
	// TypeName is obj.type.type_name (the flattened category name).
	TypeName string `json:"type_name"`
	// Year is obj.vod_year (0 = unset).
	Year uint16 `json:"vod_year"`
	// Area is obj.vod_area.
	Area string `json:"vod_area"`
	// Lang is obj.vod_lang.
	Lang string `json:"vod_lang"`
	// Remarks is obj.vod_remarks (rendered via episode_remarks).
	Remarks string `json:"vod_remarks"`
	// Score is obj.vod_score (decimal string; the badge hides "0"/"0.0").
	Score string `json:"vod_score"`
}

// Config is the full render input: the detail obj plus the resolved URLs the
// v11 mac_* bridge produced. PlayURL empty means "no play source"
// (mac_url_vod_play(obj, "first") returns an empty string when vod_play_list
// is empty), which toggles the playable poster and the play action.
type Config struct {
	Obj Detail `json:"obj"`
	// CoverURL is mac_url_img(obj.vod_pic).
	CoverURL string `json:"cover_url"`
	// TypeURL is mac_url_type(obj.type).
	TypeURL string `json:"type_url"`
	// PlayURL is mac_url_vod_play(obj, 'first').
	PlayURL string `json:"play_url"`
	// HomeURL is maccms.path (the breadcrumb home href). Empty falls back to
	// "/".
	HomeURL string `json:"home_url"`
}

// plainTextTagStrip mirrors DisplayText::plain's tag/comment strip regex:
// HTML comments and start/end tags (the v11 `#<!--.*?-->|</?[a-zA-Z][a-zA-Z0-9-]*(?:\s[^<>]*)?/?>#s`
// pattern). (?s) makes the comment body match across newlines.
var plainTextTagStrip = regexp.MustCompile(`(?s)<!--.*?-->|</?[a-zA-Z][a-zA-Z0-9-]*(?:\s[^<>]*)?/?>`)

// plainTextWS mirrors DisplayText::plain's whitespace collapse (`/\s+/u`).
var plainTextWS = regexp.MustCompile(`\s+`)

// PlainText mirrors the v11 `plain_text` filter (DisplayText::plain, issue
// #1407): decode HTML entities up to three passes, strip HTML tags and
// comments (replaced with a space), convert NBSP and the full-width space to a
// regular space, collapse whitespace runs and trim. Non-scalar input is never
// seen here (the bridge passes strings), matching the v11 filter's coercion of
// NULL/non-scalars to "".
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
	str = plainTextWS.ReplaceAllString(str, " ")
	return strings.TrimSpace(str)
}

// MergeTags mirrors the v11 mac_txt_merge(txt, str) bridge: when str is empty
// the txt is returned verbatim; otherwise the two comma-separated lists are
// split, empty entries dropped, concatenated and de-duplicated preserving
// first-occurrence order. Entries are not trimmed here (the template trims
// only at display time), matching the v11 array_filter predicate that drops
// only exactly-empty entries.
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

// splitNonEmpty splits a comma list and drops exactly-empty entries, mirroring
// the v11 array_filter call with an "is not exactly empty" predicate.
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
	// Text is the trimmed remarks text (always rendered).
	Text string
	// LangKey is the data-lang key ("vod_remarks_ep_*"). Empty means render
	// the raw text without the i18n span (the v11 `{% else %}{{ _rm }}{% endif %}`
	// branch).
	LangKey string
	// Arg is the data-lang-arg value (the episode count digits).
	Arg string
}

// episodeRemarks mirrors v11 page-builder-kit/shared/episode_remarks.twig (the
// rm_limit arg defaults to 0 so the slicing branch is never taken here). An
// episode-count pattern like "更新至第25集" yields
// {Text:"更新至第25集", LangKey:"vod_remarks_ep_upto_nth", Arg:"25"}; any other
// (trimmed) text renders verbatim with an empty LangKey.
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
