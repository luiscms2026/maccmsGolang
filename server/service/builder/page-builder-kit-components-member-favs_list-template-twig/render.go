package favslisttemplate

import (
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"strconv"
	"strings"
	"time"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the favs_list template. Every dynamic value the component owns is
// escaped contextually by html/template (titles/tags/dates in text context,
// link/image/home URLs and the aspect-ratio style in attribute/CSS context),
// so hostile fav data cannot inject markup or an unsafe URL scheme. The four
// inline icon SVGs and the empty-state/book-placeholder SVGs are static,
// data-independent markup reproduced verbatim from the v11 partials. The
// literal href="javascript:;" (the no-link fallback) is static template
// content reproduced from the v11 Twig literal.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// pagePlaceholder / defaultPageSp mirror PageBuilderMacPaging (PAGE_PLACEHOLDER
// "PAGELINK" and DEFAULT_PAGE_SP "-"); mac_url_page always builds page URLs
// with the default page separator.
const (
	pagePlaceholder = "PAGELINK"
	defaultPageSp   = "-"
)

// favView is one resolved list item.
type favView struct {
	Kind     string // vod | novel | manga | default
	Portrait bool   // fav_cover.orient == "v"
	// CoverAuto is the data-cover-auto value: "shape" (mid 1), "fit" (a
	// resolved cover on another mid), or "" (none).
	CoverAuto string
	UlogID    int
	UlogMid   int

	HasLink bool
	Link    string // item.link (when non-empty; else the static javascript:;)

	Title     string // item_name (final, "内容已下架" fallback)
	TitleLang string // "content_removed" when the name was empty

	ThumbKind string // "book" (mid 2) or ""
	// Aspect is the aspect-ratio style value ("aspect-ratio: W / H") when a
	// category cover resolved, else "".
	Aspect         template.CSS
	NovelWithPic   bool // mid 2 with a non-empty cover → book-cover shell
	PicSrc         string
	PicPlaceholder string
	IsVod          bool // mid 1 → shade + play badge

	HasTag  bool
	TagText string
	TagLang string

	MetaISO string // <time datetime>
	MetaDay string // visible mac_day text

	GoText string
	GoLang string

	UnfavAria string // aria-label "取消收藏 {name}"
	LangVars  string // data-lang-vars JSON payload {"name": …}
}

// pageNumView is one pager page number.
type pageNumView struct {
	Num int
	URL string
	On  bool
}

// view is the fully-resolved template data model.
type view struct {
	HasRows   bool
	ShowCount bool // record_total > 0 (desktop + mobile count badges)
	ShowClear bool // show_clear && has_rows (show_clear is hardcoded true)

	RecordTotal int

	Rows []favView

	HomeURL string // maccms.path (empty-state CTA)

	ShowPaging  bool
	PageTotal   int
	PageCurrent int
	PageURL     string
	PageSp      string
	PagePrev    bool
	PrevURL     string
	PageNext    bool
	NextURL     string
	FirstURL    string
	LastURL     string
	PageNums    []pageNumView
}

// Render executes the favs_list template into w for cfg. It mirrors the v11
// template: props are (trivially) defaulted, the list/paging/empty-state are
// resolved, the per-row derivations are applied, and the shared pager is built
// from the paging object. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	cfg = normalizeConfig(cfg)
	return tmpl.Execute(w, buildView(cfg))
}

// normalizeConfig fills empty render inputs with the kit defaults.
func normalizeConfig(cfg Config) Config {
	cfg.Props = cfg.Props.Normalize()
	if cfg.Path == "" {
		cfg.Path = "/"
	}
	return cfg
}

// buildView resolves the whole render model.
func buildView(cfg Config) view {
	paging := cfg.Paging
	hasRows := len(cfg.Rows) > 0

	placeholder := ""
	if cfg.Resolvers != nil && cfg.Resolvers.LazyPlaceholder != nil {
		placeholder = cfg.Resolvers.LazyPlaceholder()
	}

	v := view{
		HasRows:     hasRows,
		ShowCount:   paging.RecordTotal > 0,
		ShowClear:   hasRows, // template `{% set show_clear = true %}`
		RecordTotal: paging.RecordTotal,
		HomeURL:     cfg.Path,
		Rows:        make([]favView, 0, len(cfg.Rows)),
	}
	for _, u := range cfg.Rows {
		v.Rows = append(v.Rows, buildRow(u, placeholder, cfg.Resolvers))
	}

	if hasRows && paging.RecordTotal > 0 && paging.PageTotal > 1 {
		v.ShowPaging = true
		v.PageTotal = paging.PageTotal
		v.PageCurrent = paging.PageCurrent
		v.PageURL = paging.PageURL
		v.PageSp = paging.PageSp
		v.PagePrev = paging.PagePrev != 0
		v.PageNext = paging.PageNext != 0
		v.FirstURL = pageURL(paging.PageURL, 1)
		v.LastURL = pageURL(paging.PageURL, paging.PageTotal)
		if v.PagePrev {
			v.PrevURL = pageURL(paging.PageURL, paging.PagePrev)
		}
		if v.PageNext {
			v.NextURL = pageURL(paging.PageURL, paging.PageNext)
		}
		for _, num := range paging.PageNum {
			v.PageNums = append(v.PageNums, pageNumView{
				Num: num,
				URL: pageURL(paging.PageURL, num),
				On:  num == paging.PageCurrent,
			})
		}
	}

	return v
}

