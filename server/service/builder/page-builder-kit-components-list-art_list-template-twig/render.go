package artlist

import (
	"bytes"
	"embed"
	"html/template"
	"io"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// view is the template data model. Body is the pre-rendered list markup (grid,
// rows or split) and the footer is the list_footer (paging + empty-state),
// both injected verbatim.
type view struct {
	Body   template.HTML
	Footer template.HTML
}

// Render executes the art_list template into w for cfg. It mirrors the v11
// template: props are defaulted/clamped via Normalize, by/order prefer the
// request params, num grid-rounds when paging + non-list, type resolves via
// pb_list_type_id, and the list body is dispatched (rows / split / cover grid)
// through the shared partials. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	return tmpl.Execute(w, buildView(cfg))
}

func buildView(cfg Config) view {
	p := cfg.Props.Normalize()
	by := requestBy(cfg.Context, p)
	order := requestOrder(cfg.Context, p)
	typeID := p.typeID(cfg.Context.TypeID)

	num := p.Num
	if p.Paging && p.Render != RenderList {
		num = gridPagingNum(num)
	}

	body := renderBody(cfg, p, typeID, by, order)
	footer := renderFooter(cfg, p)

	return view{Body: body, Footer: footer}
}

// requestBy mirrors `param.by|default(props.by|default('time'))`.
func requestBy(c Context, p Props) string {
	if v := strings.TrimSpace(c.By); v != "" {
		return v
	}
	return p.By
}

// requestOrder mirrors `param.order` (lowercased, coerced to desc/asc) falling
// back to props.order.
func requestOrder(c Context, p Props) string {
	v := strings.ToLower(strings.TrimSpace(c.Order))
	if v != OrderAsc && v != OrderDesc {
		return p.Order
	}
	return v
}

func renderBody(cfg Config, p Props, typeID int, by, order string) template.HTML {
	items := cfg.Items
	if len(items) == 0 {
		return ""
	}

	textOnly := effectiveTextOnly(p)
	layoutMode := ""
	if p.TextOnly == nil && p.Render != RenderList && typeID > 0 {
		if cfg.Resolvers != nil && cfg.Resolvers.TypeLayout != nil && cfg.Resolvers.LayoutMode != nil {
			layout := cfg.Resolvers.TypeLayout(typeID)
			layoutMode = cfg.Resolvers.LayoutMode(layout, items)
			if layoutMode == LayoutText {
				textOnly = true
			}
		}
	}

	useList := p.Render == RenderList || textOnly
	if useList {
		novelHome := p.ListVariant == ListVariantNovelHome || (layoutMode == LayoutText && typeID > 0)
		return renderRows(cfg, items, RowOpts{TextOnly: textOnly, NovelHome: novelHome}, layoutMode == LayoutText)
	}

	if typeID == 0 && p.TextOnly == nil {
		return renderSplit(cfg, items, typeID)
	}

	return renderGrid(cfg, items, typeID)
}

// effectiveTextOnly mirrors `props.text_only is defined ? props.text_only :
// (render == 'list')`.
func effectiveTextOnly(p Props) bool {
	if p.TextOnly != nil {
		return *p.TextOnly
	}
	return p.Render == RenderList
}

func renderRows(cfg Config, items []Item, opts RowOpts, layoutText bool) template.HTML {
	var buf bytes.Buffer
	if cfg.Resolvers == nil || cfg.Resolvers.Row == nil {
		return ""
	}
	for _, it := range items {
		if err := cfg.Resolvers.Row(&buf, it, opts); err != nil {
			continue
		}
	}
	novelHomeCls := ""
	if opts.NovelHome {
		novelHomeCls = " rows--art-novel-home"
	}
	layoutTextCls := ""
	if layoutText {
		layoutTextCls = " rows--art-layout-text"
	}
	attrs := ""
	if layoutText {
		attrs = ` data-layout="text"`
	}
	return template.HTML(`<div class="rows rows--art-text` + novelHomeCls + layoutTextCls + `"` + attrs + `>` + buf.String() + `</div>`)
}

