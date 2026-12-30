package pagebuilder

import (
	"fmt"
	"io"
	"sort"

	channelstrip "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-channel_strip-template-twig"
)

// This file is the pagebuilder runtime entry for the channel_strip component
// (PB01): it bridges the JSON-shaped page-tree blocks produced by the
// Scaffolder / Sanitizer ({"component":"channel_strip","props":{...}}) to the
// typed Go component renderer (the channelstrip package). The channelstrip
// package owns the v11-faithful markup and defaults; this entry owns only the
// props extraction/validation at the page-tree boundary and the runtime-context
// assembly. No new markup, defaults or asset is defined here — the component
// package is reused verbatim.

// ChannelStripRuntime is the resolved runtime context a channel_strip block
// needs beyond its own props. Every field mirrors a v11 mac_* / maccms / obj /
// param read performed by the SSR/theme-design bridge, which is out of scope of
// this slice (channelstrip.Config is the single source of truth for the field
// semantics). Props are deliberately absent: they come from the block itself.
type ChannelStripRuntime struct {
	// Context carries maccms.mid/aid/path/path_tpl and obj.type_id/param.id.
	Context channelstrip.Context
	// ThemeDesign carries _design.navbar.type_ids and _design.channel_chip_limit.
	ThemeDesign channelstrip.ThemeDesign
	// Types is the resolved mac_type({ids, mid:1}) list (second-level rows).
	Types []channelstrip.TypeRow
	// TopTypes is the resolved mac_top_types(1, chip_limit) list.
	TopTypes []channelstrip.TypeRow
	// Routes are the resolved mac_url() targets for the fixed entries.
	Routes channelstrip.Routes
	// ModuleLabels are the resolved mac_module_label(2)/mac_module_label(12)
	// entries (小说/漫画 module names).
	ModuleLabels channelstrip.ModuleLabels
}

// ChannelStripProps extracts and validates the channel_strip designer props
// from a JSON-shaped block (as produced by the Scaffolder or Sanitizer). It is
// the page-tree -> typed-props bridge: numbers/booleans are coerced with the
// same PHP-cast semantics the sanitizer uses, the show_* pointers distinguish
// "absent" (nil, fall back to the v11 default) from an explicit false, and
// chip_limit / type_ids are validated so an illegal payload is reported at the
// render boundary instead of being silently rendered.
func ChannelStripProps(block map[string]any) (channelstrip.Props, error) {
	props, _ := block["props"].(map[string]any)
	return channelStripPropsFromMap(props)
}

// channelStripPropsFromMap builds channelstrip.Props from a props map. A nil
// map yields the zero Props (every field unset, so the component applies its
// v11 default chain at render time).
func channelStripPropsFromMap(props map[string]any) (channelstrip.Props, error) {
	var p channelstrip.Props
	if props == nil {
		return p, nil
	}
	if v, ok := props["compact"]; ok {
		p.Compact = phpBool(v)
	}
	if v, ok := props["chip_limit"]; ok {
		p.ChipLimit = phpIntCast(v)
	}
	if v, ok := props["show_icons"]; ok {
		p.ShowIcons = boolPtrValue(phpBool(v))
	}
	if v, ok := props["show_more"]; ok {
		p.ShowMore = boolPtrValue(phpBool(v))
	}
	if v, ok := props["show_live"]; ok {
		p.ShowLive = boolPtrValue(phpBool(v))
	}
	if v, ok := props["show_gbook"]; ok {
		p.ShowGbook = boolPtrValue(phpBool(v))
	}
	if v, ok := props["show_map"]; ok {
		p.ShowMap = boolPtrValue(phpBool(v))
	}
	if v, ok := props["type_ids"]; ok {
		ids, err := intSliceOf(v)
		if err != nil {
			return p, fmt.Errorf("pagebuilder: channel_strip type_ids: %w", err)
		}
		p.TypeIDs = ids
	}
	if err := p.Validate(); err != nil {
		return p, err
	}
	return p, nil
}

// boolPtrValue returns a pointer to v (the show_* props are pointers so an
// explicit false is distinguishable from "absent").
func boolPtrValue(v bool) *bool { return &v }

// strPtrValue returns a pointer to v (the is-defined string props are pointers
// so an explicit empty value is distinguishable from "absent").
func strPtrValue(v string) *string { return &v }

// intPtrValue returns a pointer to v (the is-defined int props are pointers so
// an explicit zero is distinguishable from "absent").
func intPtrValue(v int) *int { return &v }

// intSliceOf coerces a JSON/Go shaped type_ids value into []int. It accepts
// []int, []float64 and []any (JSON array), and nil; any other shape is an
// illegal-input error.
func intSliceOf(v any) ([]int, error) {
	switch s := v.(type) {
	case nil:
		return nil, nil
	case []int:
		return append([]int(nil), s...), nil
	case []float64:
		out := make([]int, len(s))
		for i, f := range s {
			out[i] = int(f)
		}
		return out, nil
	case []any:
		out := make([]int, 0, len(s))
		for _, e := range s {
			out = append(out, phpIntCast(e))
		}
		return out, nil
	default:
		return nil, fmt.Errorf("want a number array, got %T", v)
	}
}

