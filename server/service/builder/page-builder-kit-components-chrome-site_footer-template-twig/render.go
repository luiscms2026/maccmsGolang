package sitefooter

import (
	"embed"
	"html/template"
	"io"
	"math"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// brandHeight is the height passed to the shared brand_logo include
// (`{% include "…/brand_logo.twig" with { height: 36 } %}` in both variants).
const brandHeight = 36

// brandView is the pre-resolved brand block: either a custom <img> logo or the
// shared brand lockup (SVG mark + truncated site name).
type brandView struct {
	// IsDefault reports whether the shared brand lockup is rendered (logo empty
	// or a default-logo marker) instead of an <img>.
	IsDefault bool
	// LogoSrc is the resolved custom-logo <img> src; only used when !IsDefault.
	LogoSrc string
	// Alt is the <img> alt (site name) and the brand link title.
	Alt string
	// Height is the lockup height (36).
	Height int
	// MarkWidth is the lockup SVG mark width (round(36*0.86)=31).
	MarkWidth int
	// Name is the lockup text (site name truncated to 12 chars, or "站点").
	Name string
	// NameLang is the lockup data-lang key ("pb_site") only when the name is
	// empty; "" otherwise.
	NameLang string
}

// friendLinkView is one filtered friend link, resolved for the shared
// friend_link_item macro with site_footer's arguments (item_class="",
// link_class="pb-site-footer__chip", rel="nofollow", target="").
type friendLinkView struct {
	// Name is the link text / title / img alt (link_name, trimmed).
	Name string
	// Href is the link target (link_url, trimmed).
	Href string
	// IsLogo reports a type-1 image link (renders <img> instead of text).
	IsLogo bool
	// LogoSrc is the resolved link_logo src (only when IsLogo).
	LogoSrc string
}

// view is the fully-resolved template data model.
type view struct {
	Variant        string
	CSSHref        string
	ShowNav        bool
	ShowFriends    bool
	ShowLinks      bool
	HomeHref       string
	Brand          brandView
	Tagline        string
	TaglineDefault bool
	TypeRows       []TypeRow
	HasMoreTypes   bool
	CustomLinks    []CustomLink
	FriendLinks    []friendLinkView
	Routes         Routes
	AuthExternal   string
	Copyright      string
}

// Render executes the site_footer template into w for cfg. It mirrors the v11
// template: empty inputs fall back to the kit defaults, the variant coerces,
// the copyright/logo/tagline chains resolve, the type list is sliced to
// type_limit with the "has more" flag, friend links and custom links are
// filtered exactly like the v11 macros, and every field is escaped
// contextually by html/template (attributes, href/src URL neutralization and
// text). It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	cfg = normalizeConfig(cfg)
	return tmpl.Execute(w, buildView(cfg))
}

// normalizeConfig fills empty render inputs with the kit defaults, mirroring
// the template's `props.*|default` / `maccms.*|default` chains and the
// always-resolved mac_theme_design / mac_type / mac_link / mac_url calls.
func normalizeConfig(cfg Config) Config {
	cfg.Props = NormalizeProps(cfg.Props)
	if cfg.Context.Path == "" {
		cfg.Context.Path = "/"
	}
	if cfg.Context.PathTpl == "" {
		cfg.Context.PathTpl = "/"
	}
	def := DefaultRoutes()
	if cfg.Routes.MapIndex == "" {
		cfg.Routes.MapIndex = def.MapIndex
	}
	if cfg.Routes.GbookIndex == "" {
		cfg.Routes.GbookIndex = def.GbookIndex
	}
	if cfg.Routes.RankIndex == "" {
		cfg.Routes.RankIndex = def.RankIndex
	}
	if cfg.Routes.TopicIndex == "" {
		cfg.Routes.TopicIndex = def.TopicIndex
	}
	if cfg.Routes.VodLast == "" {
		cfg.Routes.VodLast = def.VodLast
	}
	if cfg.Routes.UserIndex == "" {
		cfg.Routes.UserIndex = def.UserIndex
	}
	if cfg.Routes.UserFavs == "" {
		cfg.Routes.UserFavs = def.UserFavs
	}
	return cfg
}

// buildView resolves the whole render model. imgURL is the mac_url_img
// equivalent (the SSR/theme layer resolves a relative image path to a full
// URL); nil returns a non-prefixed value unchanged.
func buildView(cfg Config) view {
	p := cfg.Props
	ctx := cfg.Context
	td := cfg.ThemeDesign

	// copyright chain (template.twig lines 7-11).
	copyright := p.Copyright
	if copyright == "" {
		copyright = strings.TrimSpace(td.FooterCopyright)
	}
	if copyright == "" {
		copyright = "© " + strings.TrimSpace(ctx.SiteName)
	}

	// logo chain (template.twig lines 12-15): props -> theme design -> site_logo.
	logo := p.Logo
	if logo == "" {
		logo = strings.TrimSpace(td.Logo)
	}
	if logo == "" {
		logo = strings.TrimSpace(ctx.SiteLogo)
	}

	// type list: slice to type_limit and set the "has more" flag
	// (template.twig lines 22-34).
	limit := *p.TypeLimit
	rows := cfg.Types
	hasMore := false
	if len(rows) > limit {
		hasMore = true
		rows = rows[:limit]
	}

	// tagline (template.twig line 97).
	tagline := strings.TrimSpace(ctx.SiteDescription)
	taglineDefault := tagline == ""
	if tagline == "" {
		tagline = DefaultTagline
	}

	return view{
		Variant:        p.Variant,
		CSSHref:        ctx.PathTpl + "page-builder-components/site_footer/style.css",
		ShowNav:        *p.ShowNav,
		ShowFriends:    *p.ShowFriends,
		ShowLinks:      *p.ShowLinks,
		HomeHref:       ctx.Path,
		Brand:          resolveBrand(logo, ctx.SiteName, cfg.ImgURL),
		Tagline:        tagline,
		TaglineDefault: taglineDefault,
		TypeRows:       rows,
		HasMoreTypes:   hasMore,
		CustomLinks:    resolveCustomLinks(td.Footer.Links),
		FriendLinks:    resolveFriendLinks(cfg.FriendLinks, cfg.ImgURL),
		Routes:         cfg.Routes,
		AuthExternal:   strings.TrimSpace(ctx.UserAuthExternalURL),
		Copyright:      copyright,
	}
}

