package authmodals

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// Body is the already-rendered (escaped) modal body content for the two
// shells. The login body is produced by the auth_form component and the
// findpass body by the auth_recovery shared partial — both separate
// page-builder-kit pieces, so Render receives their output rather than
// duplicating it.
type Body struct {
	Login    template.HTML
	Findpass template.HTML
}

// view is the template data model for the two-shell document.
type view struct {
	Login    modalView
	Findpass modalView
}

// modalView is one modal shell's render model.
type modalView struct {
	ID             string
	CloseLabel     string
	CloseLabelLang string
	Welcome        string
	WelcomeLang    string
	Hint           string
	HintLang       string
	TitleID        string
	TitleLang      string
	TitleText      string
	Subtitle       string
	SubtitleLang   string
	HeroSrc        string
	HeroMobileSrc  string
	Tint           bool
	TintM          bool
	Logo           string
	HeadCompact    bool
	DialogWide     bool
	CardRecovery   bool
	Body           template.HTML
	FootFindpass   bool
	FootLang       string
	FootText       string
}

// Render executes the auth_modals template into w for the given config and
// already-rendered modal bodies. It mirrors the v11 template: text fields fall
// back to the kit defaults, hero images fall back to the default assets while
// keeping the tint classes, and every config field is escaped contextually by
// html/template. It never performs I/O beyond writing to w.
func Render(w io.Writer, cfg Config, body Body) error {
	def := DefaultConfig()
	cfg.Login = normalizeModal(cfg.Login, def.Login)
	cfg.Findpass = normalizeModal(cfg.Findpass, def.Findpass)

	v := view{
		Login:    buildLoginView(cfg, body.Login),
		Findpass: buildFindpassView(cfg, body.Findpass),
	}
	return tmpl.Execute(w, v)
}

func heroOr(src, fallback string) string {
	if src == "" {
		return fallback
	}
	return src
}

func buildLoginView(cfg Config, body template.HTML) modalView {
	return modalView{
		ID:             loginModalID,
		CloseLabel:     loginCloseLabel,
		CloseLabelLang: langCloseLogin,
		Welcome:        cfg.Login.Welcome,
		WelcomeLang:    langWelcomeLogin,
		Hint:           cfg.Login.Hint,
		HintLang:       langHintLogin,
		TitleID:        loginTitleID,
		TitleLang:      langTitleLogin,
		TitleText:      cfg.Login.TitleText,
		Subtitle:       cfg.Login.Subtitle,
		SubtitleLang:   langSubtitleLogin,
		HeroSrc:        heroOr(cfg.Login.HeroImage, cfg.Assets.DefaultHero),
		HeroMobileSrc:  heroOr(cfg.Login.HeroImageMobile, cfg.Assets.DefaultHeroMobile),
		Tint:           cfg.Login.HeroImage == "",
		TintM:          cfg.Login.HeroImageMobile == "",
		Logo:           cfg.Assets.Logo,
		Body:           body,
	}
}

func buildFindpassView(cfg Config, body template.HTML) modalView {
	return modalView{
		ID:             findpassModalID,
		CloseLabel:     findpassCloseLabel,
		CloseLabelLang: langCloseFindpass,
		Welcome:        cfg.Findpass.Welcome,
		WelcomeLang:    langWelcomeFindpass,
		Hint:           cfg.Findpass.Hint,
		HintLang:       langHintFindpass,
		TitleID:        findpassTitleID,
		TitleLang:      langTitleFindpass,
		TitleText:      cfg.Findpass.TitleText,
		SubtitleLang:   "", // findpass has no subtitle (the v11 with block omits it)
		HeroSrc:        heroOr(cfg.Findpass.HeroImage, cfg.Assets.DefaultHero),
		HeroMobileSrc:  heroOr(cfg.Findpass.HeroImageMobile, cfg.Assets.DefaultHeroMobile),
		Tint:           cfg.Findpass.HeroImage == "",
		TintM:          cfg.Findpass.HeroImageMobile == "",
		Logo:           cfg.Assets.Logo,
		HeadCompact:    true,
		DialogWide:     true,
		CardRecovery:   true,
		Body:           body,
		FootFindpass:   true,
		FootLang:       langFootFindpass,
		FootText:       "直接登录",
	}
}
