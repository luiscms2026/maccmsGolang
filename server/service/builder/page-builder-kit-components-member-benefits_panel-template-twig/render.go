package benefitspanel

import (
	"embed"
	"html/template"
	"io"
	"time"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the benefits_panel template. Every dynamic value is escaped
// contextually by html/template: the group name in text context, the variant in
// class context, and the upgrade/login links in URL context. The two inline SVG
// icons (star, chevron-right) are fixed fragments with no interpolation and no
// escaping surface.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// view is the template data model.
type view struct {
	Variant    string
	LoggedIn   bool
	GroupName  string
	Points     int64
	VIPActive  bool
	VIPDate    string
	UpgradeURL string
	LoginURL   string
}

// Render executes the benefits_panel template into w for cfg, mirroring the
// v11 template: the variant default chain, the logged-in vs guest branch, the
// group-name / coins / VIP-expiry cells and the upgrade CTA. It performs no
// I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	cfg = normalizeConfig(cfg)
	v := view{
		Variant:    cfg.Props.Variant,
		UpgradeURL: cfg.Routes.Upgrade,
		LoginURL:   cfg.Routes.Login,
	}
	if cfg.User.loggedIn() {
		v.LoggedIn = true
		v.GroupName = cfg.User.groupName()
		v.Points = cfg.User.UserPoints
		if cfg.User.vipActive(cfg.Now) {
			v.VIPActive = true
			v.VIPDate = formatDate(cfg.User.vipEndAt())
		}
	}
	return tmpl.Execute(w, v)
}

// normalizeConfig fills empty render inputs with the kit defaults and applies
// the variant default chain, mirroring the template's set expressions.
func normalizeConfig(cfg Config) Config {
	cfg.Props = NormalizeProps(cfg.Props)
	if cfg.Routes.Upgrade == "" {
		cfg.Routes.Upgrade = DefaultRoutes().Upgrade
	}
	if cfg.Routes.Login == "" {
		cfg.Routes.Login = DefaultRoutes().Login
	}
	if cfg.Now <= 0 {
		cfg.Now = time.Now().Unix()
	}
	return cfg
}

// formatDate mirrors `_vip_end|date('Y-m-d')`. v11 renders with the PHP server
// timezone; this component formats in UTC (deterministic, testable) and the
// SSR/theme layer may pass an already-adjusted timestamp or location.
func formatDate(ts int64) string {
	return time.Unix(ts, 0).UTC().Format("2006-01-02")
}