func renderSplit(cfg Config, items []Item, typeID int) template.HTML {
	if cfg.Resolvers == nil || cfg.Resolvers.TypeLayout == nil {
		return renderGrid(cfg, items, typeID)
	}
	var coverItems, textItems []Item
	for _, it := range items {
		tid := itemTypeID(it)
		if cfg.Resolvers.TypeLayout(tid) == LayoutText {
			textItems = append(textItems, it)
		} else {
			coverItems = append(coverItems, it)
		}
	}
	if len(textItems) == 0 {
		return renderGrid(cfg, items, typeID)
	}

	var out bytes.Buffer
	if len(coverItems) > 0 {
		out.WriteString(string(renderGrid(cfg, coverItems, typeID)))
	}
	if cfg.Resolvers.TextCols != nil {
		var b bytes.Buffer
		if err := cfg.Resolvers.TextCols(&b, textItems, cfg.Props.ColNum); err == nil {
			out.WriteString(b.String())
		}
	}
	return template.HTML(out.String())
}

func renderGrid(cfg Config, items []Item, typeID int) template.HTML {
	var cp coverProps
	if cfg.Resolvers != nil && cfg.Resolvers.Cover != nil {
		cp = coverPropsOf(cfg.Resolvers.Cover(typeID), cfg.Props)
	} else {
		cp = coverPropsOf(nil, cfg.Props)
	}
	cls := coverClasses(cp)
	style := coverStyle(cp)

	var buf bytes.Buffer
	if cfg.Resolvers != nil && cfg.Resolvers.Card != nil {
		for _, it := range items {
			if err := cfg.Resolvers.Card(&buf, it); err != nil {
				continue
			}
		}
	}
	attrs := ""
	if style != "" {
		attrs = ` style="` + style + `"`
	}
	return template.HTML(`<div class="bili-grid pb-art-list ` + cls + `"` + attrs + `>` + buf.String() + `</div>`)
}

func renderFooter(cfg Config, p Props) template.HTML {
	emptyTitle, emptyLang := emptyProps(p)
	var buf bytes.Buffer
	if cfg.Resolvers != nil && cfg.Resolvers.Paging != nil && p.Paging {
		_ = cfg.Resolvers.Paging(&buf)
	}
	if cfg.Resolvers != nil && cfg.Resolvers.Empty != nil {
		preset := ""
		if p.Paging {
			preset = "filter"
		}
		_ = cfg.Resolvers.Empty(&buf, EmptyProps{Preset: preset, Title: emptyTitle, TitleLang: emptyLang})
	}
	return template.HTML(buf.String())
}

func emptyProps(p Props) (title, lang string) {
	title = p.EmptyTitle
	if title == "" {
		if p.Paging {
			title, lang = EmptyTitleFilter, EmptyLangFilter
		} else {
			title, lang = EmptyTitleDefault, EmptyLangDefault
		}
	} else {
		lang = p.EmptyTitleLang
	}
	return title, lang
}

// itemTypeID extracts the type_id from an item (for the cross-category split).
// Items are opaque (any); it reads the "type_id" field when the item is a map.
func itemTypeID(it Item) int {
	switch m := it.(type) {
	case map[string]any:
		if v, ok := m["type_id"]; ok {
			switch n := v.(type) {
			case int:
				return n
			case float64:
				return int(n)
			case string:
				return atoiSafe(n)
			}
		}
		return 0
	case map[string]string:
		if v, ok := m["type_id"]; ok {
			return atoiSafe(v)
		}
		return 0
	default:
		return 0
	}
}

func atoiSafe(s string) int {
	n := 0
	for _, r := range strings.TrimSpace(s) {
		if r < '0' || r > '9' {
			break
		}
		n = n*10 + int(r-'0')
	}
	return n
}
