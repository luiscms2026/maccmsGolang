package artdetailnoveltemplate

import (
	"embed"
	"fmt"
	"html"
	"html/template"
	"io"
	"regexp"
	"strings"
	"unicode"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the art_detail_novel block template. Every dynamic value is escaped
// contextually by html/template (text/attribute/URL/CSS), except the two
// trusted template.HTML inputs (the ad slots and the article body) which mirror
// v11's `|raw`/safe-Markup capture and must be handed over already-escaped by
// the caller.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// Stat is one hero stat row (阅读 / 点赞 / 章).
type Stat struct {
	Key   string
	Value int64
	Label string
	Lang  string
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
	CoverURL string
	TypeName string
	TypeURL  string
	Keywords []string

	Author string
	Day    string
	Stats  []Stat

	HasIntro     bool
	IntroSliced  string
	IntroHasMore bool

	ReadURL    string
	HasReadURL bool

	FavID  int64
	IsFav  bool
	FavUID string

	PageTotal int
	Pages     []PageView

	ShowTOC     bool
	ShowContent bool
	ContentHTML template.HTML

	ShowIntro  bool
	IntroBlurb string

	Ads Ads
}

// teaserLimit is the v11 `intro_raw|slice(0, 160)` character cap.
const teaserLimit = 160

// Resolve turns the render input (props + obj + ad slots + bridges) into the
// render model, reproducing the template.twig `{% set %}` chain. It never
// mutates its input and never performs I/O.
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

	pageTotal := len(art.PageList)

	var read string
	if pageTotal > 0 {
		read = readURL(art.ArtID, 1)
	}
	cover := coverURL(art.ArtPic)

	// intro_raw = page_total > 0 ? plain(blurb) : (plain(blurb) ?: plain(content)).
	blurb := plainText(art.ArtBlurb)
	var introRaw string
	if pageTotal > 0 {
		introRaw = blurb
	} else {
		introRaw = blurb
		if introRaw == "" {
			introRaw = plainText(art.ArtContent)
		}
	}

	typeName := strings.TrimSpace(art.TypeName)
	keywords := keywordTags(txtMerge(art.ArtClass, art.ArtTag), typeName, 4)

	author := strings.TrimSpace(art.ArtAuthor)
	if author == "" {
		author = strings.TrimSpace(art.ArtFrom)
	}
	day := strings.TrimSpace(art.ArtTime)

	var stats []Stat
	if art.ArtHits > 0 {
		stats = append(stats, Stat{Key: "hits", Value: art.ArtHits, Label: "阅读", Lang: "string_stat_reads"})
	}
	if art.ArtUp > 0 {
		stats = append(stats, Stat{Key: "up", Value: art.ArtUp, Label: "点赞", Lang: "string_stat_likes"})
	}
	if pageTotal > 0 {
		stats = append(stats, Stat{Key: "ch", Value: int64(pageTotal), Label: "章", Lang: "string_art_chapter_unit"})
	}

	showToc := effectiveBool(cfg.Props.ShowToc, true)
	showIntro := effectiveBool(cfg.Props.ShowIntro, true)

	pages := make([]PageView, 0, pageTotal)
	for _, pg := range art.PageList {
		pages = append(pages, PageView{No: pg.Page, Title: pg.Title, URL: readURL(art.ArtID, pg.Page)})
	}

	showTOC := showToc && pageTotal > 0
	// The `{% elseif obj.art_content %}` branch: shown only when the TOC is not
	// (a truthy article body), emitted verbatim like v11 `|raw`.
	showContent := !showTOC && art.ArtContent != ""

	introLen := runeLen(introRaw)

	return Data{
		ArtID:    art.ArtID,
		Title:    art.ArtName,
		CoverURL: cover,
		TypeName: typeName,
		TypeURL:  art.TypeURL,
		Keywords: keywords,

		Author: author,
		Day:    day,
		Stats:  stats,

		HasIntro:     introRaw != "",
		IntroSliced:  sliceRunes(introRaw, teaserLimit),
		IntroHasMore: introLen > teaserLimit,

		ReadURL:    read,
		HasReadURL: read != "",

		FavID:  art.FavID,
		IsFav:  art.FavID != 0,
		FavUID: favUID(art.FavID),

		PageTotal: pageTotal,
		Pages:     pages,

		ShowTOC:     showTOC,
		ShowContent: showContent,
		ContentHTML: template.HTML(art.ArtContent),

		ShowIntro:  showIntro && blurb != "",
		IntroBlurb: blurb,

		Ads: cfg.Ads,
	}
}

// Render executes the art_detail_novel template into w for the resolved Data.
// It never performs I/O beyond writing to w and never mutates state, so
// concurrent and repeated calls with equal input are safe and byte-identical.
func Render(w io.Writer, d Data) error {
	return tmpl.Execute(w, d)
}

// effectiveBool applies the template's `is defined ? value : default` for the
// show_toc/show_intro toggles.
func effectiveBool(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

func favUID(favID int64) string {
	if favID == 0 {
		return ""
	}
	return fmt.Sprintf("%d", favID)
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

// htmlCommentRe / htmlTagRe mirror DisplayText::plain's strip regexes:
// HTML comments and tags are replaced by a space (never removed outright, so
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
