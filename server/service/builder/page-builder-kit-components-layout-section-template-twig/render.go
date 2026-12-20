package section

import (
	"bytes"
	"embed"
	"html/template"
	"io"
	"strconv"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the section template. Every dynamic value is escaped contextually by
// html/template (title/aria text in text context, more/sort/icon URLs in URL
// context), so a hostile title, more_url or resolved URL cannot inject markup.
// The only verbatim injections are the child-block HTML (RenderChild owns
// escaping) and the inline sort-icon SVG bodies (static constants).
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// sortDef is one sort option (value/label/lang/icon), mirroring the
// template.twig hard-coded sort_defs entries.
type sortDef struct {
	Value string
	Label string
	Lang  string
	Icon  string
}

var (
	sortHitsWeek  = sortDef{"hits_week", "周热度", "string_sort_hits_week", "sort-hits-week"}
	sortHitsMonth = sortDef{"hits_month", "月热度", "string_sort_hits_month", "sort-hits-month"}
	sortHits      = sortDef{"hits", "总热度", "string_sort_hits", "sort-hits"}
	sortEpisodes  = sortDef{"episodes", "集数排序", "string_sort_episodes", "sort-episodes"}
	sortDuration  = sortDef{"duration", "时长排序", "string_sort_duration", "sort-duration"}
)

// sortIconSVG are the inline SVG bodies for the sort-link icons, taken verbatim
// from the v11 page-builder-kit/components/layout/section/icons/*.inline.twig
// files (mode "inline", currentColor). They are static, so they are emitted as
// trusted template.HTML (there is no dynamic content in them).
var sortIconSVG = map[string]template.HTML{
	"sort-hits-week":  `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M8 2v4"/><path d="M16 2v4"/><rect width="18" height="18" x="3" y="4" rx="2"/><path d="M3 10h18"/><path d="M6 14h2"/><path d="M10 14h2"/><path d="M14 14h2"/><path d="M18 14h0"/></svg>`,
	"sort-hits-month": `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M8 2v4"/><path d="M16 2v4"/><rect width="18" height="18" x="3" y="4" rx="2"/><path d="M3 10h18"/><path d="M7 14h.01"/><path d="M11 14h.01"/><path d="M15 14h.01"/><path d="M7 18h.01"/><path d="M11 18h.01"/><path d="M15 18h.01"/></svg>`,
	"sort-hits":       `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M13 2L4.5 13.5H11L10 22l8.5-11.5H13L13 2z"/></svg>`,
	"sort-duration":   `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/></svg>`,
	"sort-episodes":   `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="16" rx="2"/><path d="M8 4v16M16 4v16M3 9h5M3 15h5M16 9h5M16 15h5"/></svg>`,
}

// iconForName maps a props.icon value to the head icon name/modifier pair the
// template computes (template.twig `{% if props.icon == 'fire' %}...{% endif %}`).
// The zero/unknown value yields the "film"/"type" default (never rendered when
// show_icon is false).
func iconForName(name string) (iconName, iconMod string) {
	switch name {
	case IconFire:
		return "star", "hot"
	case IconBook:
		return "channel-manga", "art"
	case IconCollection:
		return "channel-topic", "c2"
	case IconBarChart:
		return "channel-rank", "hot"
	case IconNewspaper:
		return "channel-gbook", "art"
	case IconBroadcast:
		return "channel-live", "hot"
	default:
		return "film", "type"
	}
}

// sortLinkView is one rendered sort link for the template.
type sortLinkView struct {
	Href     string
	Label    string
	Lang     string // data-lang key on the label ("" = none)
	IconName string // icon class suffix ("" = no icon)
	IconHTML template.HTML
	Active   bool
	Order    string // "asc"/"desc"/"" (only when active)
}

// view is the template data model.
type view struct {
	Card     bool
	ShowHead bool
	HeadID   string

	ShowIcon      bool
	IconMod       string
	IconName      string
	IconURL       string
	Title         string
	TitleDataLang string

	HasSort      bool
	SortAria     string
	SortAriaLang string
	SortLinks    []sortLinkView

	ShowMoreLink bool
	MoreHref     string

	Children []template.HTML
}

// Render executes the section template into w for cfg. It mirrors the v11
// template: the props default chain is applied, the title/icon/variant/sec_id
// are resolved, the 更多 link and sort-link list are built (via the shared
// resolvers), the body children are rendered through Resolvers.RenderChild, and
// every dynamic value is escaped by html/template. It performs no I/O beyond
// writing to w.
func Render(w io.Writer, cfg Config) error {
	v, err := buildView(cfg)
	if err != nil {
		return err
	}
	return tmpl.Execute(w, v)
}

// buildView computes the render model for cfg. It returns an error only when a
// child block renderer fails (a shared block include error, like Twig's).
func buildView(cfg Config) (view, error) {
	p := cfg.Props
	ctx := cfg.Context

	card := p.Variant == VariantCard
	isTypeName := p.TitleMode == TitleModeTypeName

	// _sec_title / _sec_fallback_key (template.twig title_mode block).
	secTitle := p.Title
	fallbackKey := ""
	if isTypeName {
		if tn := ctx.TypeName; tn != "" {
			secTitle = tn
		} else if p.Title != "" {
			secTitle = p.Title
		} else {
			secTitle = "分类内容"
			fallbackKey = "string_type_content"
		}
	}

	// sec_id.
	secID := "pb-type"
	if !isTypeName {
		base := p.Title
		if base == "" {
			base = p.TitleKey
		}
		if base == "" {
			base = "sec"
		}
		secID = "pb-" + strings.ToLower(strings.ReplaceAll(base, " ", "-"))
	}

	// show_more is "is defined ? value : true".
	showMore := p.ShowMore == nil || *p.ShowMore

	headSort := p.HeadSort
	sortRoute := p.SortRoute
	if sortRoute == "" {
		sortRoute = SortRouteShow
	}

	// 更多 link derivation.
	moreHref := ""
	if showMore && len(cfg.Body) > 0 && blockComponent(cfg.Body[0]) != "" && headSort == "" {
		if r := cfg.Resolvers; r != nil && r.MoreURL != nil {
			moreHref = strings.TrimSpace(r.MoreURL(cfg.Body[0]))
		}
	}
	if showMore && moreHref == "" && p.MoreURL != "" && headSort == "" {
		switch p.MoreURL {
		case "art/show", "art/type":
			if r := cfg.Resolvers; r != nil && r.TopTypes != nil {
				if tops := r.TopTypes(2, 1); len(tops) > 0 {
					if r.TypeURL != nil {
						moreHref = r.TypeURL(tops[0], URLParams{By: "time"}, SortRouteShow)
					}
				} else if r.URL != nil {
					moreHref = r.URL("art/search", URLParams{})
				}
			}
		default:
			if r := cfg.Resolvers; r != nil && r.URL != nil {
				moreHref = r.URL(p.MoreURL, URLParams{})
			}
		}
	}

	sortLinks := buildSortLinks(cfg, headSort, sortRoute)

	showIcon := p.Icon != ""
	iconName, iconMod := iconForName(p.Icon)

	// title display + i18n key resolution (sec_head.twig).
	titleLang := p.TitleKey
	if titleLang == "" {
		titleLang = fallbackKey
	}
	titleDisplay := secTitle
	if titleDisplay == "" && titleLang != "" {
		if r := cfg.Resolvers; r != nil && r.LangDefault != nil {
			titleDisplay = r.LangDefault(titleLang)
		}
	}
	titleDataLang := ""
	if titleLang != "" {
		if r := cfg.Resolvers; r != nil && r.I18nKey != nil && r.I18nKey(titleDisplay, titleLang) != "" {
			titleDataLang = titleLang
		}
	}

	// sort nav aria (sec_head.twig sort_aria / sort_aria_lang).
	sortAria := p.SortAria
	if sortAria == "" {
		sortAria = "排序"
	}
	sortAriaLang := ""
	if p.SortAria == "" {
		sortAriaLang = "string_px"
	}

	showHead := secTitle != "" || showIcon
	showMoreLink := len(sortLinks) == 0 && moreHref != "" && secTitle != ""

	iconURL := ctx.PathTpl + "page-builder-components/section/icons/" + iconName + ".svg"

	// Render the body children through the shared block renderer.
	children, err := renderChildren(cfg)
	if err != nil {
		return view{}, err
	}

	return view{
		Card:     card,
		ShowHead: showHead,
		HeadID:   secID,

		ShowIcon:      showIcon,
		IconMod:       iconMod,
		IconName:      iconName,
		IconURL:       iconURL,
		Title:         titleDisplay,
		TitleDataLang: titleDataLang,

		HasSort:      len(sortLinks) > 0,
		SortAria:     sortAria,
		SortAriaLang: sortAriaLang,
		SortLinks:    sortLinks,

		ShowMoreLink: showMoreLink,
		MoreHref:     moreHref,

		Children: children,
	}, nil
}

// buildSortLinks mirrors the template.twig head_sort block: it builds the
// hits_week/hits_month(/hits) options, appends the episodes/duration option per
// type_vod_length_sort, computes each link's active state from param.by/order,
// and resolves the href through mac_url / mac_url_type.
func buildSortLinks(cfg Config, headSort, sortRoute string) []sortLinkView {
	if headSort != HeadSortVodShow && headSort != HeadSortVodIndex && headSort != HeadSortContentShow {
		return nil
	}
	param := cfg.Context.Param

	curBy := strings.TrimSpace(param.By)
	curOrder := strings.ToLower(strings.TrimSpace(param.Order))
	if curOrder != "asc" && curOrder != "desc" {
		curOrder = "desc"
	}

	carry := URLParams{
		State:   param.State,
		Area:    param.Area,
		Year:    param.Year,
		Lang:    param.Lang,
		Letter:  param.Letter,
		Class:   param.Class,
		Version: param.Version,
		WD:      param.WD,
		Type:    param.Type,
		Cate:    param.Cate,
		Page:    1,
	}

	typeForURL := TypeInfo{TypeID: cfg.Context.TypeID, TypeMid: cfg.Context.TypeMid}
	if typeForURL.TypeMid == 0 {
		typeForURL.TypeMid = cfg.Context.Mid
	}
	if typeForURL.TypeMid == 0 {
		typeForURL.TypeMid = 1
	}

	// type_vod_length_sort(sort_route == 'index' ? 0 : obj.type_id).
	lengthSortID := cfg.Context.TypeID
	if sortRoute == SortRouteIndex {
		lengthSortID = 0
	}
	lengthSort := "hide"
	if r := cfg.Resolvers; r != nil && r.LengthSort != nil {
		lengthSort = r.LengthSort(lengthSortID)
	}
	var lengthDef *sortDef
	switch lengthSort {
	case "episodes":
		lengthDef = &sortEpisodes
	case "duration":
		lengthDef = &sortDuration
	default: // "hide" or unknown
		lengthDef = nil
	}

	defs := []sortDef{sortHitsWeek, sortHitsMonth}
	if headSort != HeadSortVodIndex {
		defs = append(defs, sortHits)
	}
	if lengthDef != nil {
		defs = append(defs, *lengthDef)
	}

	links := make([]sortLinkView, 0, len(defs))
	for _, opt := range defs {
		isActive := curBy == opt.Value
		nextOrder := "desc"
		if isActive && curOrder == "desc" {
			nextOrder = "asc"
		}

		params := carry
		params.By = opt.Value
		params.Order = nextOrder

		href := ""
		if sortRoute == SortRouteIndex {
			if r := cfg.Resolvers; r != nil && r.URL != nil {
				href = r.URL("vod/index", params)
			}
		} else {
			if r := cfg.Resolvers; r != nil && r.TypeURL != nil {
				href = r.TypeURL(typeForURL, params, sortRoute)
			}
		}

		order := ""
		if isActive {
			order = curOrder
		}

		labelLang := ""
		if opt.Lang != "" {
			if r := cfg.Resolvers; r != nil && r.I18nKey != nil && r.I18nKey(opt.Label, opt.Lang) != "" {
				labelLang = opt.Lang
			}
		}

		links = append(links, sortLinkView{
			Href:     href,
			Label:    opt.Label,
			Lang:     labelLang,
			IconName: opt.Icon,
			IconHTML: sortIconSVG[opt.Icon],
			Active:   isActive,
			Order:    order,
		})
	}
	return links
}

// renderChildren renders the body slot children through the shared block
// renderer (page_builder/block.twig). A nil renderer renders an empty body (the
// shared renderer unavailable). Each child is written to a buffer and injected
// as already-safe HTML; a renderer error aborts the whole render.
func renderChildren(cfg Config) ([]template.HTML, error) {
	if cfg.Resolvers == nil || cfg.Resolvers.RenderChild == nil {
		return nil, nil
	}
	out := make([]template.HTML, 0, len(cfg.Body))
	for j, child := range cfg.Body {
		var buf bytes.Buffer
		path := cfg.PBPath + "/body/" + strconv.Itoa(j)
		if err := cfg.Resolvers.RenderChild(&buf, child, path); err != nil {
			return nil, err
		}
		out = append(out, template.HTML(buf.String()))
	}
	return out, nil
}
