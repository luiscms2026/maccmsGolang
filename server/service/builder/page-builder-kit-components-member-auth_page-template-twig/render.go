package authpage

import (
	"bytes"
	"embed"
	"html/template"
	"io"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// Lang is one front_langs entry.
type Lang struct {
	Code  string `json:"code"`
	Label string `json:"label"`
}

// MsgChannels is the msg_channels result.
type MsgChannels struct {
	Email bool
	Phone bool
}

// view is the template data model.
type view struct {
	Layout        string
	NoHero        bool
	Panel         string
	ShowHero      bool
	PageTitle     string
	PageTitleLang string
	PageDesc      string
	PageDescLang  string
	BannerSrc     string
	BannerSrcM    string
	Langs         []Lang
	CurLang       string
	CurLabel      string
	AuthForm      template.HTML
	FindpassForm  template.HTML
	FindpassMsg   template.HTML
	EmailOK       bool
	PhoneOK       bool
	FindpassURL   string
	LoginURL      string
}

// Context mirrors the runtime globals the template reads.
type Context struct {
	PathTpl     string // maccms.path_tpl
	CurLang     string // lang
	DefaultLang string // site.default_lang
}

// Resolvers bundles the SSR/shared concerns the template delegates to.
type Resolvers struct {
	// AuthForm renders the auth_form partial.
	AuthForm func(w io.Writer, expandInvite bool) error
	// FindpassForm renders the _shared/auth_findpass_form partial.
	FindpassForm func(w io.Writer) error
	// FindpassMsg renders the _shared/auth_findpass_msg partial.
	FindpassMsg func(w io.Writer) error
	// ImgURL mirrors mac_url_img.
	ImgURL func(pic string) string
	// LangKnown mirrors mac_i18n_key.
	LangKnown func(text, key string) bool
	// Langs mirrors front_langs().
	Langs func() []Lang
	// URL mirrors mac_url(route).
	URL func(route string) string
	// MsgChannels mirrors msg_channels().
	MsgChannels func() MsgChannels
}

// Config is the full render input for auth_page.
type Config struct {
	Props     Props      `json:"props"`
	Context   Context    `json:"context"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults.
func DefaultConfig() Config {
	return Config{Props: DefaultProps(), Context: Context{DefaultLang: "zh-Hans"}}
}

// Render executes the auth_page template into w for cfg. It mirrors the v11
// template: the layout wrapper, the hero (split only), the mobile banner, the
// language dropdown, and the three panels (login/findpass/findpass_msg). The
// form bodies are injected via Resolvers. It performs no I/O beyond writing to
// w.
func Render(w io.Writer, cfg Config) error {
	p := cfg.Props.Normalize()
	showHero := true
	if p.ShowHero != nil {
		showHero = *p.ShowHero
	}

	pageTitle, pageTitleLang := resolvePageTitle(p)
	pageDesc, pageDescLang := resolvePageDesc(p)

	bannerSrc, bannerSrcM := resolveBanners(p, cfg.Context, cfg.Resolvers)

	langs := []Lang(nil)
	if cfg.Resolvers != nil && cfg.Resolvers.Langs != nil {
		langs = cfg.Resolvers.Langs()
	}
	curLang := cfg.Context.CurLang
	if curLang == "" {
		curLang = cfg.Context.DefaultLang
	}
	curLabel := ""
	for _, l := range langs {
		if l.Code == curLang {
			curLabel = l.Label
		}
	}
	if curLabel == "" && len(langs) > 0 {
		curLabel = langs[0].Label
	}

	authForm := renderAuthForm(cfg.Resolvers, p.ExpandInvite)
	findpassForm := renderFindpassForm(cfg.Resolvers)
	findpassMsg := renderFindpassMsg(cfg.Resolvers)

	var emailOK, phoneOK bool
	if cfg.Resolvers != nil && cfg.Resolvers.MsgChannels != nil {
		ch := cfg.Resolvers.MsgChannels()
		emailOK = ch.Email
		phoneOK = ch.Phone
	}

	findpassURL := ""
	loginURL := ""
	if cfg.Resolvers != nil && cfg.Resolvers.URL != nil {
		findpassURL = cfg.Resolvers.URL("user/findpass")
		loginURL = cfg.Resolvers.URL("user/login")
	}

	return tmpl.Execute(w, view{
		Layout:        p.Layout,
		NoHero:        !showHero,
		Panel:         p.Panel,
		ShowHero:      showHero,
		PageTitle:     pageTitle,
		PageTitleLang: pageTitleLang,
		PageDesc:      pageDesc,
		PageDescLang:  pageDescLang,
		BannerSrc:     bannerSrc,
		BannerSrcM:    bannerSrcM,
		Langs:         langs,
		CurLang:       curLang,
		CurLabel:      curLabel,
		AuthForm:      authForm,
		FindpassForm:  findpassForm,
		FindpassMsg:   findpassMsg,
		EmailOK:       emailOK,
		PhoneOK:       phoneOK,
		FindpassURL:   findpassURL,
		LoginURL:      loginURL,
	})
}

func resolvePageTitle(p Props) (string, string) {
	if p.HeroTitle != "" {
		return p.HeroTitle, ""
	}
	if p.Panel == PanelFindpass || p.Panel == PanelFindpassMsg {
		return "找回密码", "user_ylwtzhmm"
	}
	return "登录", "string_login"
}

func resolvePageDesc(p Props) (string, string) {
	if p.HeroDesc != "" {
		return p.HeroDesc, ""
	}
	if p.Panel == PanelFindpass || p.Panel == PanelFindpassMsg {
		return "选择方式验证身份后重置", "string_auth_findpass_hint"
	}
	return "登录即可收藏、评论与同步观看记录", "string_auth_hint"
}

func resolveBanners(p Props, ctx Context, r *Resolvers) (string, string) {
	assetBase := strings.TrimRight(ctx.PathTpl, "/") + "/page-builder-components/auth_page/assets/img/"
	heroImg := strings.TrimSpace(p.HeroImage)
	heroImgM := strings.TrimSpace(p.HeroImageMobile)

	banner := ""
	if heroImg != "" {
		banner = resolveImg(heroImg, r)
	} else {
		banner = assetBase + "auth-login-hero.webp"
	}

	bannerM := ""
	switch {
	case heroImgM != "":
		bannerM = resolveImg(heroImgM, r)
	case heroImg != "":
		bannerM = banner
	default:
		bannerM = assetBase + "auth-login-banner.webp"
	}
	return banner, bannerM
}

func resolveImg(img string, r *Resolvers) string {
	if strings.HasPrefix(img, "http://") || strings.HasPrefix(img, "https://") || strings.HasPrefix(img, "//") || strings.HasPrefix(img, "/") {
		return img
	}
	if r != nil && r.ImgURL != nil {
		return r.ImgURL(img)
	}
	return img
}

func renderAuthForm(r *Resolvers, expandInvite bool) template.HTML {
	if r == nil || r.AuthForm == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := r.AuthForm(&buf, expandInvite); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}

func renderFindpassForm(r *Resolvers) template.HTML {
	if r == nil || r.FindpassForm == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := r.FindpassForm(&buf); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}

func renderFindpassMsg(r *Resolvers) template.HTML {
	if r == nil || r.FindpassMsg == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := r.FindpassMsg(&buf); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}
