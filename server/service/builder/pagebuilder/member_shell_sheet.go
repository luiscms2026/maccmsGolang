package pagebuilder

import (
	"html/template"
	"io"
	"time"

	membershellsheet "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-member_shell_sheet-template-twig"
)

// This file is the pagebuilder runtime entry for the member_shell_sheet
// component (PB76). member_shell_sheet is a member block (palette: false) that
// renders the sheet-style member-center shell (hub header / back-to-profile
// header + the body slot). Its template package already existed; this entry
// bridges the JSON-shaped block ({"component":"member_shell_sheet",
// "props":{"active":"index",...},"slots":{"body":[...]}}) to the typed
// membershellsheet component and passes the resolved user + routes + body slot
// + renderers as runtime values.

// MemberShellSheetRuntime carries the resolved runtime context and SSR
// renderers the member_shell_sheet template delegates to.
type MemberShellSheetRuntime struct {
	// Legacy are the legacy top-level aliases.
	Legacy membershellsheet.Legacy
	// User is the resolved member user.
	User membershellsheet.User
	// Routes are the resolved mac_url/maccms values.
	Routes membershellsheet.Routes
	// Now is the clock for the membership-expiry comparison (zero = now).
	Now time.Time
	// MemberBody is the legacy raw member body HTML (used when Slots is empty).
	MemberBody template.HTML
	// PBPath is the pb_path prefix for the slot block paths.
	PBPath string
	// Preview is passed through to the Block renderer.
	Preview bool
	// Block renders one slots.body child.
	Block func(w io.Writer, block any, path string, preview bool) error
	// Avatar renders the shared user_avatar partial.
	Avatar func(w io.Writer, uid int, class string, size int, alt string) error
	// HubMenu renders the member_hub_menu sub-block.
	HubMenu func(w io.Writer, active string) error
	// ProfileCard renders the member_profile_card sub-block.
	ProfileCard func(w io.Writer, user membershellsheet.User) error
	// Nav renders the member_nav sub-block.
	Nav func(w io.Writer, active string) error
	// I18nKey resolves mac_i18n_key.
	I18nKey func(text, key string) string
}

// MemberShellSheetProps extracts the member_shell_sheet designer props (title /
// show_hub / require_login / active) from a JSON-shaped block.
func MemberShellSheetProps(block map[string]any) membershellsheet.Props {
	props, _ := block["props"].(map[string]any)
	p := membershellsheet.DefaultProps()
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
		p.Active = stringOf(v)
	}
	return p
}

// memberShellSheetSlots extracts slots.body (the designer-placed body blocks).
func memberShellSheetSlots(block map[string]any) []any {
	slots, _ := block["slots"].(map[string]any)
	body, _ := slots["body"].([]any)
	return body
}

// RenderMemberShellSheet renders one member_shell_sheet block (JSON-shaped)
// into w using the membershellsheet component. Props and slots are read from
// block; rt supplies the resolved user, routes, body and renderers.
func RenderMemberShellSheet(w io.Writer, block map[string]any, rt MemberShellSheetRuntime) error {
	return membershellsheet.Render(w, membershellsheet.Config{
		Props:       MemberShellSheetProps(block),
		Legacy:      rt.Legacy,
		User:        rt.User,
		Routes:      rt.Routes,
		Now:         rt.Now,
		Slots:       memberShellSheetSlots(block),
		MemberBody:  rt.MemberBody,
		Path:        rt.PBPath,
		Preview:     rt.Preview,
		Block:       rt.Block,
		Avatar:      rt.Avatar,
		HubMenu:     rt.HubMenu,
		ProfileCard: rt.ProfileCard,
		Nav:         rt.Nav,
		I18nKey:     rt.I18nKey,
	})
}

// FindMemberShellSheetBlock returns the first member_shell_sheet block in a
// page tree across all six regions.
func FindMemberShellSheetBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "member_shell_sheet" {
				return b
			}
		}
	}
	return nil
}

// RenderMemberShellSheetPage renders the member_shell_sheet block of a page
// tree (the preset/page-tree -> HTML entry).
func RenderMemberShellSheetPage(w io.Writer, page map[string]any, rt MemberShellSheetRuntime) (bool, error) {
	block := FindMemberShellSheetBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderMemberShellSheet(w, block, rt)
}
