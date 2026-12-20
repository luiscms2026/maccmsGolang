package emptystate

import (
	"embed"
	"html/template"
	"io"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the empty_state template. Every dynamic value is escaped
// contextually by html/template (title/hint/cta text in text context, the
// image src and CTA href in URL context, the i18n keys in attribute context),
// so a hostile title, hint, image URL or CTA URL cannot inject markup or an
// unsafe scheme. The inline SVG is static template content (no interpolations),
// so it is emitted verbatim.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// view is the fully-resolved template data model.
type view struct {
	PresetClass string // the pb-empty-state--<preset> modifier ("" = none)
	ShowArt     bool
	IsImage     bool   // illustration == "image" → <img>, else inline SVG
	ImgSrc      string // the resolved empty image src (IsImage only)
	Title       string
	TitleLang   string // data-lang key ("" = none)
	Hint        string
	HintLang    string // data-lang key ("" = none)
	CtaText     string
	CtaURL      string
	CtaTextLang string // data-lang key ("" = none)
}

// Render executes the empty_state template into w for cfg. It mirrors the v11
// template: the props default chain is applied, the preset image/illustration
// fallback is resolved, the image src is resolved through the v11 branch
// order, the title/hint/cta data-lang keys are decided via LangKnown, and every
// dynamic value is escaped by html/template. It performs no I/O beyond writing
// to w.
func Render(w io.Writer, cfg Config) error {
	return tmpl.Execute(w, buildView(cfg))
}

// buildView resolves the template data model from cfg.
func buildView(cfg Config) view {
	p := cfg.Props
	ctx := cfg.Context

	title := p.Title
	if title == "" {
		title = DefaultTitle
	}
	titleLang := p.TitleLang
	if titleLang == "" && title == DefaultTitle {
		titleLang = DefaultTitleLangKey
	}

	showArt := true
	if p.ShowArt != nil {
		showArt = *p.ShowArt
	}

	ctaURL := p.CtaURL
	if ctaURL == "" {
		ctaURL = ctx.Path
	}
	if ctaURL == "" {
		ctaURL = DefaultCTAURL
	}

	illustration := p.Illustration
	if illustration == "" {
		illustration = ctx.EmptyIllustration
	}
	if illustration == "" {
		illustration = DefaultIllustration
	}

	emptyImg := strings.TrimSpace(p.Image)
	switch {
	case p.Preset == PresetDeveloping && emptyImg == "":
		emptyImg = ctx.PathTpl + developingImg
		illustration = IllustrationImage
	case p.Preset == PresetMaintain && emptyImg == "":
		emptyImg = ctx.PathTpl + maintainImg
		illustration = IllustrationImage
	case illustration == IllustrationImage && emptyImg == "":
		emptyImg = ctx.PathTpl + emptyImgPath
	}

	return view{
		PresetClass: p.Preset,
		ShowArt:     showArt,
		IsImage:     illustration == IllustrationImage,
		ImgSrc:      resolveEmptyImgSrc(emptyImg, ctx.PathTpl, cfg.ImgURL),
		Title:       title,
		TitleLang:   langKey(title, titleLang, cfg.LangKnown),
		Hint:        p.Hint,
		HintLang:    langKey(p.Hint, p.HintLang, cfg.LangKnown),
		CtaText:     p.CtaText,
		CtaURL:      ctaURL,
		CtaTextLang: langKey(p.CtaText, p.CtaTextLang, cfg.LangKnown),
	}
}

// langKey mirrors the template's `{% if key and mac_i18n_key(text, key) %}`
// data-lang condition: it returns the key only when non-empty and the i18n
// resolver reports the text is still the key's default Chinese. A nil resolver
// means "no i18n dictionary" and yields "" (no data-lang).
func langKey(text, key string, known func(string, string) bool) string {
	if key == "" || known == nil {
		return ""
	}
	if !known(text, key) {
		return ""
	}
	return key
}

// resolveEmptyImgSrc mirrors the template's image src resolution:
//
//	absolute (http://, https://, //, /) → as-is
//	asset/ or page-builder-components/ prefix → path_tpl + value
//	anything else → mac_url_img(value) (or the raw value when ImgURL is nil)
func resolveEmptyImgSrc(img, pathTpl string, imgURL func(string) string) string {
	if img == "" {
		return ""
	}
	if strings.HasPrefix(img, "http://") || strings.HasPrefix(img, "https://") ||
		strings.HasPrefix(img, "//") || strings.HasPrefix(img, "/") {
		return img
	}
	if strings.HasPrefix(img, "asset/") || strings.HasPrefix(img, "page-builder-components/") {
		return pathTpl + img
	}
	if imgURL != nil {
		return imgURL(img)
	}
	return img
}
