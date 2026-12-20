package friendlinks

import (
	"embed"
	"html/template"
	"io"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the friend_links template. Every dynamic value is escaped
// contextually by html/template (names in text/title/alt context, URLs in
// href/src context, including URL-scheme filtering), so a hostile link name,
// URL or logo source cannot inject markup or an unsafe scheme.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// Link is the subset of the v11 mac_link row that the friend_links template
// consumes: link_name, link_url, link_type and link_logo. The full v11 row also
// carries link_id; that id is unused by this component and is not carried here.
type Link struct {
	// Name is the link caption (v11 link_name / row.name). For a text link it
	// is the anchor text; for a logo link it is the img alt and the anchor
	// title (both omitted when empty).
	Name string
	// URL is the link target (v11 link_url / row.url). A whitespace-only URL
	// drops the link entirely.
	URL string
	// Type is the display kind (v11 link_type / row.type): 1 = logo/image link
	// (renders link_logo), anything else = text link (renders link_name).
	Type int
	// Logo is the image source for logo links (v11 link_logo / row.logo).
	Logo string
}

// ImageResolver resolves a bare logo path to a full URL (the v11 mac_url_img
// equivalent). nil means "resolver unavailable": a bare path is emitted
// unchanged, the same degraded fallback the v11 template produces when
// mac_url_img returns the input verbatim.
type ImageResolver func(logo string) string

// linkItem is one rendered link with its derived display fields, so the
// template stays a pure presentation layer.
type linkItem struct {
	URL     string // resolved target (href)
	Name    string // caption / alt / title (may be empty for a logo link)
	LogoSrc string // resolved logo source ("" for a text link)
	IsLogo  bool   // true = render the img, false = render the name text
}

// view is the template data model.
type view struct {
	Links []linkItem // non-empty (Render returns early otherwise)
}

// Render executes the friend_links template into w for the already-fetched
// links (the v11 mac_link list). It mirrors the v11 template's filter and the
// friend_link_item macro: a link whose trimmed URL is empty is dropped; a
// type-1 link needs a non-empty logo, a non-type-1 link needs a non-empty name;
// an empty (post-filter) list renders nothing. Logo sources keep their
// http/https///`/` prefix and go through the image resolver otherwise (v11
// mac_url_img). It performs no I/O beyond writing to w.
//
// The props are not a parameter: num only bounds the mac_link fetch (the
// integrator's concern — see Props.Normalize and doc.go) and has no render-time
// effect in the v11 template.
func Render(w io.Writer, links []Link, image ImageResolver) error {
	v := buildView(links, image)
	if len(v.Links) == 0 {
		return nil
	}
	return tmpl.Execute(w, v)
}

// buildView applies the v11 template's filter to the fetched rows and derives
// the per-link display fields (trimmed name/url/logo, resolved logo source).
func buildView(links []Link, image ImageResolver) view {
	v := view{Links: make([]linkItem, 0, len(links))}
	for _, l := range links {
		url := strings.TrimSpace(l.URL)
		if url == "" {
			continue
		}
		name := strings.TrimSpace(l.Name)
		logo := strings.TrimSpace(l.Logo)
		if l.Type == 1 {
			if logo == "" {
				continue
			}
			v.Links = append(v.Links, linkItem{
				URL:     url,
				Name:    name,
				LogoSrc: resolveLogo(logo, image),
				IsLogo:  true,
			})
			continue
		}
		if name == "" {
			continue
		}
		v.Links = append(v.Links, linkItem{URL: url, Name: name})
	}
	return v
}

// resolveLogo reproduces the v11 friend_link_item macro's logo-source
// derivation: http/https///`/` prefixes are kept verbatim, everything else goes
// through the image resolver (v11 mac_url_img).
func resolveLogo(logo string, image ImageResolver) string {
	if strings.HasPrefix(logo, "http://") || strings.HasPrefix(logo, "https://") ||
		strings.HasPrefix(logo, "//") || strings.HasPrefix(logo, "/") {
		return logo
	}
	if image != nil {
		return image(logo)
	}
	return logo
}
