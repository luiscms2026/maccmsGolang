package pagebuilder

import (
	"io"

	authpage "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-auth_page-template-twig"
)

// This file is the pagebuilder runtime entry for the auth_page component
// (PB68). auth_page is a member block (palette: false) that renders the unified
// login/register/find-password page. This entry bridges the JSON-shaped block
// ({"component":"auth_page","props":{"panel":"login",...}}) to the typed
// authpage component and passes the resolved form bodies + helpers as runtime
// values.

// AuthPageRuntime carries the resolved context and SSR resolvers the auth_page
// template delegates to.
type AuthPageRuntime struct {
	// Context is the runtime context (maccms.path_tpl + lang).
	Context authpage.Context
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
	Langs func() []authpage.Lang
	// URL mirrors mac_url(route).
	URL func(route string) string
	// MsgChannels mirrors msg_channels().
	MsgChannels func() authpage.MsgChannels
}

// AuthPageProps extracts the auth_page designer props (panel / expand_invite /
// hero_* / show_hero / layout) from a JSON-shaped block.
func AuthPageProps(block map[string]any) authpage.Props {
	props, _ := block["props"].(map[string]any)
	p := authpage.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["panel"]; ok {
		p.Panel = stringOf(v)
	}
	if v, ok := props["expand_invite"]; ok {
		p.ExpandInvite = phpBool(v)
	}
	if v, ok := props["hero_title"]; ok {
		p.HeroTitle = stringOf(v)
	}
	if v, ok := props["hero_desc"]; ok {
		p.HeroDesc = stringOf(v)
	}
	if v, ok := props["hero_image"]; ok {
		p.HeroImage = stringOf(v)
	}
	if v, ok := props["hero_image_mobile"]; ok {
		p.HeroImageMobile = stringOf(v)
	}
	if v, ok := props["show_hero"]; ok {
		p.ShowHero = boolPtrValue(phpBool(v))
	}
	if v, ok := props["layout"]; ok {
		p.Layout = stringOf(v)
	}
	return p
}

// RenderAuthPage renders one auth_page block (JSON-shaped) into w using the
// authpage component. Props are read from block["props"]; rt supplies the
// resolved form bodies and helpers.
func RenderAuthPage(w io.Writer, block map[string]any, rt AuthPageRuntime) error {
	return authpage.Render(w, authpage.Config{
		Props:   AuthPageProps(block),
		Context: rt.Context,
		Resolvers: &authpage.Resolvers{
			AuthForm:     rt.AuthForm,
			FindpassForm: rt.FindpassForm,
			FindpassMsg:  rt.FindpassMsg,
			ImgURL:       rt.ImgURL,
			LangKnown:    rt.LangKnown,
			Langs:        rt.Langs,
			URL:          rt.URL,
			MsgChannels:  rt.MsgChannels,
		},
	})
}

// FindAuthPageBlock returns the first auth_page block in a page tree across all
// six regions.
func FindAuthPageBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "auth_page" {
				return b
			}
		}
	}
	return nil
}

// RenderAuthPagePage renders the auth_page block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderAuthPagePage(w io.Writer, page map[string]any, rt AuthPageRuntime) (bool, error) {
	block := FindAuthPageBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderAuthPage(w, block, rt)
}
