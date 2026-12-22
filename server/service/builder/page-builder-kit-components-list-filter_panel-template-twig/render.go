package filterpanel

import (
	"embed"
	"html/template"
	"io"
	"strconv"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// Resolvers carry the runtime data and URL/active-state helpers the filter
// rows delegate to. Every function is optional; a nil seam degrades to a safe
// empty/neutral value (a row with no chips is dropped), never fabricating data.
type Resolvers struct {
	// Param holds the current filter params (mac_param_url). Field/sort/
	// top_types/links active-state compares against Param[field].
	Param map[string]string
	// Obj is the current category object (subtype/row-url mid + type_id).
	Obj *Obj
	// FieldItems resolves a field row's option list (mac_class/area/lang/
	// year/letter). nil yields no options.
	FieldItems func(field string) []Option
	// SubtypeItems resolves the subtype list (mac_type). nil yields no subtype
	// row.
	SubtypeItems func() []TypeItem
	// TopTypeItems resolves mac_top_types (top_types row). nil yields no row.
	TopTypeItems func() []TypeItem
	// TypeURL resolves mac_url_type(t, flag) for a subtype chip.
	TypeURL func(t TypeItem, flag string) string
	// AllURL resolves the subtype "全部" chip href.
	AllURL func() string
	// AllActive reports whether the subtype "全部" chip is active. nil means
	// active (no selection).
	AllActive func() bool
	// TypeActive reports whether subtype t is active. nil means never active.
	TypeActive func(t TypeItem) bool
	// RowURL resolves mac_filter_row_url(obj, param, row, field, val) for
	// field/sort/top_types chips. nil yields an empty href.
	RowURL func(row Row, field, val string) string
	// LinkURL resolves mac_url(route, params) for links-row chips (val "" is
	// the "全部" chip). nil yields an empty href.
	LinkURL func(row Row, val string) string
	// MapIndexResetURL resolves mac_url('map/index') for the map_index preset
	// default reset_url. nil yields "".
	MapIndexResetURL func() string
	// LangKnown mirrors mac_i18n_key(text, key). nil means "no i18n
	// dictionary" (no data-lang on labels).
	LangKnown func(text, key string) bool
}

// Config is the full render input for filter_panel.
type Config struct {
	Props     Props      `json:"props"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults (preset vod_show, nil resolvers).
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}

// chipView is one rendered chip.
type chipView struct {
	Href   string
	Active bool
	Soft   bool
	Lang   string
	Label  string
}

// rowView is one rendered filter row.
type rowView struct {
	Label     string
	LabelLang string
	Class     string
	Chips     []chipView
}

// view is the template data model.
type view struct {
	WrapperClass    string
	DataFilterPanel bool
	Rows            []rowView
	AdvancedToggle  bool
	AdvancedBadge   int
	AdvancedRows    []rowView
	ResetURL        string
	HasReset        bool
}

// Render executes the filter_panel template into w for cfg. It mirrors the v11
// template: preset/rows → row list, each row renders as a bili-filter chip row
// (label + chips + more toggle), the optional advanced panel (more_toggle) and
// the 清除筛选 reset link (reset_url + has_active). Rows with no chips are
// dropped, and the wrapper is omitted entirely when nothing renders. Every
// dynamic value is escaped contextually by html/template. It performs no I/O
// beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	p := cfg.Props.Normalize()

	rows := p.Rows
	if len(rows) == 0 {
		rows = DefaultRows(p.Preset, p.ShowLetter)
	}

	r := cfg.Resolvers
	if r == nil {
		r = &Resolvers{}
	}
	param := r.Param
	if param == nil {
		param = map[string]string{}
	}

	rowViews := make([]rowView, 0, len(rows))
	for _, row := range rows {
		if rv, ok := buildRow(r, param, row); ok {
			rowViews = append(rowViews, rv)
		}
	}

	// Advanced panel.
	advCount := 0
	for _, f := range p.AdvancedFields {
		if strings.TrimSpace(param[f]) != "" {
			advCount++
		}
	}
	advancedToggle := p.MoreToggle && len(p.AdvancedRows) > 0
	advancedRows := make([]rowView, 0, len(p.AdvancedRows))
	for _, row := range p.AdvancedRows {
		if rv, ok := buildRow(r, param, row); ok {
			advancedRows = append(advancedRows, rv)
		}
	}

	// Reset.
	resetURL := p.ResetURL
	if resetURL == "" && p.Preset == "map_index" && r.MapIndexResetURL != nil {
		resetURL = r.MapIndexResetURL()
	}
	hasReset := false
	if resetURL != "" {
		switch {
		case param["type"] != "" || param["area"] != "" || param["year"] != "" || param["class"] != "" || param["cate"] != "":
			hasReset = true
		case param["by"] != "" && param["by"] != "time":
			hasReset = true
		case advCount > 0:
			hasReset = true
		}
	}

	if len(rowViews) == 0 && !advancedToggle && !hasReset {
		return nil
	}

	v := view{
		WrapperClass:    p.WrapperClass,
		DataFilterPanel: p.MoreToggle,
		Rows:            rowViews,
		AdvancedToggle:  advancedToggle,
		AdvancedBadge:   advCount,
		AdvancedRows:    advancedRows,
		ResetURL:        resetURL,
		HasReset:        hasReset,
	}
	return tmpl.Execute(w, v)
}

// buildRow renders one row; the bool is false when the row produces no chips
// and should be dropped (mirrors `{% if chips_html|trim %}`).
func buildRow(r *Resolvers, param map[string]string, row Row) (rowView, bool) {
	chips, ok := buildChips(r, param, row)
	if !ok {
		return rowView{}, false
	}
	rv := rowView{Label: row.Label, Class: row.Class, Chips: chips}
	if row.LabelLang != "" && r.LangKnown != nil && r.LangKnown(row.Label, row.LabelLang) {
		rv.LabelLang = row.LabelLang
	}
	return rv, true
}

func buildChips(r *Resolvers, param map[string]string, row Row) ([]chipView, bool) {
	switch row.Type {
	case RowSubtype:
		return buildSubtypeChips(r, row)
	case RowField:
		return buildFieldChips(r, param, row)
	case RowTopTypes:
		return buildTopTypesChips(r, param, row)
	case RowLinks:
		return buildLinksChips(r, param, row)
	case RowSort:
		return buildSortChips(r, param, row)
	case RowCustom:
		return buildCustomChips(r, row)
	default:
		return nil, false
	}
}

func buildSubtypeChips(r *Resolvers, row Row) ([]chipView, bool) {
	if r.SubtypeItems == nil {
		return nil, false
	}
	types := r.SubtypeItems()
	if len(types) == 0 {
		return nil, false
	}
	flag := row.Flag
	if flag == "" {
		flag = "show"
	}

	allURL := ""
	if r.AllURL != nil {
		allURL = r.AllURL()
	}
	allActive := true
	if r.AllActive != nil {
		allActive = r.AllActive()
	}
	typeURL := func(t TypeItem) string { return "" }
	if r.TypeURL != nil {
		typeURL = func(t TypeItem) string { return r.TypeURL(t, flag) }
	}
	typeActive := func(t TypeItem) bool { return false }
	if r.TypeActive != nil {
		typeActive = r.TypeActive
	}
	soft := func(t TypeItem) bool { return strings.Contains(t.TypeName, "未分类") }

	chips := []chipView{{Href: allURL, Active: allActive, Lang: "vod_all", Label: "全部"}}
	for _, t := range types {
		if soft(t) {
			continue
		}
		chips = append(chips, chipView{Href: typeURL(t), Active: typeActive(t), Label: t.TypeName})
	}
	for _, t := range types {
		if !soft(t) {
			continue
		}
		chips = append(chips, chipView{Href: typeURL(t), Active: typeActive(t), Soft: true, Label: t.TypeName})
	}
	return chips, true
}

func buildFieldChips(r *Resolvers, param map[string]string, row Row) ([]chipView, bool) {
	field := row.Field
	cur := strings.TrimSpace(param[field])
	items := []Option(nil)
	if r.FieldItems != nil {
		items = r.FieldItems(field)
	}
	rowURL := func(val string) string { return "" }
	if r.RowURL != nil {
		rowURL = func(val string) string { return r.RowURL(row, field, val) }
	}

	var optionChips []chipView
	for _, it := range items {
		val := strings.TrimSpace(it.Value)
		if val == "" {
			continue
		}
		optionChips = append(optionChips, chipView{Href: rowURL(val), Active: cur == val, Label: val})
	}
	if len(optionChips) == 0 {
		return nil, false
	}
	chips := []chipView{{Href: rowURL(""), Active: cur == "", Lang: "string_show_all", Label: "全部"}}
	chips = append(chips, optionChips...)
	return chips, true
}

func buildTopTypesChips(r *Resolvers, param map[string]string, row Row) ([]chipView, bool) {
	field := row.Field
	if field == "" {
		field = "type"
	}
	cur := param[field]
	items := []TypeItem(nil)
	if r.TopTypeItems != nil {
		items = r.TopTypeItems()
	}
	if len(items) == 0 {
		return nil, false
	}
	rowURL := func(val string) string { return "" }
	if r.RowURL != nil {
		rowURL = func(val string) string { return r.RowURL(row, field, val) }
	}
	chips := []chipView{{Href: rowURL(""), Active: cur == "", Lang: "vod_all", Label: "全部"}}
	for _, t := range items {
		chips = append(chips, chipView{Href: rowURL(strconv.Itoa(t.TypeID)), Active: cur == strconv.Itoa(t.TypeID), Label: t.TypeName})
	}
	return chips, true
}

func buildLinksChips(r *Resolvers, param map[string]string, row Row) ([]chipView, bool) {
	field := row.Field
	cur := param[field]
	items := row.Options
	showAll := row.ShowAll
	if len(items) == 0 && !showAll {
		return nil, false
	}
	linkURL := func(val string) string { return "" }
	if r.LinkURL != nil {
		linkURL = func(val string) string { return r.LinkURL(row, val) }
	}
	var chips []chipView
	if showAll {
		chips = append(chips, chipView{Href: linkURL(""), Active: cur == "", Lang: "string_show_all", Label: "全部"})
	}
	for _, it := range items {
		chips = append(chips, chipView{Href: linkURL(it.Value), Active: cur == it.Value, Label: it.Label})
	}
	if len(chips) == 0 {
		return nil, false
	}
	return chips, true
}

func buildSortChips(r *Resolvers, param map[string]string, row Row) ([]chipView, bool) {
	field := row.Field
	if field == "" {
		field = "by"
	}
	cur := param[field]
	if cur == "" {
		cur = row.Default
	}
	if cur == "" {
		cur = "time"
	}
	options := row.Options
	if len(options) == 0 {
		return nil, false
	}
	rowURL := func(val string) string { return "" }
	if r.RowURL != nil {
		rowURL = func(val string) string { return r.RowURL(row, field, val) }
	}
	chips := make([]chipView, 0, len(options))
	for _, opt := range options {
		chips = append(chips, chipView{Href: rowURL(opt.Value), Active: cur == opt.Value, Lang: opt.LabelLang, Label: opt.Label})
	}
	return chips, true
}

func buildCustomChips(r *Resolvers, row Row) ([]chipView, bool) {
	options := row.Options
	if len(options) == 0 {
		return nil, false
	}
	chips := make([]chipView, 0, len(options))
	for _, opt := range options {
		chips = append(chips, chipView{Href: opt.Href, Active: opt.Active, Soft: opt.Soft, Lang: opt.LabelLang, Label: opt.Label})
	}
	return chips, true
}
