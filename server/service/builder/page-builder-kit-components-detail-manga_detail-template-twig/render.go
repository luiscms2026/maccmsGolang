package mangadetail

import (
	"embed"
	"html"
	"html/template"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the manga_detail template. Every dynamic value is escaped
// contextually by html/template (title/name/tag text in text context, URLs in
// attribute URL context, the cover URL in CSS url() context), so a hostile
// manga name, tag, cover path or URL cannot inject markup. The only trusted
// values emitted verbatim are the already-escaped theme_ads slot HTML and the
// manga_content body (v11 `|raw`).
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// statView is one hero stat (阅读/周榜).
type statView struct {
	Key   string // hits|week
	Value int64
	Label string // 阅读|周榜
	Lang  string // string_stat_reads|string_stat_week_rank
}

// metaView is one hero meta entry (author or chapter remarks).
type metaView struct {
	// Text is the visible text (author, or the trimmed remarks).
	Text string
	// Lang is the chapter_remarks i18n key for a matched chapter-count remark;
	// empty means a plain text entry.
	Lang string
	// Arg is the chapter-count number for data-lang-arg.
	Arg string
}

// epView is one chapter link.
type epView struct {
	NID  int
	URL  string
	Name string
}

// groupView is one source/line group in the chapter panel.
type groupView struct {
	SID      int
	HasFrom  bool
	FromName string
	Eps      []epView
}

// view is the fully-resolved template data model.
type view struct {
	CoverClass string
	CoverStyle template.CSS

	MangaID int64

	HomePath      string
	MangaIndexURL string
	ModuleName    string
	ModuleLang    string

	HasTypeCrumb  bool
	TypeCrumbName string
	TypeURL       string
	TypeName      string

	Title    string
	CoverURL string

	HasFirst    bool
	FirstURL    string
	PlayIconSrc string

	Tags []string

	Stats []statView
	Meta  []metaView

	HasMetaSection bool
	UpdatedDate    string

	IntroDesc string

	FavID     int
	FavIDStr  string
	LikeID    int
	LikeIDStr string
	LikeCount int64

	AdsIcon1   template.HTML
	AdsAll     template.HTML
	AdsBanner1 template.HTML

	HasChapters bool
	Groups      []groupView

	HasIntro  bool
	IntroHTML template.HTML
}

// Render executes the manga_detail template into w for cfg. It mirrors the v11
// template: the props default chain is applied, the cover classes/style derive
// from the subject's category cover (mac_type_cover) or the card/ratio props,
// the hero (breadcrumb/poster/title/tags/stats/meta/intro/actions) is built
// from the manga object, the chapter panel iterates manga_page_list, and the
// intro panel emits manga_content verbatim. A manga id of 0 renders nothing.
// It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	cfg = normalizeConfig(cfg)
	if cfg.Manga.ID == 0 {
		// v11 `{% if obj.manga_id|default(0) %}`: no manga -> no output.
		return nil
	}
	return tmpl.Execute(w, buildView(cfg))
}

// normalizeConfig fills empty render inputs with the kit defaults, mirroring
// the template's `|default` chains and the always-resolved mac_* calls.
func normalizeConfig(cfg Config) Config {
	if cfg.HomePath == "" {
		cfg.HomePath = "/"
	}
	if cfg.MangaIndexURL == "" {
		cfg.MangaIndexURL = "/manga"
	}
	if cfg.ModuleLabel.Name == "" && cfg.ModuleLabel.Lang == "" {
		cfg.ModuleLabel = ModuleLabel{Name: "漫画", Lang: "string_manga"}
	}
	if cfg.PathTpl == "" {
		cfg.PathTpl = "/"
	}
	return cfg
}

