package websitedetail

import (
	"embed"
	"html/template"
	"io"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the website_detail template. Every dynamic value is escaped
// contextually by html/template (website name / meta text in text context, the
// logo src and breadcrumb/CTA hrefs in URL context), so a hostile name, meta
// value, logo path or URL cannot inject markup. The only trusted value emitted
// verbatim is the website_content body (v11 `|raw`).
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// view is the template data model.
type view struct {
	Title   string
	LogoURL string

	HomePath        string
	WebsiteIndexURL string

	HasType  bool
	TypeName string
	TypeURL  string

	Area    string
	Lang    string
	Remarks string

	HasCTA   bool
	VisitURL string
	IconURL  string

	ShowIntro bool
	IntroHTML template.HTML
}

// Render executes the website_detail template into w for cfg. It mirrors the
// v11 template: the props default chain is applied, the cover/title/intro/
// visit_url derivations are computed, each non-empty meta row is emitted, the
// type breadcrumb segment renders only for a non-empty type_name, the CTA
// renders whenever the visit URL is non-empty, and the intro panel renders only
// for a non-empty (trimmed) website_content. A website id of 0 renders nothing.
// It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	cfg = normalizeConfig(cfg)
	if cfg.Website.ID == 0 {
		// v11 `{% if obj.website_id|default(0) %}`: no website -> no output.
		return nil
	}
	return tmpl.Execute(w, buildView(cfg))
}

// normalizeConfig fills empty render inputs with the kit defaults, mirroring
// the template's default chains and the always-resolved mac_* calls.
func normalizeConfig(cfg Config) Config {
	if cfg.HomePath == "" {
		cfg.HomePath = DefaultHomePath
	}
	if cfg.WebsiteIndexURL == "" {
		cfg.WebsiteIndexURL = DefaultWebsiteIndexURL
	}
	if cfg.PathTpl == "" {
		cfg.PathTpl = DefaultPathTpl
	}
	return cfg
}

func buildView(cfg Config) view {
	p := cfg.Props.Normalize()
	w := cfg.Website

	logoURL := resolveImage(logoPath(w), cfg.Resolvers)

	// show_intro && obj.website_content|default('')|trim
	showIntro := effectiveBool(p.ShowIntro, true) && strings.TrimSpace(w.Content) != ""

	typeName := ""
	if w.Type != nil {
		typeName = w.Type.TypeName
	}

	visitURL := resolveVisitURL(cfg.Resolvers, w, cfg.WebsiteIndexURL)

	return view{
		Title:   w.Name,
		LogoURL: logoURL,

		HomePath:        cfg.HomePath,
		WebsiteIndexURL: cfg.WebsiteIndexURL,

		HasType:  typeName != "",
		TypeName: typeName,
		TypeURL:  resolveTypeURL(cfg.Resolvers, w.Type),

		Area:    w.Area,
		Lang:    w.Lang,
		Remarks: w.Remarks,

		HasCTA:   visitURL != "",
		VisitURL: visitURL,
		IconURL:  cfg.PathTpl + "page-builder-components/website_detail/icons/" + IconName + ".svg",

		ShowIntro: showIntro,
		IntroHTML: template.HTML(w.Content),
	}
}
