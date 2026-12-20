package usermallpanel

// Goods is one resolved mall goods object (g in goods_list). It is
// self-contained: this package imports no domain model. The v11 controller
// assigns each list entry as
// {mall_goods_id, mall_goods_name, mall_goods_type, mall_goods_points,
// mall_goods_stock} — this package reads only the fields the template consumes.
type Goods struct {
	// ID is mall_goods_id (the goods identity, used by data-um-exchange
	// data-id). 0 = unset (a 0-id goods still renders its card, but the JS
	// exchange handler ignores it).
	ID int `json:"mall_goods_id"`
	// Name is mall_goods_name (the goods title). Empty renders an empty name.
	Name string `json:"mall_goods_name"`
	// Type is mall_goods_type: "vip", "card", "download_quota" or an arbitrary
	// unknown type (rendered verbatim as the type tag, no lang key).
	Type string `json:"mall_goods_type"`
	// Points is mall_goods_points (the exchange cost in coins).
	Points int `json:"mall_goods_points"`
	// Stock is mall_goods_stock (remaining stock; <= 0 marks the card sold-out
	// and disables the exchange button).
	Stock int `json:"mall_goods_stock"`
}

// Paging mirrors the __PAGING__ object the template reads for the goods pager.
// It carries only the fields the template consumes; the pager is an in-place
// Ajax pager (href="javascript:;" + data-um-goods-page) rather than the
// mac_url_page builder used by favs_list, so there is no page_url/page_sp.
type Paging struct {
	// PageTotal is page_total (drives data-pagecount and pager visibility; the
	// pager renders only when > 1).
	PageTotal int `json:"page_total"`
	// PageCurrent is page_current (the active page number).
	PageCurrent int `json:"page_current"`
	// PagePrev / PageNext are the prev/next page numbers (default 1).
	PagePrev int `json:"page_prev"`
	PageNext int `json:"page_next"`
	// PageNum is the page-number list (page_num).
	PageNum []int `json:"page_num"`
}

// URLs carries the resolved mac_url route values the template reads. They are
// SSR/theme/shared concerns (route resolution) supplied by the bridge; empty
// values render an empty href, and the v11 script degrades to a "请求失败"
// toast when it needs a missing URL.
type URLs struct {
	// Exchange is mac_url('user/ajax_mall_exchange') (the goods exchange POST
	// endpoint).
	Exchange string `json:"exchange"`
	// Goods is mac_url('user/ajax_mall_goods') (the goods list JSON endpoint).
	Goods string `json:"goods"`
	// Orders is mac_url('user/ajax_mall_orders') (the orders list JSON
	// endpoint).
	Orders string `json:"orders"`
	// Checkin is mac_url('user/checkin') (the daily checkin link).
	Checkin string `json:"checkin"`
	// Buy is mac_url('user/buy') (the card redeem POST endpoint).
	Buy string `json:"buy"`
	// Upgrade is mac_url('user/upgrade') (the recharge-center link).
	Upgrade string `json:"upgrade"`
}

// Config is the full render input for user_mall_panel: the designer props
// (empty), the controller-assigned goods list / __PAGING__ / param.type /
// param.page / param.limit, the user points (user.user_points), and the
// resolved route URLs.
type Config struct {
	Props  Props   `json:"props"`
	Goods  []Goods `json:"goods_list"`
	Paging Paging  `json:"__paging__"`

	// Type is param.type (the active goods filter: "" = all, or one of
	// vip/card/download_quota). It drives data-type and the active tab.
	Type string `json:"type,omitempty"`
	// Page is param.page (the current page, rendered into data-page). Empty
	// defaults to "1" (the v11 `param.page|default('1')`).
	Page string `json:"page,omitempty"`
	// Limit is param.limit (the goods page size, rendered into data-limit).
	// 0 defaults to 20 (the v11 `param.limit|default(20)`).
	Limit int `json:"limit,omitempty"`
	// UserPoints is user.user_points (the member's current coin balance).
	UserPoints int `json:"user_points"`

	// URLs are the resolved route URLs; empty = degrade (see URLs).
	URLs URLs `json:"urls"`
}

// DefaultConfig returns the kit defaults: the component.json props (empty), no
// goods, zero paging, type "", page "1", limit 20, zero points and empty URLs.
func DefaultConfig() Config {
	return Config{
		Props: DefaultProps(),
		Page:  "1",
		Limit: 20,
	}
}