func buildView(cfg Config) view {
	p := cfg.Props.Normalize()

	var cover *TypeCover
	if cfg.Resolvers != nil && cfg.Resolvers.Cover != nil {
		cover = cfg.Resolvers.Cover(cfg.Manga.TypeID)
	}
	cp := coverPropsOf(cover, p.Card, p.Ratio)

	v := view{
		CoverClass:    coverClasses(cp),
		CoverStyle:    template.CSS(coverStyle(cp)),
		MangaID:       cfg.Manga.ID,
		HomePath:      cfg.HomePath,
		MangaIndexURL: cfg.MangaIndexURL,
		ModuleName:    cfg.ModuleLabel.Name,
		ModuleLang:    cfg.ModuleLabel.Lang,
		Title:         cfg.Manga.Name,
		CoverURL:      resolveImage(cfg.Manga.Pic, cfg.Resolvers),
		FavID:         cfg.FavID,
		FavIDStr:      idStr(cfg.FavID),
		LikeID:        cfg.LikeID,
		LikeIDStr:     idStr(cfg.LikeID),
		LikeCount:     cfg.LikeCount,
		PlayIconSrc:   cfg.PathTpl + "page-builder-components/manga_detail/icons/play.svg",
		AdsIcon1:      cfg.Ads.Icon1,
		AdsAll:        cfg.Ads.All,
		AdsBanner1:    cfg.Ads.Banner1,
	}

	// type crumb uses the raw obj.type.type_name; the type tag uses the trimmed
	// value (v11 `{% set type_name = obj.type.type_name|default('')|trim %}`).
	typeNameTrimmed := strings.TrimSpace(cfg.Manga.TypeName)
	if phpTruthy(typeNameTrimmed) {
		v.TypeName = typeNameTrimmed
	}
	if phpTruthy(cfg.Manga.TypeName) {
		v.HasTypeCrumb = true
		v.TypeCrumbName = cfg.Manga.TypeName
		v.TypeURL = cfg.TypeURL
	}

	// hero stats (阅读 / 周榜), present only for non-zero counters. The
	// data-lang attribute is emitted unconditionally for these two built-in
	// stats because their fixed labels (阅读/周榜) always match the shared
	// strings_zh.properties defaults (string_stat_reads/string_stat_week_rank),
	// so v11 `mac_i18n_key(stat.label, stat.lang)` always returns the key.
	if cfg.Manga.Hits != 0 {
		v.Stats = append(v.Stats, statView{Key: "hits", Value: cfg.Manga.Hits, Label: "阅读", Lang: "string_stat_reads"})
	}
	if cfg.Manga.HitsWeek != 0 {
		v.Stats = append(v.Stats, statView{Key: "week", Value: cfg.Manga.HitsWeek, Label: "周榜", Lang: "string_stat_week_rank"})
	}

	// hero meta (author + chapter remarks), using Twig `{% if %}` truthiness
	// (the literal "0" is falsy).
	if phpTruthy(cfg.Manga.Author) {
		v.Meta = append(v.Meta, metaView{Text: cfg.Manga.Author})
	}
	if phpTruthy(cfg.Manga.Remarks) {
		remarks := strings.TrimSpace(cfg.Manga.Remarks)
		m := metaView{Text: remarks}
		if lang, arg, ok := chapterRemark(remarks); ok {
			m.Lang = lang
			m.Arg = arg
		}
		v.Meta = append(v.Meta, m)
	}

	// updated date: manga_time preferred over manga_time_add (v11 if/elseif).
	if cfg.Manga.Time != 0 {
		v.UpdatedDate = formatDate(cfg.Manga.Time)
	} else if cfg.Manga.TimeAdd != 0 {
		v.UpdatedDate = formatDate(cfg.Manga.TimeAdd)
	}
	v.HasMetaSection = len(v.Meta) > 0 || v.UpdatedDate != ""

	// hero intro line: plain_text(blurb) ?: plain_text(content), sliced to 200.
	// The `?:` (elvis) falls back when the left side is falsy (v11 truthiness).
	introRaw := plainText(cfg.Manga.Blurb)
	if !phpTruthy(introRaw) {
		introRaw = plainText(cfg.Manga.Content)
	}
	if phpTruthy(introRaw) {
		v.IntroDesc = truncateRunes(introRaw, 200)
	}

	// keyword tags: mac_txt_merge(class, tag) split by ',', first 4 RAW
	// elements (before trim/filter), trimmed, excluding the (trimmed) type
	// name — v11 `for tag in class_tags|slice(0, 4)` slices the raw list first.
	tagSrc := txtMerge(cfg.Manga.Class, cfg.Manga.Tag)
	if tagSrc != "" {
		raw := strings.Split(tagSrc, ",")
		if len(raw) > 4 {
			raw = raw[:4]
		}
		for _, t := range raw {
			tt := strings.TrimSpace(t)
			if !phpTruthy(tt) {
				continue
			}
			if phpTruthy(typeNameTrimmed) && tt == typeNameTrimmed {
				continue
			}
			v.Tags = append(v.Tags, tt)
		}
	}

	// first chapter (poster play + read button + read progress).
	if sid, nid, ok := firstEpisode(cfg.Manga.PageList); ok {
		if u := callPlayURL(cfg, sid, nid); u != "" {
			v.HasFirst = true
			v.FirstURL = u
		}
	}

	// chapter panel.
	if effectiveBool(p.ShowChapters, true) && len(cfg.Manga.PageList) > 0 {
		v.HasChapters = true
		for _, g := range cfg.Manga.PageList {
			gv := groupView{SID: g.SID, FromName: g.FromName}
			if gv.FromName == "" {
				gv.FromName = g.From
			}
			if phpTruthy(gv.FromName) {
				gv.HasFrom = true
			}
			for _, e := range g.Episodes {
				name := e.Name
				if name == "" {
					name = strconv.Itoa(e.NID)
				}
				gv.Eps = append(gv.Eps, epView{NID: e.NID, URL: callPlayURL(cfg, g.SID, e.NID), Name: name})
			}
			v.Groups = append(v.Groups, gv)
		}
	}

	// intro panel (manga_content|raw), guarded by Twig `{% if %}` truthiness.
	if effectiveBool(p.ShowIntro, true) && phpTruthy(cfg.Manga.Content) {
		v.HasIntro = true
		v.IntroHTML = template.HTML(cfg.Manga.Content)
	}

	return v
}

