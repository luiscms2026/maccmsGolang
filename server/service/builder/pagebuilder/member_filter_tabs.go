package pagebuilder

import (
	"io"

	memberfiltertabs "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-member_filter_tabs-template-twig"
)

// This file is the pagebuilder runtime entry for the member_filter_tabs
// component (PB72). member_filter_tabs is a member block (palette: false) that
// renders the member-center filter tabs (favs/plays). Its template package
// already existed; this entry bridges the JSON-shaped block
// ({"component":"member_filter_tabs","props":{"preset":"favs","active_mid":0}})
// to the typed memberfiltertabs component and passes the resolved request
// param.mid + resolvers as runtime values.

// MemberFilterTabsRuntime carries the resolved request param.mid and SSR
// resolvers the member_filter_tabs template delegates to.
type MemberFilterTabsRuntime struct {
	// ParamMid is param.mid (the URL query mid).
	ParamMid int
	// URL mirrors mac_url(action, {mid}).
	URL func(action string, mid int) string
	// ModuleLabel mirrors mac_module_label(mid).
	ModuleLabel func(mid int) memberfiltertabs.ModuleLabel
	// I18nKey mirrors mac_i18n_key(text, key).
	I18nKey func(text, key string) string
}

// MemberFilterTabsProps extracts the member_filter_tabs designer props (preset /
// active_mid / action / items / aria_label / mod) from a JSON-shaped block.
func MemberFilterTabsProps(block map[string]any) memberfiltertabs.Props {
	props, _ := block["props"].(map[string]any)
	p := memberfiltertabs.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["preset"]; ok {
		p.Preset = stringOf(v)
	}
	if v, ok := props["active_mid"]; ok {
		p.ActiveMid = intPtrValue(phpIntCast(v))
	}
	if v, ok := props["action"]; ok {
		p.Action = stringOf(v)
	}
	if v, ok := props["items"]; ok {
		p.Items = tabItemsOf(v)
	}
	if v, ok := props["aria_label"]; ok {
		p.AriaLabel = strPtrValue(stringOf(v))
	}
	if v, ok := props["mod"]; ok {
		p.Mod = stringOf(v)
	}
	return p
}

// tabItemsOf coerces a JSON/Go shaped items value into []TabItem.
func tabItemsOf(v any) []memberfiltertabs.TabItem {
	rows, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]memberfiltertabs.TabItem, 0, len(rows))
	for _, r := range rows {
		m, ok := r.(map[string]any)
		if !ok {
			continue
		}
		out = append(out, memberfiltertabs.TabItem{
			Mid:   phpIntCast(m["mid"]),
			Label: stringOf(m["label"]),
			Lang:  stringOf(m["lang"]),
		})
	}
	return out
}

// RenderMemberFilterTabs renders one member_filter_tabs block (JSON-shaped)
// into w using the memberfiltertabs component. Props are read from
// block["props"]; rt supplies the resolved param.mid and resolvers.
func RenderMemberFilterTabs(w io.Writer, block map[string]any, rt MemberFilterTabsRuntime) error {
	return memberfiltertabs.Render(w, memberfiltertabs.Config{
		Props:    MemberFilterTabsProps(block),
		ParamMid: rt.ParamMid,
		Resolvers: &memberfiltertabs.Resolvers{
			URL:         rt.URL,
			ModuleLabel: rt.ModuleLabel,
			I18nKey:     rt.I18nKey,
		},
	})
}

// FindMemberFilterTabsBlock returns the first member_filter_tabs block in a
// page tree across all six regions.
func FindMemberFilterTabsBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "member_filter_tabs" {
				return b
			}
		}
	}
	return nil
}

// RenderMemberFilterTabsPage renders the member_filter_tabs block of a page
// tree (the preset/page-tree -> HTML entry).
func RenderMemberFilterTabsPage(w io.Writer, page map[string]any, rt MemberFilterTabsRuntime) (bool, error) {
	block := FindMemberFilterTabsBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderMemberFilterTabs(w, block, rt)
}