// buildRow resolves one fav row into its render view.
func buildRow(u Row, placeholder string, r *Resolvers) favView {
	item := u.Data
	mid := u.UlogMid

	link := item.Link

	rawName := item.Name
	name := rawName
	titleLang := ""
	if rawName == "" {
		name = "内容已下架"
		titleLang = "content_removed"
	}

	itemPic := strings.TrimSpace(item.Pic)

	tagText, tagLang := typeTagOf(mid, item.TypeName, r)
	goText, goLang := goTextOf(mid)

	cover := typeCoverOf(r, mid, item.TypeID)
	portrait := cover != nil && cover.Orient == OrientVertical

	coverAuto := ""
	if mid == 1 {
		coverAuto = "shape"
	} else if cover != nil {
		coverAuto = "fit"
	}

	thumbKind := ""
	if mid == 2 {
		thumbKind = "book"
	}

	var aspect template.CSS
	if cover != nil {
		aspect = template.CSS(fmt.Sprintf("aspect-ratio: %d / %d", cover.W, cover.H))
	}

	return favView{
		Kind:           favKindOf(mid),
		Portrait:       portrait,
		CoverAuto:      coverAuto,
		UlogID:         u.UlogID,
		UlogMid:        mid,
		HasLink:        link != "",
		Link:           link,
		Title:          name,
		TitleLang:      titleLang,
		ThumbKind:      thumbKind,
		Aspect:         aspect,
		NovelWithPic:   mid == 2 && itemPic != "",
		PicSrc:         resolveImg(r, itemPic),
		PicPlaceholder: placeholder,
		IsVod:          mid == 1,
		HasTag:         tagText != "",
		TagText:        tagText,
		TagLang:        tagLang,
		MetaISO:        isoFmt(r, u.UlogTime),
		MetaDay:        dayFmt(r, u.UlogTime),
		GoText:         goText,
		GoLang:         goLang,
		UnfavAria:      "取消收藏 " + name,
		LangVars:       langVarsJSON(name),
	}
}

// typeTagOf mirrors the template's type_name fallback chain: a non-empty
// item.type.type_name is used verbatim with no lang; otherwise the module
// default (mid 1/3/8 hardcoded, mid 2/12 via mac_module_label) supplies the
// text and its i18n key.
func typeTagOf(mid int, typeName string, r *Resolvers) (string, string) {
	if typeName != "" {
		return typeName, ""
	}
	switch mid {
	case 1:
		return "视频", "string_vod"
	case 3:
		return "专题", "string_topic"
	case 8:
		return "演员", "site_map_actor"
	case 2, 12:
		ml := moduleLabelOf(r, mid)
		return ml.Name, ml.Lang
	default:
		return "", ""
	}
}

// goTextOf mirrors the template's go_text/go_text_lang branch chain.
func goTextOf(mid int) (string, string) {
	switch mid {
	case 1:
		return "立即观看", "novel_banner_cta_watch"
	case 2:
		return "继续阅读", "string_continue_read"
	case 3:
		return "查看专题", "favs_go_view_topic"
	case 8:
		return "查看详情", "vod_view_detail"
	case 12:
		return "继续阅读", "string_continue_read"
	default:
		return "查看内容", "favs_go_view_content"
	}
}

// favKindOf mirrors the template's fav_kind derivation (1→vod, 2→novel,
// 12→manga, else default).
func favKindOf(mid int) string {
	switch mid {
	case 1:
		return "vod"
	case 2:
		return "novel"
	case 12:
		return "manga"
	default:
		return "default"
	}
}

func moduleLabelOf(r *Resolvers, mid int) ModuleLabel {
	if r != nil && r.ModuleLabel != nil {
		return r.ModuleLabel(mid)
	}
	return DefaultModuleLabels[mid]
}

func typeCoverOf(r *Resolvers, mid, typeID int) *TypeCover {
	if mid != 1 && mid != 2 && mid != 12 {
		return nil
	}
	if typeID <= 0 {
		return nil
	}
	if r != nil && r.TypeCover != nil {
		return r.TypeCover(typeID)
	}
	return nil
}

func resolveImg(r *Resolvers, pic string) string {
	if r != nil && r.ImgURL != nil {
		return r.ImgURL(pic)
	}
	return pic
}

func dayFmt(r *Resolvers, unix int64) string {
	if r != nil && r.DayFmt != nil {
		return r.DayFmt(unix)
	}
	if unix == 0 {
		return ""
	}
	return time.Unix(unix, 0).UTC().Format("2006-01-02 15:04:05")
}

func isoFmt(r *Resolvers, unix int64) string {
	if r != nil && r.ISOFmt != nil {
		return r.ISOFmt(unix)
	}
	return time.Unix(unix, 0).UTC().Format("2006-01-02T15:04:05-07:00")
}

// pageURL mirrors PageBuilderMacPaging::urlPage (and mac_url_page) with the
// default page separator "-": "-PAGELINK" → "-N" (N > 1) or "" (N == 1), then
// a bare "PAGELINK" → "N".
func pageURL(url string, num int) string {
	replacement := ""
	if num > 1 {
		replacement = defaultPageSp + strconv.Itoa(num)
	}
	url = strings.ReplaceAll(url, defaultPageSp+pagePlaceholder, replacement)
	url = strings.ReplaceAll(url, pagePlaceholder, strconv.Itoa(num))
	return url
}

// langVarsJSON mirrors the v11 `data-lang-vars='{"name": {{ item_name|json_encode }}}'`
// attribute payload.
func langVarsJSON(name string) string {
	b, err := json.Marshal(name)
	if err != nil {
		return `{"name": ""}`
	}
	return `{"name": ` + string(b) + `}`
}
