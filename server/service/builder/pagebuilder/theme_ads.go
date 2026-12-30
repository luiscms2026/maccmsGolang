package pagebuilder

import (
	"io"

	themeads "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-theme_ads-template-twig"
)

// This file is the pagebuilder runtime entry for the theme_ads component
// (PB08). theme_ads is a page-tree block that appears across many regions
// (channel/hero/content/sidebar) — the scaffold and the banner1/search_v
// relocation all emit it — and its template is a slot dispatcher over twelve
// ad slots. This entry bridges the JSON-shaped block
// ({"component":"theme_ads","props":{slot,marquee}}) to the typed themeads
// component, reusing it verbatim. The resolved ad payloads (ads_visible,
// theme('ads'), ad_slot_rows) are produced by the ThemeAds bridge/SSR (out of
// scope of this slice) and carried here as already-resolved runtime values.

// ThemeAdsRuntime is the resolved runtime context a theme_ads block needs
// beyond its own props: the ads_visible() result and the theme('ads') /
// ad_slot_rows payloads. Every field mirrors a v11 bridge read performed by
// the ThemeAds service / ThemeExtension (out of scope of this slice);
// themeads.Config is the single source of truth for the field semantics.
type ThemeAdsRuntime struct {
	// Visible is the resolved ads_visible() result (global ads tri-state with
	// VIP hiding).
	Visible bool
	// Ads is theme('ads') — the per-slot groups (all/vod_w/vod_r/art_w/art_r/
	// double/play/search_v).
	Ads themeads.Ads
	// Slots carries the already-filtered structured rows (ad_slot_rows for
	// banner1/icon1/bottom/sitejs).
	Slots themeads.Slots
}

// ThemeAdsProps extracts the theme_ads designer props (slot / marquee, plus
// the runtime-injected icon1 variant) from a JSON-shaped block (as produced by
// the Scaffolder / Sanitizer). It is the page-tree -> typed-props bridge;
// values are coerced with the sanitizer's PHP-cast semantics.
func ThemeAdsProps(block map[string]any) themeads.Props {
	props, _ := block["props"].(map[string]any)
	return themeAdsPropsFromMap(props)
}

func themeAdsPropsFromMap(props map[string]any) themeads.Props {
	var p themeads.Props
	if props == nil {
		return p
	}
	if v, ok := props["slot"]; ok {
		p.Slot = stringOf(v)
	}
	if v, ok := props["marquee"]; ok {
		p.Marquee = phpBool(v)
	}
	if v, ok := props["variant"]; ok {
		p.Variant = stringOf(v)
	}
	return p
}

// ResolveThemeAds resolves a theme_ads block into the component Config (props
// plus the bridge values), mirroring the v11 "props + theme('ads') +
// ads_visible() + ad_slot_rows" read.
func ResolveThemeAds(block map[string]any, rt ThemeAdsRuntime) themeads.Config {
	return themeads.Config{
		Props:   ThemeAdsProps(block),
		Visible: rt.Visible,
		Ads:     rt.Ads,
		Slots:   rt.Slots,
	}
}

// RenderThemeAds renders one theme_ads block (JSON-shaped) into w using the
// themeads component. Props are read from block["props"]; rt supplies the
// resolved ad payloads. An empty/unknown slot renders nothing (the v11 elseif
// chain falls through). It performs no I/O beyond writing to w.
func RenderThemeAds(w io.Writer, block map[string]any, rt ThemeAdsRuntime) error {
	return themeads.Render(w, ResolveThemeAds(block, rt))
}

// FindThemeAdsBlock returns the first theme_ads block in a page tree across all
// six regions, optionally filtered to the given slot ("" matches any slot). It
// returns nil when the page carries no matching theme_ads block.
func FindThemeAdsBlock(page map[string]any, slot string) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "theme_ads" {
				if slot == "" || blockSlot(b) == slot {
					return b
				}
			}
		}
	}
	return nil
}
