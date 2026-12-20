package userplogpanel

import (
	"embed"
	"html/template"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the user_plog_panel template. Every dynamic value the component owns
// is escaped contextually by html/template (the row title in text context, the
// tab/paging hrefs in URL attribute context, the datetime in attribute
// context), so hostile row data cannot inject markup or an unsafe URL scheme.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// pagePlaceholder / defaultPageSp mirror PageBuilderMacPaging (PAGE_PLACEHOLDER
// "PAGELINK" and DEFAULT_PAGE_SP "-"); mac_url_page always builds page URLs
// with the default page separator.
const (
	pagePlaceholder = "PAGELINK"
	defaultPageSp   = "-"
)

// DefaultAction is the member-center action the tabs link to
// (mac_url('user/plog', ...)); its clean-URL form is the fixed "/user/plog"
// route.
const DefaultAction = "/user/plog"

// typeLabel is one user_plog_type_N entry: the zh-Hans theme_lang fallback text
// and its i18n key.
type typeLabel struct {
	Text string
	Lang string
}

// typeLabels mirrors the v11 `_type_labels` map, with each theme_lang
// fallback literal as the Text and "user_plog_type_N" as the Lang.
var typeLabels = map[int]typeLabel{
	1:  {"金币充值", "user_plog_type_1"},
	2:  {"注册推广", "user_plog_type_2"},
	3:  {"访问推广", "user_plog_type_3"},
	4:  {"一级分销", "user_plog_type_4"},
	5:  {"二级分销", "user_plog_type_5"},
	6:  {"三级分销", "user_plog_type_6"},
	7:  {"金币开通会员", "user_plog_type_7"},
	8:  {"金币购买内容", "user_plog_type_8"},
	9:  {"金币提现", "user_plog_type_9"},
	10: {"签到里程碑奖励", "user_plog_type_10"},
	11: {"任务/签到奖励", "user_plog_type_11"},
	12: {"商城兑换", "user_plog_type_12"},
	13: {"秒杀", "user_plog_type_13"},
	14: {"注册赠送积分", "user_plog_type_14"},
	15: {"邀请里程碑奖励", "user_plog_type_15"},
	16: {"秒杀到账", "user_plog_type_16"},
}

// incomeTypes mirrors the v11 `_income_types` set: these type codes count as
// income when the points value is zero (the tie-breaker).
var incomeTypes = map[int]struct{}{
	1: {}, 2: {}, 3: {}, 4: {}, 5: {}, 6: {},
	10: {}, 11: {}, 14: {}, 15: {}, 16: {},
}

// rowView is one resolved list item.
type rowView struct {
	Title     string // the h3 text (remark, type label, or empty)
	TitleLang string // data-lang key (user_plog_type_N); "" for remark/unknown
	// PointsSign is the explicit sign prefix: "+", "-", or "" (zero).
	PointsSign string
	// PointsAbs is the absolute points value.
	PointsAbs int
	// Income drives the pb-plog__points--income / --expense modifier.
	Income bool

	MetaISO string // <time datetime>
	MetaDay string // visible mac_day text
}

// pageNumView is one pager page number.
type pageNumView struct {
	Num int
	URL string
	On  bool
}

// view is the fully-resolved template data model.
type view struct {
	HasRows bool

	AllOn     bool
	IncomeOn  bool
	ExpenseOn bool

	AllURL     string
	IncomeURL  string
	ExpenseURL string

	Rows []rowView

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

// Render executes the user_plog_panel template into w for cfg. It mirrors the
// v11 template: props are (trivially) defaulted, the filter tabs and active
// highlight are derived, the rows/paging/empty-state are resolved, and the
// shared pager is built from the paging object. It performs no I/O beyond
// writing to w.
func Render(w io.Writer, cfg Config) error {
	cfg = normalizeConfig(cfg)
	return tmpl.Execute(w, buildView(cfg))
}

// normalizeConfig fills empty render inputs with the kit defaults and trims
// the filter exactly like the v11 param.filter|default(empty)|trim.
func normalizeConfig(cfg Config) Config {
	cfg.Props = cfg.Props.Normalize()
	cfg.Filter = strings.TrimSpace(cfg.Filter)
	return cfg
}

// buildView resolves the whole render model.
func buildView(cfg Config) view {
	hasRows := len(cfg.Rows) > 0

	v := view{
		HasRows:    hasRows,
		AllOn:      cfg.Filter == "",
		IncomeOn:   cfg.Filter == "income",
		ExpenseOn:  cfg.Filter == "expense",
		AllURL:     tabURL(cfg.Resolvers, ""),
		IncomeURL:  tabURL(cfg.Resolvers, "income"),
		ExpenseURL: tabURL(cfg.Resolvers, "expense"),
		Rows:       make([]rowView, 0, len(cfg.Rows)),
	}
	for _, p := range cfg.Rows {
		v.Rows = append(v.Rows, buildRow(p, cfg.Resolvers))
	}

	paging := cfg.Paging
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

// buildRow resolves one plog row into its render view.
func buildRow(p Row, r *Resolvers) rowView {
	income := isIncome(p.PlogType, p.PlogPoints)
	title, titleLang := titleOf(p)

	return rowView{
		Title:      title,
		TitleLang:  titleLang,
		PointsSign: signOf(p.PlogPoints),
		PointsAbs:  absInt(p.PlogPoints),
		Income:     income,
		MetaISO:    isoFmt(r, p.PlogTime),
		MetaDay:    dayFmt(r, p.PlogTime),
	}
}

// isIncome mirrors the v11 `_income = _pts > 0 or (_pts == 0 and _ptype in
// _income_types)`: a positive value is income, a negative value is expense, and
// a zero value falls back to the type-code tie-breaker.
func isIncome(ptype, pts int) bool {
	if pts > 0 {
		return true
	}
	if pts < 0 {
		return false
	}
	_, ok := incomeTypes[ptype]
	return ok
}

// titleOf mirrors the template's title branch chain: a non-empty trimmed remark
// is used verbatim with no data-lang; otherwise the type label (with its
// data-lang key) if the code is known; otherwise an empty title.
func titleOf(p Row) (text, lang string) {
	remarks := strings.TrimSpace(p.PlogRemarks)
	if remarks != "" {
		return remarks, ""
	}
	if l, ok := typeLabels[p.PlogType]; ok {
		return l.Text, l.Lang
	}
	return "", ""
}

// signOf mirrors the template's `{% if _pts > 0 %}+{% elseif _pts < 0 %}-{% endif %}`.
func signOf(pts int) string {
	switch {
	case pts > 0:
		return "+"
	case pts < 0:
		return "-"
	default:
		return ""
	}
}

// absInt returns the absolute value (the v11 `|abs` filter). Points values are
// small ledger deltas, so the MinInt overflow is not a practical concern.
func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// tabURL resolves mac_url('user/plog', {filter}) via the resolver; a nil
// resolver falls back to DefaultURL.
func tabURL(r *Resolvers, filter string) string {
	if r != nil && r.URL != nil {
		return r.URL(filter)
	}
	return DefaultURL(filter)
}

// DefaultURL returns the kit default tab href, mirroring v11 mac_url for the
// fixed user/plog route: "/user/plog" with no query, and "/user/plog?filter=N"
// for the income/expense tabs (the v11 clean() drops empty values, so an empty
// filter yields no query).
func DefaultURL(filter string) string {
	if filter == "" {
		return DefaultAction
	}
	return DefaultAction + "?filter=" + url.QueryEscape(filter)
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
