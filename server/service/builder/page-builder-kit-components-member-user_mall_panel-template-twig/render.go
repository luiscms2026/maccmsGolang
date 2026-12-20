package usermallpanel

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the user_mall_panel template. Every dynamic value the component owns
// is escaped contextually by html/template (goods names/types in text context,
// route URLs in href context, the numeric data-* attributes as typed
// ints/strings), so hostile goods data cannot inject markup or an unsafe URL
// scheme. The four modals (confirm/success/orders/card-redeem) and their
// static data-lang labels are data-independent markup reproduced verbatim from
// the v11 Twig; the script.js (a static asset, not bundled here) hydrates them
// at runtime.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// tabView is one fixed filter tab (the four tabs are hardcoded in the v11
// template).
type tabView struct {
	Value  string // data-um-tab value ("" = show all)
	Active bool
	Text   string
	Lang   string
}

// goodsView is one resolved goods card.
type goodsView struct {
	Type     string // raw mall_goods_type (card class suffix)
	SoldOut  bool   // stock <= 0
	TypeText string // resolved type tag text
	TypeLang string // resolved type tag lang ("" for unknown types)
	Name     string
	Points   int
	ID       int
	Stock    int
}

// pageNumView is one pager page number.
type pageNumView struct {
	Num int
	On  bool
}

// view is the fully-resolved template data model.
type view struct {
	UserPoints int
	Type       string // data-type
	Page       string // data-page
	PageCount  int    // data-pagecount (page_total defaulted to 1)
	Limit      int    // data-limit

	ExchangeURL string
	GoodsURL    string
	OrdersURL   string
	CheckinURL  string
	BuyURL      string
	UpgradeURL  string

	Tabs []tabView

	HasGoods bool // goods list non-empty (drives the empty-state hidden attr)
	Goods    []goodsView

	ShowPager   bool
	PageTotal   int
	PageCurrent int
	PagePrev    int
	PageNext    int
	PageNums    []pageNumView
}

// Render executes the user_mall_panel template into w for cfg. It mirrors the
// v11 template: props are (trivially) defaulted, the param/paging/user
// defaults are applied, the goods rows and tabs are resolved, and the Ajax
// pager is built from the paging object. It performs no I/O beyond writing to
// w.
func Render(w io.Writer, cfg Config) error {
	cfg = normalizeConfig(cfg)
	return tmpl.Execute(w, buildView(cfg))
}

// normalizeConfig fills empty render inputs with the kit defaults.
func normalizeConfig(cfg Config) Config {
	cfg.Props = cfg.Props.Normalize()
	if cfg.Page == "" {
		cfg.Page = "1"
	}
	if cfg.Limit == 0 {
		cfg.Limit = 20
	}
	return cfg
}

// buildView resolves the whole render model.
func buildView(cfg Config) view {
	paging := cfg.Paging
	hasGoods := len(cfg.Goods) > 0

	// data-pagecount mirrors `paging.page_total|default(1)`: 0/empty → 1.
	pageCount := paging.PageTotal
	if pageCount == 0 {
		pageCount = 1
	}
	pageCurrent := paging.PageCurrent
	if pageCurrent == 0 {
		pageCurrent = 1
	}

	v := view{
		UserPoints:  cfg.UserPoints,
		Type:        cfg.Type,
		Page:        cfg.Page,
		PageCount:   pageCount,
		Limit:       cfg.Limit,
		ExchangeURL: cfg.URLs.Exchange,
		GoodsURL:    cfg.URLs.Goods,
		OrdersURL:   cfg.URLs.Orders,
		CheckinURL:  cfg.URLs.Checkin,
		BuyURL:      cfg.URLs.Buy,
		UpgradeURL:  cfg.URLs.Upgrade,
		HasGoods:    hasGoods,
		Goods:       make([]goodsView, 0, len(cfg.Goods)),
		Tabs: []tabView{
			{Value: "", Active: cfg.Type == "", Text: "全部", Lang: "string_show_all"},
			{Value: "vip", Active: cfg.Type == "vip", Text: "VIP天数", Lang: "mall_type_vip"},
			{Value: "card", Active: cfg.Type == "card", Text: "充值卡密", Lang: "mall_type_card"},
			{Value: "download_quota", Active: cfg.Type == "download_quota", Text: "下载额度", Lang: "mall_type_download_quota"},
		},
	}

	for _, g := range cfg.Goods {
		v.Goods = append(v.Goods, buildGoods(g))
	}

	// The pager renders only when page_total > 1 (mirrors
	// `{% if paging.page_total|default(0) > 1 %}`).
	if paging.PageTotal > 1 {
		v.ShowPager = true
		v.PageTotal = paging.PageTotal
		v.PageCurrent = pageCurrent
		// page_prev / page_next default to 1 (mirrors `|default(1)`).
		v.PagePrev = paging.PagePrev
		if v.PagePrev == 0 {
			v.PagePrev = 1
		}
		v.PageNext = paging.PageNext
		if v.PageNext == 0 {
			v.PageNext = 1
		}
		for _, num := range paging.PageNum {
			v.PageNums = append(v.PageNums, pageNumView{
				Num: num,
				On:  num == pageCurrent,
			})
		}
	}

	return v
}

// buildGoods resolves one goods entry into its render view.
func buildGoods(g Goods) goodsView {
	text, lang := typeLabelOf(g.Type)
	return goodsView{
		Type:     g.Type,
		SoldOut:  g.Stock <= 0,
		TypeText: text,
		TypeLang: lang,
		Name:     g.Name,
		Points:   g.Points,
		ID:       g.ID,
		Stock:    g.Stock,
	}
}

// typeLabelOf mirrors the template's type-tag branch chain: vip/card/
// download_quota have a fixed label + i18n key; any other type renders
// verbatim with no lang.
func typeLabelOf(t string) (string, string) {
	switch t {
	case "vip":
		return "VIP天数", "mall_type_vip"
	case "card":
		return "充值卡密", "mall_type_card"
	case "download_quota":
		return "下载额度", "mall_type_download_quota"
	default:
		return t, ""
	}
}
