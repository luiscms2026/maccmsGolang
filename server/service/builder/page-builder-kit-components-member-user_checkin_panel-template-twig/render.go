package usercheckinpaneltemplate

import (
	"embed"
	"html/template"
	"io"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the user_checkin_panel template. The component owns exactly two
// dynamic inputs — the three asset-path attributes (from maccms.path_tpl) and
// the avatar (from user.user_id through the shared user_avatar.twig include) —
// and every one of them is escaped contextually by html/template (URL/attribute
// context for the paths, URL and attribute context for the avatar src/alt/aria
// and the onerror fallback). The rest of the markup is static, data-independent
// structure reproduced verbatim from the v11 Twig; the "0" totals and empty
// hint/milestone/rules/CTA containers are the v11 server-side placeholders that
// script.js fills client-side.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// Asset-path prefixes built from maccms.path_tpl (empty default), mirroring the
// v11 template:
//
//	{% set _pb_shared_img = maccms.path_tpl|default('') ~ 'page-builder-components/_shared/img/' %}
//	{% set _panel_img = maccms.path_tpl|default('') ~ 'page-builder-components/user_checkin_panel/assets/img/' %}
const (
	sharedImgPrefix = "page-builder-components/_shared/img/"
	panelImgPrefix  = "page-builder-components/user_checkin_panel/assets/img/"
	// avatarDefaultName is the shared avatar onerror fallback file
	// (page-builder-components/_shared/img/avatar-default.svg, referenced by
	// the shared user_avatar.twig).
	avatarDefaultName = "avatar-default.svg"
	// avatarClass is the fixed class the template passes to the shared
	// user_avatar.twig include (class: 'uc-hero__avatar mac-avatar__img').
	avatarClass = "uc-hero__avatar mac-avatar__img"
	// avatarSize is the fixed avatar size the template passes to the include
	// (size: 56).
	avatarSize = 56
)

// avatarView is the resolved avatar fragment (the shared user_avatar.twig
// include, inlined because this package owns exactly one component and the
// shared avatar is not otherwise modeled in the Go page-builder kit).
type avatarView struct {
	Has      bool   // a src resolved → <img>, else the fallback <span>
	Src      string // the final portrait/theme-avatar src
	Alt      string // always "" (the include is called without alt)
	Size     int    // always 56
	Class    string // always "uc-hero__avatar mac-avatar__img"
	UseTheme bool   // data-pb-theme-avatar="1" marker
	OnError  string // _shared_avatar URL (the onerror fallback src)
}

// view is the fully-resolved template data model.
type view struct {
	CoinImg       string // data-coin-img (shared recharge-coin.png)
	CheckIco      string // data-check-ico (panel milestone-check.png)
	DefaultAvatar string // data-default-avatar (panel member/touxiang.png)
	Avatar        avatarView
}

// Render executes the user_checkin_panel template into w for cfg. It mirrors
// the v11 template: the theme asset base (path_tpl) is applied to the three
// asset paths and the avatar is resolved from user.user_id through the shared
// user_avatar.twig chain. It performs no I/O beyond writing to w and never
// mutates state, so concurrent and repeated calls with equal input are safe.
func Render(w io.Writer, cfg Config) error {
	cfg = normalizeConfig(cfg)
	return tmpl.Execute(w, buildView(cfg))
}

// normalizeConfig fills empty render inputs with the kit defaults.
func normalizeConfig(cfg Config) Config {
	cfg.Props = cfg.Props.Normalize()
	return cfg
}

// buildView resolves the whole render model.
func buildView(cfg Config) view {
	return view{
		CoinImg:       cfg.PathTpl + sharedImgPrefix + "recharge/recharge-coin.png",
		CheckIco:      cfg.PathTpl + panelImgPrefix + "checkin/milestone-check.png",
		DefaultAvatar: cfg.PathTpl + panelImgPrefix + "member/touxiang.png",
		Avatar:        buildAvatar(cfg),
	}
}

// buildAvatar reproduces the shared user_avatar.twig include with
// {uid: user.user_id, class: 'uc-hero__avatar mac-avatar__img', size: 56}
// (alt is not passed, so it defaults to ""). The resolution chain mirrors the
// partial field-for-field:
//
//	src = mac_get_user_portrait(uid)
//	_has_upload = uid > 0 and src != '' and src != mac_get_user_portrait(0)
//	if not _has_upload and theme_avatar != '': src = theme avatar (abs→verbatim, else mac_url_img); use_theme=true
//	elif not _has_upload and 'touxiang.png' in src: use_theme=true
//	elif not _has_upload and (not src or 'avatar-default.' in src or 'avatar-placeholder.' in src): src = ''
func buildAvatar(cfg Config) avatarView {
	uid := cfg.UserID

	src := portraitOf(cfg.Resolvers, uid)
	fallback := portraitOf(cfg.Resolvers, 0)
	hasUpload := uid > 0 && src != "" && src != fallback

	themeAvatar := ""
	if cfg.Resolvers != nil && cfg.Resolvers.ThemeAvatar != nil {
		themeAvatar = strings.TrimSpace(cfg.Resolvers.ThemeAvatar())
	}

	useTheme := false
	switch {
	case !hasUpload && themeAvatar != "":
		src = resolveThemeAvatar(cfg.Resolvers, themeAvatar)
		useTheme = true
	case !hasUpload && strings.Contains(src, "touxiang.png"):
		useTheme = true
	case !hasUpload && (src == "" || strings.Contains(src, "avatar-default.") || strings.Contains(src, "avatar-placeholder.")):
		src = ""
	}

	return avatarView{
		Has:      src != "",
		Src:      src,
		Alt:      "",
		Size:     avatarSize,
		Class:    avatarClass,
		UseTheme: useTheme,
		OnError:  cfg.PathTpl + sharedImgPrefix + avatarDefaultName,
	}
}

// portraitOf calls the Portrait resolver, degrading to "" when it is nil.
func portraitOf(r *Resolvers, uid int64) string {
	if r != nil && r.Portrait != nil {
		return r.Portrait(uid)
	}
	return ""
}

// resolveThemeAvatar mirrors the shared user_avatar.twig theme-avatar branch:
// an absolute/scheme-relative URL is used verbatim, otherwise it is passed
// through mac_url_img (the ImgURL resolver).
func resolveThemeAvatar(r *Resolvers, td string) string {
	if strings.HasPrefix(td, "http://") || strings.HasPrefix(td, "https://") ||
		strings.HasPrefix(td, "//") || strings.HasPrefix(td, "/") {
		return td
	}
	if r != nil && r.ImgURL != nil {
		return r.ImgURL(td)
	}
	return td
}
