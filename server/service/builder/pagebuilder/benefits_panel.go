package pagebuilder

import (
	"io"

	benefitspanel "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-benefits_panel-template-twig"
)

// This file is the pagebuilder runtime entry for the benefits_panel component
// (PB69). benefits_panel is a member block (palette: false) that renders the
// member-benefits hero panel (logged-in stats + upgrade CTA, or the guest
// login prompt). The component template package already existed; this entry
// bridges the JSON-shaped block ({"component":"benefits_panel",
// "props":{"variant":"default"}}) to the typed benefitspanel component and
// passes the resolved member user + routes + now as runtime values.

// BenefitsPanelRuntime carries the resolved runtime member user, routes and
// render-time "now" the benefits_panel template delegates to.
type BenefitsPanelRuntime struct {
	// User is the resolved member user (user.user_id / group / points /
	// end_time).
	User benefitspanel.User
	// Routes are the resolved upgrade/login link targets (mac_url).
	Routes benefitspanel.Routes
	// Now is the render-time unix timestamp (seconds); 0/negative uses
	// time.Now().
	Now int64
}

// BenefitsPanelProps extracts the benefits_panel designer prop (variant) from a
// JSON-shaped block.
func BenefitsPanelProps(block map[string]any) benefitspanel.Props {
	props, _ := block["props"].(map[string]any)
	p := benefitspanel.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["variant"]; ok {
		p.Variant = stringOf(v)
	}
	return p
}

// RenderBenefitsPanel renders one benefits_panel block (JSON-shaped) into w
// using the benefitspanel component. Props are read from block["props"]; rt
// supplies the resolved user, routes and now. It performs no I/O beyond writing
// to w.
func RenderBenefitsPanel(w io.Writer, block map[string]any, rt BenefitsPanelRuntime) error {
	return benefitspanel.Render(w, benefitspanel.Config{
		Props:  BenefitsPanelProps(block),
		User:   rt.User,
		Routes: rt.Routes,
		Now:    rt.Now,
	})
}

// FindBenefitsPanelBlock returns the first benefits_panel block in a page tree
// across all six regions.
func FindBenefitsPanelBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "benefits_panel" {
				return b
			}
		}
	}
	return nil
}

// RenderBenefitsPanelPage renders the benefits_panel block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderBenefitsPanelPage(w io.Writer, page map[string]any, rt BenefitsPanelRuntime) (bool, error) {
	block := FindBenefitsPanelBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderBenefitsPanel(w, block, rt)
}
