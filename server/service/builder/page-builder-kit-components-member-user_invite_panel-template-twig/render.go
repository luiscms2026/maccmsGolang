package userinvitepanel

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the user_invite_panel template. Every dynamic value the component
// owns is escaped contextually by html/template: the invite code / link texts
// in text context, the href/reg-path/notify/data-api-base values in URL/URL
// attribute context (an unsafe scheme such as javascript: is neutralised), and
// Total (an int64) is emitted verbatim. The only fixed inline markup is the
// decorative empty-state SVG, which carries no dynamic input.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// DefaultPath is the maccms.path fallback. v11 hardcodes maccms.path to "/"
// (V10PageContext.php), so data-api-base defaults to "/api.php".
const DefaultPath = "/"

// view is the fully-resolved template data model.
type view struct {
	APIBase   string // data-api-base (maccms.path ~ "api.php")
	RegPath   string // data-reg-path (mac_url('user/reg'))
	NotifyURL string // the 去查看 href (mac_url('user/notify'))

	InviteCode string // the .mac-invite-code span text

	UIDHref string // href of the UID promotion link (|default('#'))
	UIDText string // text of the UID promotion link (|default(''))

	CodeHref      string // href of the code promotion link (|default('#'))
	CodeText      string // text of the code promotion link (|default(''))
	CodeRowHidden bool   // hide the whole code row when the code link is empty
	Total         int64  // the .mac-invite-total stat (total|default(0))
}

// Render executes the user_invite_panel template into w for cfg. It mirrors the
// v11 template: the api base is maccms.path ~ "api.php", the reg/notify URLs
// come from mac_url, the invite code/links/total are defaulted exactly as the
// Twig |default chains, and every dynamic value is escaped by html/template.
// It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	cfg = normalizeConfig(cfg)
	return tmpl.Execute(w, buildView(cfg))
}

// normalizeConfig fills empty render inputs with the kit defaults, mirroring
// the template's `|default` chains (maccms.path defaults to "/").
func normalizeConfig(cfg Config) Config {
	cfg.Props = cfg.Props.Normalize()
	if cfg.Path == "" {
		cfg.Path = DefaultPath
	}
	return cfg
}

// buildView resolves the whole render model.
func buildView(cfg Config) view {
	return view{
		APIBase:       apiBase(cfg.Path),
		RegPath:       resolveURL(cfg.Resolvers, "user/reg"),
		NotifyURL:     resolveURL(cfg.Resolvers, "user/notify"),
		InviteCode:    cfg.InviteCode,
		UIDHref:       linkHref(cfg.InviteLinkUID),
		UIDText:       cfg.InviteLinkUID,
		CodeHref:      linkHref(cfg.InviteLinkCode),
		CodeText:      cfg.InviteLinkCode,
		CodeRowHidden: cfg.InviteLinkCode == "",
		Total:         cfg.Total,
	}
}

// apiBase mirrors the v11 `maccms.path ~ 'api.php'`: the site base path
// concatenated with "api.php" (no trim, no inserted "/" — unlike order_list,
// which uses trim('/') ~ '/api.php').
func apiBase(path string) string {
	return path + "api.php"
}

// linkHref mirrors the v11 `value|default('#')` href chain.
func linkHref(v string) string {
	if v == "" {
		return "#"
	}
	return v
}

// resolveURL resolves mac_url(model) via the resolver; a nil resolver falls
// back to DefaultURL.
func resolveURL(r *Resolvers, model string) string {
	if r != nil && r.URL != nil {
		return r.URL(model)
	}
	return DefaultURL(model)
}
