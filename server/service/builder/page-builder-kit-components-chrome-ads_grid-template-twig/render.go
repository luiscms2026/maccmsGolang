package adsgrid

import (
	"embed"
	"html/template"
	"io"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// SplashSource is the splash fallback feed the template consumes in splash mode
// when an item's href is empty (v11 mac_topic(...).list and mac_top_types(1,12)).
// The URLs are already resolved by the SSR/theme layer; the component only picks
// by the loop index (v11 loop.index0).
type SplashSource struct {
	// TopicURLs are the topic detail URLs (v11 mac_url_topic_detail), in order.
	TopicURLs []string
	// TypeURLs are the type URLs (v11 mac_url_type), in order.
	TypeURLs []string
}

// Resolvers supplies the SSR/shared concerns the template delegates to (the v11
// mac_* helpers). A nil Resolvers (or a nil field) means "shared data
// unavailable", in which case the component degrades exactly as the v11
// template does with empty feed data.
type Resolvers struct {
	// AssetBase is the theme asset base URL (v11 maccms.path_tpl), prepended to
	// covers starting with asset/ or page-builder-components/. Empty = no prefix.
	AssetBase string
	// ImageURL resolves a bare cover path (v11 mac_url_img). nil = return the
	// cover unchanged.
	ImageURL func(cover string) string
	// Splash is the splash fallback source (v11 mac_topic / mac_top_types).
	// nil = no data; empty splash hrefs fall back to vod/index.
	Splash *SplashSource
	// LangKnown reports whether the i18n key (label, lang) exists (v11
	// mac_i18n_key). nil = never; data-lang is only emitted for the built-in
	// example slots whose caption was not truncated.
	LangKnown func(label, lang string) bool
}

// cell is one rendered slot with its derived display fields, so the template
// stays a pure presentation layer.
type cell struct {
	Href     string // resolved target (route key or designer URL or splash URL)
	External bool   // http(s) link -> target=_blank rel=noopener noreferrer
	Cover    string // resolved cover source (empty = colour tile only)
	Label    string // full label (img alt)
	Cap      string // displayed caption (label, truncated to 4 runes unless splash)
	Lang     string // data-lang key when emitted
	Color    int    // tile colour 1..5 ((n%5)+1 by rendered count)
}

// view is the template data model.
type view struct {
	Splash bool   // adds pb-ads-grid--splash np2-ads
	Cells  []cell // empty => render nothing
}

// Render executes the ads_grid template into w for the given props. It mirrors
// the v11 template: variant is defaulted via Normalize, an unset items slice
// falls back to the ten built-in example slots, an explicit empty slice renders
// nothing (or, in splash mode, the theme-level fallback partial which is out of
// scope and also renders nothing here), at most ten items are iterated, and
// items whose label and cover are both empty are skipped. Every dynamic value
// is escaped contextually by html/template (including URL-scheme filtering on
// href/src). It never performs I/O beyond writing to w.
func Render(w io.Writer, p Props, r *Resolvers) error {
	v := buildView(p, r)
	if len(v.Cells) == 0 {
		return nil
	}
	return tmpl.Execute(w, v)
}

func buildView(p Props, r *Resolvers) view {
	splash := normalizeVariant(p.Variant) == VariantSplash
	items := p.Items

	// v11: variant==splash and (items unset or empty) -> include the theme
	// partial html/lib/np2_home_ads.twig (ignore missing). That partial is a
	// shared theme bundle, not this component; render nothing at this level.
	if splash && (items == nil || len(items) == 0) {
		return view{}
	}
	if items == nil {
		items = ExampleItems
	}
	if len(items) == 0 {
		return view{}
	}

	limit := len(items)
	if limit > maxItems {
		limit = maxItems
	}

	v := view{Splash: splash, Cells: make([]cell, 0, limit)}
	n := 0
	for i := 0; i < limit; i++ {
		it := items[i]
		iid := strings.TrimSpace(it.ID)
		label := strings.TrimSpace(it.Label)
		href := strings.TrimSpace(it.Href)
		cover := strings.TrimSpace(it.Cover)
		lang := strings.TrimSpace(it.Lang)

		if href == "/" {
			href = ""
		}
		if href == "" {
			if splash {
				href = splashHref(i, r)
			} else {
				href = routeForID(iid)
			}
		}

		// v11 `{% if label != '' or cover != '' %}`: fully-empty slots are
		// skipped and do not advance the tile colour cycle.
		if label == "" && cover == "" {
			continue
		}

		cap := truncateCap(label, splash)
		c := cell{
			Href:     href,
			External: isExternal(href),
			Cover:    resolveCover(cover, r),
			Label:    label,
			Cap:      cap,
			Color:    n%5 + 1,
		}
		if lang != "" && cap == label && langKnown(r, label, lang) {
			c.Lang = lang
		}
		v.Cells = append(v.Cells, c)
		n++
	}
	return v
}

// routeForID reproduces the template's non-splash id→route fallback
// (`mac_url(...)` route keys; the absolute-URL resolution is SSR's job).
func routeForID(id string) string {
	switch id {
	case "ad_vip", "vip", "me":
		return "user/index"
	case "ad_rank", "rank":
		return "label/rank"
	case "ad_manga", "manga":
		return "manga/index"
	case "ad_novel", "novel":
		return "art/index"
	case "ad_coin", "coin", "pay":
		return "user/buy"
	default:
		return "vod/index"
	}
}

// splashHref reproduces the template's splash fallback: topic detail URL at the
// loop index, else type URL, else vod/index.
func splashHref(i int, r *Resolvers) string {
	if r != nil && r.Splash != nil {
		if i < len(r.Splash.TopicURLs) && r.Splash.TopicURLs[i] != "" {
			return r.Splash.TopicURLs[i]
		}
		if i < len(r.Splash.TypeURLs) && r.Splash.TypeURLs[i] != "" {
			return r.Splash.TypeURLs[i]
		}
	}
	return "vod/index"
}

func isExternal(href string) bool {
	return strings.HasPrefix(href, "http://") || strings.HasPrefix(href, "https://")
}

// resolveCover reproduces the template's cover-source derivation.
func resolveCover(cover string, r *Resolvers) string {
	if cover == "" {
		return ""
	}
	if strings.HasPrefix(cover, "http://") || strings.HasPrefix(cover, "https://") ||
		strings.HasPrefix(cover, "//") || strings.HasPrefix(cover, "/") {
		return cover
	}
	if strings.HasPrefix(cover, "asset/") || strings.HasPrefix(cover, "page-builder-components/") {
		base := ""
		if r != nil {
			base = r.AssetBase
		}
		return base + cover
	}
	if r != nil && r.ImageURL != nil {
		return r.ImageURL(cover)
	}
	return cover
}

// truncateCap mirrors `cap|slice(0, 4)` for non-splash layouts (splash keeps
// the full label). Length is measured in runes, matching Twig's mb-aware
// length/slice.
func truncateCap(label string, splash bool) string {
	if splash {
		return label
	}
	r := []rune(label)
	if len(r) > 4 {
		return string(r[:4])
	}
	return label
}

func langKnown(r *Resolvers, label, lang string) bool {
	return r != nil && r.LangKnown != nil && r.LangKnown(label, lang)
}
