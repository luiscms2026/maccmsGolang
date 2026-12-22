package vodlistnp2

import (
	"bytes"
	"embed"
	"html/template"
	"io"
	"strconv"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// iconSVGs are the component-local row-title icons (the v11 row_title.twig
// SVGs).
var iconSVGs = map[string]string{
	"film":    `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="2" y="5" width="20" height="14" rx="2"/><path d="M7 5v14M17 5v14M2 10h20M2 14h20"/></svg>`,
	"clapper": `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M4 11h16v8a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2v-8Z"/><path d="m4 11 2.5-6.5 3.5 1.5L7.5 11"/><path d="m10 6.5 3.5 1.5L11 13"/><path d="m15.5 8.5 3.5 1.5L16.5 15"/><path d="M4 15h16"/></svg>`,
	"spark":   `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3v3M12 18v3M3 12h3M18 12h3M5.6 5.6l2.1 2.1M16.3 16.3l2.1 2.1M18.4 5.6l-2.1 2.1M7.7 16.3l-2.1 2.1"/><circle cx="12" cy="12" r="3.2"/></svg>`,
	"star":    `<svg viewBox="0 0 24 24" fill="currentColor" stroke="none"><path d="M12 2.6l2.7 6.1 6.6.6-5 4.5 1.5 6.5L12 16.8 6.2 20.3l1.5-6.5-5-4.5 6.6-.6L12 2.6z"/></svg>`,
	"tv":      `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="6" width="18" height="12" rx="2"/><path d="M8 20h8M12 6V3"/></svg>`,
	"heart":   `<svg viewBox="0 0 24 24" fill="currentColor" stroke="none"><path d="M12 20.4S3.5 15.2 3.5 9.6A4.6 4.6 0 0 1 12 7.2a4.6 4.6 0 0 1 8.5 2.4c0 5.6-8.5 10.8-8.5 10.8z"/></svg>`,
	"fire":    `<svg viewBox="0 0 24 24" fill="currentColor" stroke="none"><path d="M12.2 2.2c.4 2.2-.2 3.9-1.4 5.3-1.1 1.2-1.7 2.2-1.6 3.5.1 1.4.9 2.4 1.9 3.1-.9-.2-1.7-.7-2.3-1.5-.7-1-1-2.2-.7-3.6C7.5 6.6 6 8.1 5.2 10c-1.2 2.8-.4 6 2.2 7.9 2.4 1.8 5.7 1.9 8.1.2 2.5-1.8 3.5-5 2.4-7.8-.6-1.6-1.7-2.9-2.6-3.9-.9-1-1.5-2-1.6-3.3-.1-.7.1-1.4.5-2z"/></svg>`,
}

// cardView is one rendered card.
type cardView struct {
	Href     string
	PicURL   string
	Name     string
	PayTag   template.HTML // vod_paytag output
	When     string        // relative time (mac_friend_date) or type label or 新片
	HasTime  bool          // data-ts present
	WhenLang string        // "pb_new_title" when 新片
	Hits     string        // formatted hits (already i18n text)
}

// view is the template data model.
type view struct {
	Layout      string
	Title       string
	TitleLang   string
	IconSVG     template.HTML
	MoreHref    string
	ShowMore    bool
	ShowShuffle bool
	Cards       []cardView
}

// Context mirrors the current category id.
type Context struct {
	CurTypeID int
}

// Resolvers bundles the SSR/shared concerns the template delegates to.
type Resolvers struct {
	// TopTypes resolves mac_top_types(1, 24).
	TopTypes func() []TypeItem
	// TypeURL mirrors mac_url_type(t, flag).
	TypeURL func(t TypeItem, flag string) string
	// URL mirrors mac_url(route).
	URL func(route string) string
	// ClickURL mirrors mac_url_vod_click(vo).
	ClickURL func(item Item) string
	// ImgURL mirrors mac_url_img(pic).
	ImgURL func(pic string) string
	// FriendDate mirrors mac_friend_date(vod_time).
	FriendDate func(ts int) string
	// PayTag renders the shared vod_paytag partial.
	PayTag func(w io.Writer, item Item) error
	// LangKnown mirrors mac_i18n_key.
	LangKnown func(text, key string) bool
}

// Config is the full render input for vod_list_np2.
type Config struct {
	Props     Props      `json:"props"`
	Context   Context    `json:"context"`
	Items     []Item     `json:"-"`
	TitleLang string     `json:"-"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}

// Render executes the vod_list_np2 template into w for cfg. It mirrors the v11
// template: title/icon/more resolution, and the grid2/hscroll/cols3 card layout
// (with the shuffle button on grid2). It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	p := cfg.Props.Normalize()
	if len(cfg.Items) == 0 {
		return nil
	}

	topTypes := []TypeItem(nil)
	if cfg.Resolvers != nil && cfg.Resolvers.TopTypes != nil {
		topTypes = cfg.Resolvers.TopTypes()
	}
	typeID, typeRow := resolveTypeID(p, cfg.Context.CurTypeID, topTypes)

	// Title + title_lang.
	title := p.Title
	titleLang := cfg.TitleLang
	if p.TitleMode == TitleModeTypeName && typeRow != nil {
		title = typeRow.TypeName
		titleLang = ""
	}
	if titleLang == "" && p.TitleMode == TitleModeCustom {
		titleLang = resolveTitleLang(cfg.Resolvers, title)
	}
	if titleLang != "" {
		known := cfg.Resolvers != nil && cfg.Resolvers.LangKnown != nil && cfg.Resolvers.LangKnown(title, titleLang)
		if !known {
			titleLang = ""
		}
	}

	icon := resolveIcon(p, title)
	iconSVG := template.HTML("")
	if icon != "" && icon != "none" {
		iconSVG = template.HTML(iconSVGs[icon])
	}

	moreHref := resolveMoreHref(cfg.Resolvers, p, typeID, typeRow, topTypes)

	typeLabel := ""
	if typeRow != nil {
		typeLabel = typeRow.TypeName
	}

	cards := make([]cardView, 0, len(cfg.Items))
	for _, it := range cfg.Items {
		if it.VodPic == "" {
			continue
		}
		cards = append(cards, buildCard(cfg, it, typeLabel))
	}
	if len(cards) == 0 {
		return nil
	}

	showShuffle := p.ShowShuffle && p.Layout == LayoutGrid2

	return tmpl.Execute(w, view{
		Layout:      p.Layout,
		Title:       title,
		TitleLang:   titleLang,
		IconSVG:     iconSVG,
		MoreHref:    moreHref,
		ShowMore:    p.ShowMore,
		ShowShuffle: showShuffle,
		Cards:       cards,
	})
}

func resolveTitleLang(r *Resolvers, title string) string {
	if r == nil || r.LangKnown == nil {
		return ""
	}
	for _, k := range []string{"string_sec_hot", "string_sec_latest", "pb_sec_top_rated"} {
		if r.LangKnown(title, k) {
			return k
		}
	}
	return ""
}

func resolveMoreHref(r *Resolvers, p Props, typeID int, typeRow *TypeItem, topTypes []TypeItem) string {
	if typeRow != nil {
		if r != nil && r.TypeURL != nil {
			return r.TypeURL(*typeRow, "type")
		}
		return ""
	}
	if typeID > 0 {
		if r != nil && r.TypeURL != nil {
			return r.TypeURL(TypeItem{TypeID: typeID}, "type")
		}
		return ""
	}
	if r != nil && r.URL != nil {
		if p.By != ByHits && len(topTypes) > 0 && r.TypeURL != nil {
			return r.TypeURL(topTypes[0], "type")
		}
		return r.URL("label/rank")
	}
	return ""
}

func buildCard(cfg Config, it Item, typeLabel string) cardView {
	cv := cardView{Name: it.VodName, PayTag: renderPayTag(cfg.Resolvers, it)}
	if cfg.Resolvers != nil && cfg.Resolvers.ClickURL != nil {
		cv.Href = cfg.Resolvers.ClickURL(it)
	}
	pic := it.VodPic
	if cfg.Resolvers != nil && cfg.Resolvers.ImgURL != nil {
		pic = cfg.Resolvers.ImgURL(pic)
	}
	cv.PicURL = pic

	switch {
	case it.VodTime > 0:
		cv.HasTime = true
		if cfg.Resolvers != nil && cfg.Resolvers.FriendDate != nil {
			cv.When = cfg.Resolvers.FriendDate(it.VodTime)
		} else {
			cv.When = strconv.Itoa(it.VodTime)
		}
	case typeLabel != "":
		cv.When = typeLabel
	default:
		cv.When = "新片"
		cv.WhenLang = "pb_new_title"
	}

	if it.VodHits > 0 {
		cv.Hits = formatHits(it.VodHits)
	}
	return cv
}

// formatHits mirrors the card_meta_grid2 hits formatting.
func formatHits(hits int) string {
	if hits >= 10000 {
		return strconv.FormatFloat(float64(hits)/10000, 'f', 1, 64) + "万次观看"
	}
	return strconv.Itoa(hits) + "次观看"
}

// renderPayTag renders the shared vod_paytag partial into the card.
func renderPayTag(r *Resolvers, it Item) template.HTML {
	if r == nil || r.PayTag == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := r.PayTag(&buf, it); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}
