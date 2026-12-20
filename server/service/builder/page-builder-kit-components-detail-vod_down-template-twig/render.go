package voddown

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the vod_down template. Every dynamic value is escaped contextually
// by html/template (source/url names in text and attribute context, hrefs in
// URL context with the scheme filter), so a hostile name/url/popedom message
// cannot inject markup or an unsafe scheme.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// sourceView is one resolved download source group for the template.
type sourceView struct {
	Label     string // visible source label (player_info.show → from → 线路)
	LabelLang string // data-lang key ("" when the label is the source's own)
	URLs      []urlView
}

// urlView is one resolved download resource for the template.
type urlView struct {
	Name     string // visible name (u.name → 资源)
	NameLang string // data-lang key ("" when the name is present)
	NameRaw  string // title attribute (raw u.name)
	URL      string // href (u.url → #)
	URLRaw   string // span title + text (raw u.url)
}

// view is the fully-resolved template data model.
type view struct {
	Gate     bool
	GateCode int
	GateMsg  string
	GateLang string // data-lang key for the gate message ("" = custom message)

	Sources []sourceView
	Empty   bool // render the empty_state instead of the source list

	ShowIntro   bool
	IntroSrc    string // cover data-original (mac_url_img(vod_pic))
	IntroAlt    string // cover alt (vod_name)
	IntroBody   string // plain-text intro, truncated to IntroLimit
	Placeholder string // <img src> lazy placeholder

	DetailURL string // empty_state CTA href
}

// Render executes the vod_down template into w for cfg. It mirrors the v11
// template: the popedom gate, the source list (with the player_info.show →
// from → 线路 label chain and the name → 资源 chain), the empty_state include
// and the intro panel (with plain_text + 280-char slice), every dynamic value
// escaped by html/template. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	return tmpl.Execute(w, buildView(cfg))
}

// normalizeConfig fills empty render inputs with the kit defaults, mirroring
// the template's `|default` chains and the always-resolved mac_* calls.
func normalizeConfig(cfg Config) Config {
	if cfg.Placeholder == "" {
		cfg.Placeholder = DefaultPlaceholder
	}
	if cfg.DetailURL == "" {
		cfg.DetailURL = DefaultDetailURL
	}
	return cfg
}

func buildView(cfg Config) view {
	cfg = normalizeConfig(cfg)

	v := view{
		Gate:        cfg.Popedom.Code > 1,
		GateCode:    cfg.Popedom.Code,
		GateMsg:     cfg.Popedom.Msg,
		Placeholder: cfg.Placeholder,
		DetailURL:   cfg.DetailURL,
	}

	if v.Gate {
		if v.GateMsg == "" {
			v.GateMsg = gateMsgFallback
			v.GateLang = gateMsgLang
		}
		// The gate replaces the panel + intro entirely (the v11 template's
		// `{% else %}` branch is skipped).
		return v
	}

	v.Empty = len(cfg.Vod.DownList) == 0
	if !v.Empty {
		for _, src := range cfg.Vod.DownList {
			sv := sourceView{}
			sv.Label, sv.LabelLang = sourceLabel(src)
			for _, u := range src.URLs {
				name, lang, raw := urlName(u)
				sv.URLs = append(sv.URLs, urlView{
					Name:     name,
					NameLang: lang,
					NameRaw:  raw,
					URL:      urlHref(u),
					URLRaw:   u.URL,
				})
			}
			v.Sources = append(v.Sources, sv)
		}
	}

	// `{% if show_intro and obj.vod_pic|default('') %}`: the intro needs both
	// the prop and a non-empty cover; otherwise the hidden lazy-img placeholder
	// is rendered.
	v.ShowIntro = cfg.Props.showIntro() && cfg.Vod.Pic != ""
	if v.ShowIntro {
		v.IntroSrc = resolveImg(cfg.Vod.Pic, cfg.ImgURL)
		v.IntroAlt = cfg.Vod.Name
		v.IntroBody = introBody(cfg.Vod)
	}

	return v
}
