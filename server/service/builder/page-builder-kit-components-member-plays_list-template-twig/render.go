package playslisttemplate

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the plays_list template. Every dynamic value the component owns is
// escaped contextually by html/template (titles/tags/dates in text context,
// link/image/home URLs and the aspect-ratio/width styles in attribute/CSS
// context), so hostile play-record data cannot inject markup or an unsafe URL
// scheme. The four inline icon SVGs are static, data-independent markup
// reproduced verbatim from the v11 partials. The literal href="javascript:;"
// (the no-link fallback) is static template content reproduced from the v11
// Twig literal.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// pagePlaceholder / defaultPageSp mirror PageBuilderMacPaging (PAGE_PLACEHOLDER
// "PAGELINK" and DEFAULT_PAGE_SP "-"); mac_url_page always builds page URLs
// with the default page separator.
const (
	pagePlaceholder = "PAGELINK"
	defaultPageSp   = "-"
)

// playView is one resolved play-record row.
type playView struct {
	Kind     string // vod | novel | manga | default
	Portrait bool   // play_cover.orient == "v"
	// CoverAuto is the data-cover-auto value: "shape" (mid 1), "fit" (a
	// resolved cover on another mid), or "" (none).
	CoverAuto string
	UlogID    int
	UlogMid   int

	HasLink     bool
	Link        string // item.link (when non-empty; else the static javascript:;)
	SearchTitle string // item_name (final, "未知内容" fallback)

	Title     string // item_name (final, "未知内容" fallback)
	TitleLang string // "unknown_content" when the name was empty

	PicSrc         string
	PicPlaceholder string
	// Aspect is the aspect-ratio style value ("aspect-ratio: W / H") when a
	// category cover resolved, else "".
	Aspect template.CSS

	Pct          int  // the clamped watch percentage (0-100)
	HasProgress  bool // pct > 0 → thumb-progress + progressbar
	IsVod        bool // mid 1 → play badge when there is no progress
	ProgressAria string
	ProgressVars string // data-lang-vars JSON payload {"pct": N}
	BarCSS       template.CSS

	HasType  bool
	TypeText string
	TypeLang string

	HasEpBadge bool // ep_name non-empty && ep_total > 1
	EpName     string
	EpWatched  int
	EpTotal    int
	EpVars     string // data-lang-vars JSON payload {"done": X, "total": Y}

	HasEpOrdinal   bool // ep_num > 0 && !(ep_single && ep_num <= 1)
	EpNum          int
	EpUnitKey      string
	EpUnitFallback string

	HasWatchedAt bool
	WatchedAt    string

	MetaISO string // <time datetime>
	MetaDay string // visible mac_day text

	HasGroupIDs bool
	GroupIDs    string // data-ulog-ids (comma-joined group ids, when > 1)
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
	ShowClear bool // show_clear && has_rows

	Rows []playView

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

// Render executes the plays_list template into w for cfg. It mirrors the v11
// template: props are defaulted, the list/paging/empty-state are resolved, the
// per-row derivations are applied, and the shared pager is built from the
// paging object. It performs no I/O beyond writing to w.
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

	showClear := hasRows
	if cfg.Props.ShowClear != nil {
		showClear = *cfg.Props.ShowClear && hasRows
	}

	v := view{
		HasRows:   hasRows,
		ShowClear: showClear,
		HomeURL:   cfg.Path,
		Rows:      make([]playView, 0, len(cfg.Rows)),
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

// buildRow resolves one play-record row into its render view.
func buildRow(u Row, placeholder string, r *Resolvers) playView {
	item := u.Data
	mid := u.UlogMid

	link := item.Link

	rawName := item.Name
	name := rawName
	titleLang := ""
	if rawName == "" {
		name = "未知内容"
		titleLang = "unknown_content"
	}

	itemPic := strings.TrimSpace(item.Pic)

	tagText, tagLang := typeTagOf(mid, item.Type.TypeName, r)

	cover := typeCoverOf(r, mid, item.Type.TypeID)
	portrait := cover != nil && cover.Orient == OrientVertical

	coverAuto := ""
	if mid == 1 {
		coverAuto = "shape"
	} else if cover != nil {
		coverAuto = "fit"
	}

	var aspect template.CSS
	if cover != nil {
		aspect = template.CSS(fmt.Sprintf("aspect-ratio: %d / %d", cover.W, cover.H))
	}

	pct := computePct(u)
	watchedAt := ""
	if pct <= 0 && u.UlogPoint > 0 {
		watchedAt = watchedAtFormat(u.UlogPoint)
	}

	epWatched := episodeWatched(u)

	epSingle := u.Episode.Total <= 1
	epName := u.Episode.Name

	epNum := 0
	epUnitKey := ""
	epUnitFallback := ""
	if mid == 12 && u.UlogNid > 0 {
		epNum = u.UlogNid
		epUnitKey = "string_manga_hua"
		epUnitFallback = "话"
	} else if mid == 2 && u.UlogNid > 0 {
		epNum = u.UlogNid
		epUnitKey = "art_read_chapter_unit"
		epUnitFallback = "章"
	}

	hasEpBadge := epName != "" && !epSingle
	hasEpOrdinal := epNum > 0 && !(epSingle && epNum <= 1)

	groupIDs := ""
	hasGroupIDs := len(u.UlogGroupIDs) > 1
	if hasGroupIDs {
		groupIDs = joinInts(u.UlogGroupIDs)
	}

	return playView{
		Kind:           playKindOf(mid),
		Portrait:       portrait,
		CoverAuto:      coverAuto,
		UlogID:         u.UlogID,
		UlogMid:        mid,
		HasLink:        link != "",
		Link:           link,
		SearchTitle:    name,
		Title:          name,
		TitleLang:      titleLang,
		PicSrc:         resolveImg(r, itemPic),
		PicPlaceholder: placeholder,
		Aspect:         aspect,
		Pct:            pct,
		HasProgress:    pct > 0,
		IsVod:          mid == 1,
		ProgressAria:   fmt.Sprintf("观看进度 %d%%", pct),
		ProgressVars:   fmt.Sprintf(`{"pct": %d}`, pct),
		BarCSS:         template.CSS(fmt.Sprintf("width: %d%%", pct)),
		HasType:        tagText != "",
		TypeText:       tagText,
		TypeLang:       tagLang,
		HasEpBadge:     hasEpBadge,
		EpName:         epName,
		EpWatched:      epWatched,
		EpTotal:        u.Episode.Total,
		EpVars:         fmt.Sprintf(`{"done": %d, "total": %d}`, epWatched, u.Episode.Total),
		HasEpOrdinal:   hasEpOrdinal,
		EpNum:          epNum,
		EpUnitKey:      epUnitKey,
		EpUnitFallback: epUnitFallback,
		HasWatchedAt:   pct == 0 && watchedAt != "",
		WatchedAt:      watchedAt,
		MetaISO:        isoFmt(r, u.UlogTime),
		MetaDay:        dayFmt(r, u.UlogTime),
		HasGroupIDs:    hasGroupIDs,
		GroupIDs:       groupIDs,
	}
}

// computePct mirrors the template's watch-percentage derivation: an explicit
// ulog_watch_progress wins; otherwise round(ulog_point*100 / ulog_duration)
// with the sub-1-percent floor of 1; finally clamped to [0, 100].
func computePct(u Row) int {
	pct := 0
	if u.UlogWatchProgress > 0 {
		pct = u.UlogWatchProgress
	} else if u.UlogDuration > 0 {
		pct = roundHalfUp(u.UlogPoint*100, u.UlogDuration)
		if pct < 1 && u.UlogPoint > 0 {
			pct = 1
		}
	}
	if pct > 100 {
		pct = 100
	}
	if pct < 0 {
		pct = 0
	}
	return pct
}

// roundHalfUp rounds num/den to the nearest integer, half away from zero (the
// PHP round() Twig uses). num >= 0 and den > 0.
func roundHalfUp(num, den int) int {
	return int(math.Floor(float64(num)/float64(den) + 0.5))
}

// episodeWatched mirrors `u.episode_watched|default(ep_meta.watched|default(0))`:
// an explicit episode_watched (even 0) wins; otherwise episode.watched.
func episodeWatched(u Row) int {
	if u.EpisodeWatched != nil {
		return *u.EpisodeWatched
	}
	return u.Episode.Watched
}

// watchedAtFormat mirrors the template's `pct <= 0 and point > 0` position
// rendering: h:mm:ss when the position spans an hour, else m:ss.
func watchedAtFormat(point int) string {
	h := point / 3600
	m := (point % 3600) / 60
	s := point % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

// typeTagOf mirrors the template's type_name fallback chain: a non-empty
// item.type.type_name is used verbatim with no lang; otherwise the module
// default (mid 1/3 hardcoded, mid 2/12 via mac_module_label) supplies the text
// and its i18n key. Unlike favs_list, plays_list does not map mid 8 (actor).
func typeTagOf(mid int, typeName string, r *Resolvers) (string, string) {
	if typeName != "" {
		return typeName, ""
	}
	switch mid {
	case 1:
		return "视频", "string_vod"
	case 3:
		return "专题", "string_topic"
	case 2, 12:
		ml := moduleLabelOf(r, mid)
		return ml.Name, ml.Lang
	default:
		return "", ""
	}
}

// playKindOf mirrors the template's play_kind derivation (1→vod, 2→novel,
// 12→manga, else default).
func playKindOf(mid int) string {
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

// joinInts mirrors the v11 `u.ulog_group_ids|join(',')` attribute payload.
func joinInts(ids []int) string {
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, strconv.Itoa(id))
	}
	return strings.Join(parts, ",")
}