// resolveBrand mirrors the template.twig brand block (lines 55-63 / 114-122):
// a non-empty logo that is not a default-logo marker renders an <img> (with
// mac_url_img resolution), otherwise the shared brand lockup.
func resolveBrand(logo, siteName string, imgURL func(string) string) brandView {
	b := brandView{
		IsDefault: logo == "" || IsDefaultLogo(logo),
		Alt:       siteName,
		Height:    brandHeight,
		MarkWidth: int(math.Round(brandHeight * 0.86)),
	}
	if !b.IsDefault {
		b.LogoSrc = ResolveImageSrc(logo, imgURL)
	}
	b.Name, b.NameLang = BrandLabel(siteName)
	return b
}

// defaultLogoMarkers mirror template.twig's `_is_default_logo` substring list:
// a logo that is empty or contains any of these is treated as the default logo
// and rendered as the shared brand lockup.
var defaultLogoMarkers = []string{
	"logo-transparent.png",
	"logo.png",
	"logo.jpg",
	"logo-mark.",
	"7de625dc60a178366ac62eab6625b482",
	"logo-wordmark.",
}

// IsDefaultLogo reports whether a non-empty logo matches the v11 default-logo
// markers (the empty-string case is handled by the caller, mirroring the
// v11 `_lg_raw == "" or ... in _lg_raw` guard).
func IsDefaultLogo(s string) bool {
	for _, m := range defaultLogoMarkers {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

// BrandLabel mirrors the shared brand_logo.twig label derivation: the site
// name is trimmed, split at the first " - " or "—", truncated to 12
// characters, and falls back to "站点" + lang "pb_site" when empty.
func BrandLabel(siteName string) (label, lang string) {
	raw := strings.TrimSpace(siteName)
	if i := strings.Index(raw, " - "); i >= 0 {
		raw = strings.TrimSpace(raw[:i])
	} else if i := strings.Index(raw, "—"); i >= 0 {
		raw = strings.TrimSpace(raw[:i])
	}
	label = raw
	if n := len([]rune(label)); n > 12 {
		label = string([]rune(label)[:12])
	}
	if label == "" {
		label = "站点"
		lang = "pb_site"
	}
	return label, lang
}

// ResolveImageSrc mirrors the v11 `_logo_src` / `_logo_src` derivation: trim,
// empty -> "", a http:// / https:// / // / / prefix passes through verbatim,
// otherwise the value is handed to mac_url_img (imgURL); a nil imgURL returns
// the raw value.
func ResolveImageSrc(img string, imgURL func(string) string) string {
	img = strings.TrimSpace(img)
	if img == "" {
		return ""
	}
	if hasURLPrefix(img) {
		return img
	}
	if imgURL != nil {
		return imgURL(img)
	}
	return img
}

// hasURLPrefix mirrors the v11 `starts with 'http://' / 'https://' / '//' / '/'`.
func hasURLPrefix(s string) bool {
	return strings.HasPrefix(s, "http://") ||
		strings.HasPrefix(s, "https://") ||
		strings.HasPrefix(s, "//") ||
		strings.HasPrefix(s, "/")
}

// resolveCustomLinks mirrors the template.twig custom-links loop (lines 42-47):
// keep only rows with a non-empty (trimmed) text, and trim both fields.
func resolveCustomLinks(links []CustomLink) []CustomLink {
	out := make([]CustomLink, 0, len(links))
	for _, l := range links {
		text := strings.TrimSpace(l.Text)
		if text == "" {
			continue
		}
		out = append(out, CustomLink{Text: text, URL: strings.TrimSpace(l.URL)})
	}
	return out
}

// resolveFriendLinks mirrors the template.twig friend-link filter (lines
// 35-41) and the shared friend_link_item macro: a row is kept only when its
// URL is non-empty and it is either a type-1 link with a logo or a non-type-1
// link with a name; type-1 logo links resolve their logo through mac_url_img.
func resolveFriendLinks(links []FriendLink, imgURL func(string) string) []friendLinkView {
	out := make([]friendLinkView, 0, len(links))
	for _, l := range links {
		name := strings.TrimSpace(l.LinkName)
		url := strings.TrimSpace(l.LinkURL)
		logo := strings.TrimSpace(l.LinkLogo)
		if url == "" {
			continue
		}
		// v11 `_fl_url != '' and ((_fl_type == 1 and _fl_logo != '') or
		// (_fl_type != 1 and _fl_name != ''))`: a type-1 row needs a logo,
		// any other type needs a name.
		if l.LinkType == 1 {
			if logo == "" {
				continue
			}
		} else if name == "" {
			continue
		}
		row := friendLinkView{Name: name, Href: url, IsLogo: l.LinkType == 1 && logo != ""}
		if row.IsLogo {
			row.LogoSrc = ResolveImageSrc(logo, imgURL)
		}
		out = append(out, row)
	}
	return out
}
