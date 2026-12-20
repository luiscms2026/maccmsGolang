package artdetailtemplate

import (
	"embed"
	"html"
	"html/template"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the art_detail block template. Every dynamic value the component
// owns is escaped contextually by html/template (text/attribute/URL/CSS),
// except the two trusted template.HTML inputs (the ad slots and the article
// body) which mirror v11's `|raw`/safe-Markup capture and must be handed over
// already-escaped by the caller.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// teaserLimit is the v11 `intro_raw|slice(0, 200)` character cap.
const teaserLimit = 200

// Stat is one hero stat row (阅读 / 章).
type Stat struct {
	Key   string
	Value int64
	Label string
	Lang  string
}

// MetaItem is one hero-meta span. A text item renders its Text verbatim (the
// author / day label); a remarks item reproduces the chapter_remarks shared
// partial: chapter-count remarks render with a data-lang key and arg, other
// remarks render their trimmed text verbatim.
type MetaItem struct {
	IsRemarks bool
	Text      string
	Remarks   string
	RemarkKey string
	RemarkArg string
}

// PageView is one resolved TOC row (chapter number, resolved read URL, title).
type PageView struct {
	No    int
	Title string
	URL   string
}

// Data is the fully-resolved render model produced by Resolve and consumed by
// Render.
type Data struct {
	ArtID    int
	Title    string
	Cover    string
	HasCover bool

	CoverClass string
	// CoverStyle is a safe CSS declaration (computed by coverStyle from a
	// validated ratio token), so it is emitted verbatim via template.CSS and
	// not subject to html/template's URL filtering.
	CoverStyle template.CSS

	HomeURL     string
	ArtIndexURL string
	ModuleName  string
	ModuleLang  string
	PlayIconSrc string

	TypeName string
	TypeURL  string
	Keywords []string

	Stats []Stat
	Meta  []MetaItem

	HasIntro     bool
	IntroSliced  string
	IntroHasMore bool

	HasReadURL bool
	ReadURL    string

	IsFav     bool
	FavUID    string
	IsLike    bool
	LikeUID   string
	LikeCount int64

	PageTotal int
	Pages     []PageView

	ShowTOC     bool
	ShowContent bool
	ContentHTML template.HTML

	ShowIntro bool
	IntroText string

	Ads Ads
}

// Resolve turns the render input (props + obj + ad slots + crumb + bridges)
// into the render model, reproducing the template.twig `{% set %}` chain. It
// never mutates its input and never performs I/O.
func Resolve(cfg Config) Data {
	art := cfg.Art

	readURL := cfg.Resolvers.ReadURL
	if readURL == nil {
		readURL = DefaultReadURL
	}
	coverURL := cfg.Resolvers.CoverURL
	if coverURL == nil {
		coverURL = func(pic string) string { return strings.TrimSpace(pic) }
	}
	typeCover := cfg.Resolvers.TypeCover

	pageTotal := len(art.PageList)

	var read string
	if pageTotal > 0 {
		read = readURL(art.ArtID, 1)
	}

	// show_cover / has_cover / cover (v11 `p.show_cover is defined ? … : true`
	// and `has_cover = show_cover and _pic_raw != ''`).
	showCover := effectiveBool(cfg.Props.ShowCover, true)
	picRaw := strings.TrimSpace(art.ArtPic)
	hasCover := showCover && picRaw != ""
	var cover string
	if hasCover {
		cover = coverURL(picRaw)
	}

	// cover frame: mac_type_cover overrides card/ratio; otherwise the block's
	// props fall back to poster-v / 3-4 (the template's `p.card|default('poster-v')`
	// and `p.ratio|default('3-4')` chain — note the ratio fallback is 3-4, not
	// the component.json "default").
	var coverCard, coverRatio string
	var tc *TypeCover
	if typeCover != nil {
		tc = typeCover(art.TypeID)
	}
	if tc != nil {
		coverCard = CardPosterV
		if tc.Orient == OrientHorizontal {
			coverCard = CardPosterH
		}
		coverRatio = tc.Ratio
	} else {
		coverCard = cfg.Props.Card
		if coverCard == "" {
			coverCard = CardPosterV
		}
		coverRatio = cfg.Props.Ratio
		if coverRatio == "" {
			coverRatio = CoverRatioFallback
		}
	}
	coverClass := coverClasses(coverCard, coverRatio)
	// v11 `{% if has_cover and _cover_style %} style="{{ _cover_style }}"`.
	var coverStyleVal template.CSS
	if hasCover {
		coverStyleVal = template.CSS(coverStyle(coverRatio))
	}

	// intro_raw = page_total > 0 ? plain(blurb) : (plain(blurb) ?: plain(content)).
	blurb := plainText(art.ArtBlurb)
	introRaw := blurb
	if introRaw == "" && pageTotal == 0 {
		introRaw = plainText(art.ArtContent)
	}

	typeName := strings.TrimSpace(art.TypeName)
	keywords := keywordTags(txtMerge(art.ArtClass, art.ArtTag), typeName, 4)

	author := strings.TrimSpace(art.ArtAuthor)
	if author == "" {
		author = strings.TrimSpace(art.ArtFrom)
	}
	dayLabel := strings.TrimSpace(art.ArtTime)

	// hero_stats: hits (阅读) then ch (章). Unlike art_detail_novel there is no
	// "up" stat — the like count lives in the separate like button.
	var stats []Stat
	if art.ArtHits > 0 {
		stats = append(stats, Stat{Key: "hits", Value: art.ArtHits, Label: "阅读", Lang: "string_stat_reads"})
	}
	if pageTotal > 0 {
		stats = append(stats, Stat{Key: "ch", Value: int64(pageTotal), Label: "章", Lang: "string_art_chapter_unit"})
	}

	// hero_meta: author, remarks (chapter_remarks partial), day label.
	var meta []MetaItem
	if author != "" {
		meta = append(meta, MetaItem{Text: author})
	}
	if rm := strings.TrimSpace(art.ArtRemarks); rm != "" {
		key, arg := resolveRemarks(rm)
		meta = append(meta, MetaItem{IsRemarks: true, Remarks: rm, RemarkKey: key, RemarkArg: arg})
	}
	if dayLabel != "" {
		meta = append(meta, MetaItem{Text: dayLabel})
	}

	showToc := effectiveBool(cfg.Props.ShowToc, true)
	showIntro := effectiveBool(cfg.Props.ShowIntro, true)

	pages := make([]PageView, 0, pageTotal)
	for _, pg := range art.PageList {
		pages = append(pages, PageView{No: pg.Page, Title: pg.Title, URL: readURL(art.ArtID, pg.Page)})
	}

	showTOC := showToc && pageTotal > 0
	// The `{% elseif obj.art_content %}` branch: shown only when the TOC is not.
	showContent := !showTOC && art.ArtContent != ""

	introLen := runeLen(introRaw)

	// breadcrumb/site defaults.
	homeURL := cfg.Crumb.HomeURL
	if homeURL == "" {
		homeURL = DefaultHomeURL
	}
	artIndexURL := cfg.Crumb.ArtIndexURL
	if artIndexURL == "" {
		artIndexURL = DefaultArtIndexURL
	}
	moduleName := cfg.Crumb.ModuleName
	if moduleName == "" {
		moduleName = DefaultModuleName
	}
	moduleLang := cfg.Crumb.ModuleLang
	if moduleLang == "" {
		moduleLang = DefaultModuleLang
	}

	return Data{
		ArtID:    art.ArtID,
		Title:    art.ArtName,
		Cover:    cover,
		HasCover: hasCover,

		CoverClass: coverClass,
		CoverStyle: coverStyleVal,

		HomeURL:     homeURL,
		ArtIndexURL: artIndexURL,
		ModuleName:  moduleName,
		ModuleLang:  moduleLang,
		PlayIconSrc: cfg.Crumb.PathTpl + IconAssetPath,

		TypeName: typeName,
		TypeURL:  art.TypeURL,
		Keywords: keywords,

		Stats: stats,
		Meta:  meta,

		HasIntro:     introRaw != "",
		IntroSliced:  sliceRunes(introRaw, teaserLimit),
		IntroHasMore: introLen > teaserLimit,

		HasReadURL: read != "",
		ReadURL:    read,

		IsFav:     art.FavID != 0,
		FavUID:    favUID(art.FavID),
		IsLike:    art.LikeID != 0,
		LikeUID:   favUID(art.LikeID),
		LikeCount: art.LikeCount,

		PageTotal: pageTotal,
		Pages:     pages,

		ShowTOC:     showTOC,
		ShowContent: showContent,
		ContentHTML: template.HTML(art.ArtContent),

		ShowIntro: showIntro && introRaw != "",
		IntroText: introRaw,

		Ads: cfg.Ads,
	}
}

// Render executes the art_detail template into w for the resolved Data. It
// never performs I/O beyond writing to w and never mutates state, so
// concurrent and repeated calls with equal input are safe and byte-identical.
func Render(w io.Writer, d Data) error {
	return tmpl.Execute(w, d)
}

// effectiveBool applies the template's `is defined ? value : default` for the
// show_toc/show_intro/show_cover toggles.
func effectiveBool(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

func favUID(id int64) string {
	if id == 0 {
		return ""
	}
	return strconv.FormatInt(id, 10)
}

// knownRatioTokens are the ratio tokens the pb_cover_classes/style macros
// recognise (macros.twig _known).
var knownRatioTokens = map[string][2]int{
	"16-9":  {16, 9},
	"4-3":   {4, 3},
	"3-4":   {3, 4},
	"2-3":   {2, 3},
	"9-16":  {9, 16},
	"69-40": {69, 40},
	"20-29": {20, 29},
	"1-1":   {1, 1},
}

// landscapeRatioPresets are the ratio tokens that always classify as landscape
// (macros.twig _landscape_presets).
var landscapeRatioPresets = map[string]bool{
	"16-9":  true,
	"4-3":   true,
	"69-40": true,
}

// coverClasses reproduces macros.twig pb_cover_classes for the art_detail cover
// frame (ratio_w/ratio_h are pinned to 0 by the template's _cover_p merge, so
// only card/ratio participate).
func coverClasses(card, ratio string) string {
	if card != CardPosterV && card != CardPosterH {
		card = CardPosterH
	}
	rw, rh := 0, 0
	if ratio != "" && ratio != RatioJSONDefault {
		if w, h, ok := parseRatioToken(ratio); ok {
			rw, rh = w, h
		}
	}
	landscape := (card == CardPosterH && ratio == RatioJSONDefault) ||
		(rw > 0 && rh > 0 && rw > rh) ||
		landscapeRatioPresets[ratio]

	var b strings.Builder
	b.WriteString("pb-cover pb-cover--")
	b.WriteString(card)
	if ratio != "" && ratio != RatioJSONDefault {
		if _, ok := knownRatioTokens[ratio]; ok {
			b.WriteString(" pb-cover--ratio-")
			b.WriteString(ratio)
		}
	}
	if landscape {
		b.WriteString(" pb-cover--landscape")
	}
	return b.String()
}

// coverStyle reproduces macros.twig pb_cover_style: a custom (non-known) ratio
// produces an inline --pb-cover-ratio, known ratios rely on the class instead.
func coverStyle(ratio string) string {
	rw, rh := 0, 0
	if ratio != "" && ratio != RatioJSONDefault {
		if _, known := knownRatioTokens[ratio]; !known {
			if w, h, ok := parseRatioToken(ratio); ok {
				rw, rh = w, h
			}
		}
	}
	if rw > 0 && rh > 0 {
		return "--pb-cover-ratio: " + strconv.Itoa(rw) + " / " + strconv.Itoa(rh)
	}
	return ""
}

// parseRatioToken parses a "w-h" token into two positive ints (macros.twig
// `_ratio|split('-')` with the parts numerically cast).
func parseRatioToken(ratio string) (int, int, bool) {
	parts := strings.Split(ratio, "-")
	if len(parts) != 2 {
		return 0, 0, false
	}
	w, err1 := strconv.Atoi(parts[0])
	h, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || w < 1 || h < 1 {
		return 0, 0, false
	}
	return w, h, true
}

// chapterRemarks maps a chapter-count remark to the i18n key + numeric arg the
// v11 chapter_remarks shared partial produces (kind=art, unit=章); a
// non-chapter-count remark returns an empty key (render the text verbatim).
var chapterRemarks = []struct {
	re  *regexp.Regexp
	key string
}{
	{regexp.MustCompile(`^共\d+章$`), "art_remarks_chapter_total"},
	{regexp.MustCompile(`^更新至\d+章$`), "art_remarks_chapter_upto"},
	{regexp.MustCompile(`^连载至\d+章$`), "art_remarks_chapter_serial"},
}

func resolveRemarks(rm string) (key, arg string) {
	rm = strings.TrimSpace(rm)
	for _, e := range chapterRemarks {
		if e.re.MatchString(rm) {
			n := strings.NewReplacer("共", "", "更新至", "", "连载至", "", "章", "").Replace(rm)
			return e.key, n
		}
	}
	return "", ""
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

// txtMerge mirrors mac_txt_merge: when the second list is empty the first is
// returned unchanged; otherwise both comma lists are merged with duplicates
// removed (first-list order wins), and the empty-everything case returns "".
func txtMerge(txt, str string) string {
	if str == "" {
		return txt
	}
	arr1 := splitComma(txt)
	arr2 := splitComma(str)
	if len(arr1) == 0 && len(arr2) == 0 {
		return ""
	}
	seen := make(map[string]struct{}, len(arr1)+len(arr2))
	out := make([]string, 0, len(arr1)+len(arr2))
	for _, s := range append(append([]string{}, arr1...), arr2...) {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return strings.Join(out, ",")
}

func splitComma(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// htmlCommentRe / htmlTagRe mirror DisplayText::plain's strip regexes: HTML
// comments and tags are replaced by a space (never removed outright, so
// "a<br>b" stays "a b").
var (
	htmlCommentRe = regexp.MustCompile(`(?s)<!--.*?-->`)
	htmlTagRe     = regexp.MustCompile(`(?s)</?[a-zA-Z][a-zA-Z0-9-]*(?:\s[^<>]*)?/?>`)
)

// plainText mirrors the v11 `plain_text` filter (DisplayText::plain): decode
// HTML entities (up to three rounds), strip tags/comments to a space, replace
// non-breaking / ideographic spaces, collapse whitespace and trim. The result
// is unescaped text — html/template re-escapes it contextually on output.
func plainText(s string) string {
	if s == "" {
		return ""
	}
	for i := 0; i < 3; i++ {
		decoded := html.UnescapeString(s)
		if decoded == s {
			break
		}
		s = decoded
	}
	s = htmlCommentRe.ReplaceAllString(s, " ")
	s = htmlTagRe.ReplaceAllString(s, " ")
	s = strings.NewReplacer("\u00A0", " ", "\u3000", " ").Replace(s)
	return collapseSpace(s)
}

// collapseSpace collapses every run of Unicode whitespace to a single ASCII
// space and trims (the PHP `\s+/u` + trim equivalent).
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