func callPlayURL(cfg Config, sid, nid int) string {
	if cfg.Resolvers != nil && cfg.Resolvers.PlayURL != nil {
		return cfg.Resolvers.PlayURL(sid, nid)
	}
	return DefaultPlayURL(cfg.Manga.ID, sid, nid)
}

// effectiveBool applies the template's `is defined ? value : default` for the
// show_* toggles.
func effectiveBool(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

// phpTruthy mirrors Twig's `{% if %}` truthiness for scalar string values: the
// empty string and the literal "0" are falsy, everything else is truthy. The
// v11 template guards several fields with `{% if %}` (manga_author,
// manga_remarks, type.type_name, manga_content, intro_raw, group.from_name),
// not `|default`, so a "0" value must be dropped.
func phpTruthy(s string) bool {
	return s != "" && s != "0"
}

// firstEpisode mirrors mac_url_manga_play(obj, 'first'): the first group's
// first episode, valid only when both sid and nid are >= 1.
func firstEpisode(list []Group) (sid, nid int, ok bool) {
	if len(list) == 0 {
		return 0, 0, false
	}
	g := list[0]
	if g.SID < 1 || len(g.Episodes) == 0 {
		return 0, 0, false
	}
	e := g.Episodes[0]
	if e.NID < 1 {
		return 0, 0, false
	}
	return g.SID, e.NID, true
}

// resolveImage mirrors mac_url_img: trim, empty -> "", then hand the value to
// the resolver; a nil resolver returns the trimmed value unchanged.
func resolveImage(src string, r *Resolvers) string {
	src = strings.TrimSpace(src)
	if src == "" {
		return ""
	}
	if r != nil && r.ImgURL != nil {
		return r.ImgURL(src)
	}
	return src
}

func idStr(id int) string {
	if id <= 0 {
		return ""
	}
	return strconv.Itoa(id)
}

// formatDate mirrors Twig `|date('Y-m-d')` on a unix timestamp (v11
// `ts:updated_at` / `ts:created_at`). The container's process timezone is used
// (UTC under the test image); the SSR layer is responsible for applying the
// site's configured timezone before calling Render.
func formatDate(ts int64) string {
	if ts <= 0 {
		return ""
	}
	return time.Unix(ts, 0).Format("2006-01-02")
}

// truncateRunes mirrors Twig `|slice(0, 200)` + `|length > 200` ellipsis: the
// first 200 runes, appending "…" only when the input is longer.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// tagCommentRe matches HTML comments and start/end tags, mirroring
// DisplayText::plain's preg_replace.
var tagCommentRe = regexp.MustCompile(`<!--.*?-->|</?[a-zA-Z][a-zA-Z0-9-]*(?:\s[^<>]*)?/?>`)

// plainText mirrors v11 DisplayText::plain (the plain_text filter): decode HTML
// entities up to 3 times, strip comments/tags, fold NBSP and full-width spaces
// to spaces, collapse whitespace and trim.
func plainText(s string) string {
	if s == "" {
		return ""
	}
	for i := 0; i < 3; i++ {
		d := html.UnescapeString(s)
		if d == s {
			break
		}
		s = d
	}
	s = tagCommentRe.ReplaceAllString(s, " ")
	s = strings.ReplaceAll(s, "\u00A0", " ")
	s = strings.ReplaceAll(s, "\u3000", " ")
	return strings.Join(strings.Fields(s), " ")
}

// txtMerge mirrors v11 mac_txt_merge: split both strings on commas (dropping
// empty elements), concatenate class-first, dedupe preserving order, rejoin.
func txtMerge(txt, str string) string {
	if str == "" {
		return txt
	}
	a := splitTags(txt)
	b := splitTags(str)
	if len(a) == 0 && len(b) == 0 {
		return ""
	}
	merged := make([]string, 0, len(a)+len(b))
	seen := make(map[string]bool, len(a)+len(b))
	for _, s := range append(a, b...) {
		if !seen[s] {
			seen[s] = true
			merged = append(merged, s)
		}
	}
	return strings.Join(merged, ",")
}

// splitTags mirrors PHP array_filter(explode(',', s)) dropping empty elements.
func splitTags(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

var (
	reRemarkTotal  = regexp.MustCompile(`^共(\d+)话$`)
	reRemarkUpto   = regexp.MustCompile(`^更新至(\d+)话$`)
	reRemarkSerial = regexp.MustCompile(`^连载至(\d+)话$`)
)

// chapterRemark mirrors the chapter_remarks shared fragment for kind=manga: a
// 共N话 / 更新至N话 / 连载至N话 remark returns its i18n key and the count;
// anything else is returned as plain text (no key).
func chapterRemark(remarks string) (lang, arg string, matched bool) {
	if m := reRemarkTotal.FindStringSubmatch(remarks); m != nil {
		return "manga_remarks_chapter_total", m[1], true
	}
	if m := reRemarkUpto.FindStringSubmatch(remarks); m != nil {
		return "manga_remarks_chapter_upto", m[1], true
	}
	if m := reRemarkSerial.FindStringSubmatch(remarks); m != nil {
		return "manga_remarks_chapter_serial", m[1], true
	}
	return "", "", false
}
