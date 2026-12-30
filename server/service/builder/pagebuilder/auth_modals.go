package pagebuilder

import (
	"io"

	authmodals "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-auth_modals-template-twig"
)

// This file is the pagebuilder runtime entry for the auth_modals component
// (PB09). auth_modals is not a page-tree block: it has no designer props
// (component.json "props": {}) and its site-wide text lives under the
// __auth_modal__ virtual route, managed by DefaultAuthModal / MergeAuthModal.
// This entry bridges that config map to the typed authmodals component (which
// renders the two modal shells and delegates their bodies to the auth_form /
// auth_recovery pieces via the Body slot).

// AuthModalsRuntime carries the resolved shared asset URLs the auth_modals
// visual block references (default login hero / mobile banner / logo-mark),
// resolved by the SSR/theme bridge (out of scope of this slice).
type AuthModalsRuntime struct {
	Assets authmodals.Assets
}

// AuthModalsConfig bridges the pagebuilder auth-modal config map (the
// DefaultAuthModal / MergeAuthModal output) to the typed authmodals.Config.
// Empty text fields are left empty so the component's own default chain fills
// them.
func AuthModalsConfig(cfg map[string]any) authmodals.Config {
	var out authmodals.Config
	if cfg == nil {
		return out
	}
	if m, ok := cfg["login"].(map[string]any); ok {
		out.Login = authModalConfigFromMap(m)
	}
	if m, ok := cfg["findpass"].(map[string]any); ok {
		out.Findpass = authModalConfigFromMap(m)
	}
	return out
}

func authModalConfigFromMap(m map[string]any) authmodals.ModalConfig {
	return authmodals.ModalConfig{
		Welcome:         stringOf(m["welcome"]),
		Hint:            stringOf(m["hint"]),
		TitleText:       stringOf(m["title_text"]),
		Subtitle:        stringOf(m["subtitle"]),
		HeroImage:       stringOf(m["hero_image"]),
		HeroImageMobile: stringOf(m["hero_image_mobile"]),
	}
}

// RenderAuthModals renders the auth_modals component (the login + findpass
// modal shells) for the given auth-modal config and pre-rendered modal bodies.
// cfg is the DefaultAuthModal / MergeAuthModal output; rt carries the resolved
// hero/logo asset URLs. It performs no I/O beyond writing to w.
func RenderAuthModals(w io.Writer, cfg map[string]any, body authmodals.Body, rt AuthModalsRuntime) error {
	c := AuthModalsConfig(cfg)
	c.Assets = rt.Assets
	return authmodals.Render(w, c, body)
}
