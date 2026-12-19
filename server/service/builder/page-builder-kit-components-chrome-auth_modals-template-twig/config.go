package authmodals

// ModalConfig is the runtime auth-modal config for one modal shell, mirroring
// the v11 PageBuilderAuthModalConfig defaults (the `auth_modal` context the
// template reads via `_am.login` / `_am.findpass`). These are site-wide
// designer values, not component.json props — auth_modals has no props.
type ModalConfig struct {
	// Welcome is the visual block headline (login default 欢迎回来, findpass
	// default 找回密码).
	Welcome string `json:"welcome"`
	// Hint is the visual block sub-line (login default
	// 登录即可收藏、评论与同步观看记录, findpass default 选择方式验证身份后重置).
	Hint string `json:"hint"`
	// TitleText is the dialog heading (login default 登录 / 注册, findpass
	// default 找回密码).
	TitleText string `json:"title_text"`
	// Subtitle is the optional dialog sub-heading (login default
	// 新用户将自动创建账号; findpass never renders a subtitle — the v11 with
	// block omits it).
	Subtitle string `json:"subtitle"`
	// HeroImage is the custom visual hero URL; "" keeps the --tint class and
	// falls back to the default hero asset.
	HeroImage string `json:"hero_image"`
	// HeroImageMobile is the custom mobile hero URL; "" keeps the --tint-m
	// class and falls back to the default mobile hero asset.
	HeroImageMobile string `json:"hero_image_mobile"`
}

// Assets holds the resolved shared asset URLs the auth_card_visual block
// references (v11 auth_card_visual.twig maccms.path_tpl / maccms.path
// resolution). The component renders already-resolved URLs; the caller
// supplies the theme-resolved values.
type Assets struct {
	// DefaultHero is the auth-login-hero.webp URL used when HeroImage is "".
	DefaultHero string `json:"default_hero"`
	// DefaultHeroMobile is the auth-login-banner.webp URL used when
	// HeroImageMobile is "".
	DefaultHeroMobile string `json:"default_hero_mobile"`
	// Logo is the logo-mark.svg URL.
	Logo string `json:"logo"`
}

// Config is the full auth-modal config: the two modal shells plus the shared
// assets.
type Config struct {
	Login    ModalConfig `json:"login"`
	Findpass ModalConfig `json:"findpass"`
	Assets   Assets      `json:"assets"`
}

// Fixed ids/labels/lang keys baked into the auth_modals template (the with
// blocks of template.twig). These are constants, not designer-configurable.
const (
	loginModalID    = "login"
	loginTitleID    = "auth-modal-login-title"
	loginCloseLabel = "关闭登录窗口"

	findpassModalID    = "findpass"
	findpassTitleID    = "auth-modal-findpass-title"
	findpassCloseLabel = "关闭找回密码窗口"
)

// Fixed lang keys baked into the template (with-block *lang values).
const (
	langCloseLogin    = "string_auth_close_login"
	langWelcomeLogin  = "string_auth_welcome"
	langHintLogin     = "string_auth_hint"
	langTitleLogin    = "user_unified_page_title"
	langSubtitleLogin = "string_auth_subtitle"

	langCloseFindpass   = "string_auth_close_findpass"
	langWelcomeFindpass = "user_zhaohuimima"
	langHintFindpass    = "string_auth_findpass_hint"
	langTitleFindpass   = "user_zhaohuimima"
	langFootFindpass    = "user_zjdengl"
)

// DefaultConfig returns the kit default auth-modal config, mirroring v11
// PageBuilderAuthModalConfig::defaults() (see also
// server/service/builder/pagebuilder DefaultAuthModal).
func DefaultConfig() Config {
	return Config{
		Login: ModalConfig{
			Welcome:   "欢迎回来",
			Hint:      "登录即可收藏、评论与同步观看记录",
			TitleText: "登录 / 注册",
			Subtitle:  "新用户将自动创建账号",
		},
		Findpass: ModalConfig{
			Welcome:   "找回密码",
			Hint:      "选择方式验证身份后重置",
			TitleText: "找回密码",
		},
	}
}

// normalizeModal fills empty text fields with the kit defaults (mirroring the
// template's `_login.x|default(...)` chains). Hero fields are left empty: the
// default hero assets are resolved at render time from Assets.
func normalizeModal(m ModalConfig, def ModalConfig) ModalConfig {
	out := m
	if out.Welcome == "" {
		out.Welcome = def.Welcome
	}
	if out.Hint == "" {
		out.Hint = def.Hint
	}
	if out.TitleText == "" {
		out.TitleText = def.TitleText
	}
	if out.Subtitle == "" {
		out.Subtitle = def.Subtitle
	}
	return out
}