// RenderChannelStrip renders one channel_strip block (JSON-shaped, as produced
// by the Scaffolder/Sanitizer) into w using the channelstrip component. Props
// are read from block["props"]; rt supplies the resolved runtime context.
// Illegal designer props (chip_limit out of [3,20], non-positive type_ids)
// return an error before any output is written.
func RenderChannelStrip(w io.Writer, block map[string]any, rt ChannelStripRuntime) error {
	props, err := ChannelStripProps(block)
	if err != nil {
		return err
	}
	return channelstrip.Render(w, channelstrip.Config{
		Props:        props,
		Context:      rt.Context,
		ThemeDesign:  rt.ThemeDesign,
		Types:        rt.Types,
		TopTypes:     rt.TopTypes,
		Routes:       rt.Routes,
		ModuleLabels: rt.ModuleLabels,
	})
}

// FindChannelStripBlock returns the first enabled channel_strip block in a page
// tree's "channel" region (the region that mounts the channel nav). A disabled
// block (enabled=false) is skipped, mirroring v11 PageBuilderTwigPageCompiler
// skipping disabled blocks at compile time. It returns nil when the page
// carries no enabled channel_strip block (e.g. np2's empty channel, a
// channelless module home, or a designer-disabled nav).
func FindChannelStripBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, v := range regionBlocks(regions, "channel") {
		if b, ok := asBlock(v); ok && blockComponent(b) == "channel_strip" && enabledOf(b) {
			return b
		}
	}
	return nil
}

// RenderChannelStripPage renders the channel_strip block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// channel_strip block; false means nothing was written (and err is nil), which
// is a valid outcome for pages without a channel nav, not an error.
func RenderChannelStripPage(w io.Writer, page map[string]any, rt ChannelStripRuntime) (bool, error) {
	block := FindChannelStripBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderBlock(w, block, rt)
}

// ComponentRenderer is the runtime render contract a page-tree component
// registers against: it turns one JSON-shaped block ({"component":...,
// "props":{...}}) into its final HTML, using the already-resolved runtime
// context rt. Props validation must happen before any output is written, so an
// illegal payload fails at the render boundary without emitting partial markup.
type ComponentRenderer func(w io.Writer, block map[string]any, rt ChannelStripRuntime) error

// runtimeRenderers is the pagebuilder runtime component registry: the
// component-id -> renderer binding that turns a sanitized page-tree block into
// its final HTML. Only components whose Go renderer exists are registered
// here; a block whose component is absent is not renderable yet (e.g.
// theme_ads is rendered by the ad server, not this runtime). This is the
// runtime counterpart of the sanitize-time knownComponentIDs whitelist and the
// componentSchemas props schema: a component is fully wired only when it is
// present in all three.
var runtimeRenderers = map[string]ComponentRenderer{
	channelstrip.ComponentID: RenderChannelStrip,
}

// RegisteredComponents returns the sorted component ids that have a runtime
// renderer (the runtime registration surface for the integrator's page
// compiler and for tests).
func RegisteredComponents() []string {
	out := make([]string, 0, len(runtimeRenderers))
	for id := range runtimeRenderers {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// IsRegisteredComponent reports whether a component id has a runtime renderer.
func IsRegisteredComponent(id string) bool {
	_, ok := runtimeRenderers[id]
	return ok
}

// RenderBlock renders one page-tree block through the runtime component
// registry. A component with no registered renderer is an error at the render
// boundary: this runtime must never render an unregistered/untrusted block.
func RenderBlock(w io.Writer, block map[string]any, rt ChannelStripRuntime) error {
	comp := blockComponent(block)
	renderer, ok := runtimeRenderers[comp]
	if !ok {
		return fmt.Errorf("pagebuilder: no runtime renderer registered for component %q", comp)
	}
	return renderer(w, block, rt)
}

// RenderChannelRegion renders every registered component block in a page's
// channel region (in tree order) and returns the number of blocks rendered.
// Blocks whose component has no runtime renderer (e.g. theme_ads, which the ad
// server renders separately) are skipped, not errors, so a channel region
// carrying the channel_strip plus banner/icon ads renders the nav and defers
// the ads to their own renderer.
func RenderChannelRegion(w io.Writer, page map[string]any, rt ChannelStripRuntime) (int, error) {
	regions, _ := page["regions"].(map[string]any)
	n := 0
	for _, v := range regionBlocks(regions, "channel") {
		b, ok := asBlock(v)
		if !ok || !enabledOf(b) {
			continue
		}
		if !IsRegisteredComponent(blockComponent(b)) {
			continue
		}
		if err := RenderBlock(w, b, rt); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
