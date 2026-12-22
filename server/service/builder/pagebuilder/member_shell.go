package pagebuilder

import (
	"html/template"
	"io"

	membershell "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-member_shell-template-twig"
)

// This file is the pagebuilder runtime entry for the member_shell component
// (PB75). member_shell is a member block (palette: false) that renders the
// member-center shell (hub header / back-to-profile header + the body slot).
// Its template package already existed; this entry bridges the JSON-shaped
// block ({"component":"member_shell","props":{"active":"index",...},
// "slots":{"body":[...]}}) to the typed membershell component and passes the
// resolved member user + body slot + resolvers as runtime values.

// MemberShellRuntime carries the resolved runtime context and SSR resolvers the
// member_shell template delegates to.
type MemberShellRuntime struct {
	// Legacy are the legacy top-level aliases (active/title/title_lang/
	// show_hub/mnav_action).
	Legacy membershell.Legacy
	// User is the resolved member user.
	User membershell.User
	// MemberBody is the legacy raw member body HTML (used when Slots is empty).
	MemberBody template.HTML
	// PBPath is the pb_path prefix for the slot block paths.
	PBPath string
	// Preview is pb_preview, handed to the block resolver.
	Preview bool
	// Path is maccms.path (the back-to-home href).
	Path string
	// Now is the "now" unix timestamp for the VIP-expiry comparison.
	Now int64
	// URL mirrors mac_url(action).
	URL func(action string) string
	// DateFmt mirrors Twig |date('Y-m-d').
	DateFmt func(unix int64) string
	// I18nKey mirrors mac_i18n_key.
	I18nKey func(text, key string) string
	// Avatar renders the shared user_avatar partial.
	Avatar func(uid int64, class string, size int) string
	// HubMenu renders the member_hub_menu component.
	HubMenu func(active string) string
	// ProfileCard renders the member_profile_card component.
	ProfileCard func() string
	// MemberNav renders the member_nav component.
	MemberNav func(active string) string
	// Block renders one slots.body child.
	Block func(block any, path string, preview bool) string
}

// MemberShellProps extracts the member_shell designer props (title / show_hub /
// require_login / active) from a JSON-shaped block.
func MemberShellProps(block map[string]any) membershell.Props {
	props, _ := block["props"].(map[string]any)
	p := membershell.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["title"]; ok {
		p.Title = strPtrValue(stringOf(v))
	}
	if v, ok := props["show_hub"]; ok {
		p.ShowHub = boolPtrValue(phpBool(v))
	}
	if v, ok := props["require_login"]; ok {
		p.RequireLogin = boolPtrValue(phpBool(v))
	}
	if v, ok := props["active"]; ok {
		p.Active = strPtrValue(stringOf(v))
	}
	return p
}

// memberShellSlots extracts slots.body (the designer-placed body blocks).
func memberShellSlots(block map[string]any) []any {
	slots, _ := block["slots"].(map[string]any)
	body, _ := slots["body"].([]any)
	return body
}

// RenderMemberShell renders one member_shell block (JSON-shaped) into w using
// the membershell component. Props and slots are read from block; rt supplies
// the resolved user, legacy aliases, body and resolvers.
func RenderMemberShell(w io.Writer, block map[string]any, rt MemberShellRuntime) error {
	return membershell.Render(w, membershell.Config{
		Props:      MemberShellProps(block),
		Legacy:     rt.Legacy,
		User:       rt.User,
		Slots:      memberShellSlots(block),
		MemberBody: rt.MemberBody,
		PBPath:     rt.PBPath,
		Preview:    rt.Preview,
		Path:       rt.Path,
		Now:        rt.Now,
		Resolvers: &membershell.Resolvers{
			URL:         rt.URL,
			DateFmt:     rt.DateFmt,
			I18nKey:     rt.I18nKey,
			Avatar:      rt.Avatar,
			HubMenu:     rt.HubMenu,
			ProfileCard: rt.ProfileCard,
			MemberNav:   rt.MemberNav,
			Block:       rt.Block,
		},
	})
}

// FindMemberShellBlock returns the first member_shell block in a page tree
// across all six regions.
func FindMemberShellBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "member_shell" {
				return b
			}
		}
	}
	return nil
}

// RenderMemberShellPage renders the member_shell block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderMemberShellPage(w io.Writer, page map[string]any, rt MemberShellRuntime) (bool, error) {
	block := FindMemberShellBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderMemberShell(w, block, rt)
}
