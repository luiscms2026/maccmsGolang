package pagebuilder

import (
	"io"

	membernav "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-member_nav-template-twig"
)

// This file is the pagebuilder runtime entry for the member_nav component
// (PB25). member_nav is a member-shell chrome widget (palette: false, pageTypes
// ["member"]): it is included by member_shell / member_shell_sheet with the
// current member-page slug, not placed in a page-tree region. This entry
// bridges the JSON-shaped block ({"component":"member_nav","props":
// {active}}) to the typed membernav component and passes the resolved mac_url
// helper + legacy active alias as runtime values.

// MemberNavRuntime carries the resolved legacy top-level active alias and the
// mac_url helper the member_nav template delegates to.
type MemberNavRuntime struct {
	// Active is the legacy top-level active fallback (v11 `active`, from the
	// member shell); empty means no legacy alias (props.active then "index" win).
	Active string
	// URL resolves mac_url(model) (e.g. "user/index"); nil uses the kit default
	// "/user/index" routes.
	URL func(model string) string
}

// MemberNavProps extracts the member_nav designer prop (active) from a
// JSON-shaped block. It is the page-tree -> typed-props bridge.
func MemberNavProps(block map[string]any) membernav.Props {
	props, _ := block["props"].(map[string]any)
	return memberNavPropsFromMap(props)
}

func memberNavPropsFromMap(props map[string]any) membernav.Props {
	var p membernav.Props
	if props == nil {
		return p
	}
	if v, ok := props["active"]; ok {
		p.Active = stringOf(v)
	}
	return p
}

// RenderMemberNav renders one member_nav block (JSON-shaped) into w using the
// membernav component. Props are read from block["props"]; rt supplies the
// legacy active alias and the mac_url helper. It performs no I/O beyond writing
// to w.
func RenderMemberNav(w io.Writer, block map[string]any, rt MemberNavRuntime) error {
	return membernav.Render(w, membernav.Config{
		Props:     MemberNavProps(block),
		Legacy:    membernav.Legacy{Active: rt.Active},
		Resolvers: &membernav.Resolvers{URL: rt.URL},
	})
}
