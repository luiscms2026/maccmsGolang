package pagebuilder

import (
	"io"

	mediarelatedpanel "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-media_related_panel-template-twig"
)

// This file is the pagebuilder runtime entry for the media_related_panel
// component (PB33). media_related_panel is a detail/play panel block
// (palette: false) placed by the scaffold; it builds the related-list feed query
// from the subject (obj.*) and delegates the item cards + empty-state to the
// shared card partials. This entry bridges the JSON-shaped block
// ({"component":"media_related_panel","props":{...}}) to the typed
// mediarelatedpanel component and passes the resolved subject + items +
// resolvers as runtime values.

// MediaRelatedPanelRuntime carries the resolved subject, the already-fetched
// items and the shared SSR resolvers the media_related_panel template delegates
// to.
type MediaRelatedPanelRuntime struct {
	// Subject is the current page object (obj.type_id/vod_id/art_id/manga_id +
	// the *_rel_* keys).
	Subject mediarelatedpanel.Subject
	// Items is the already-fetched related list (mac_vod/mac_art/mac_manga).
	Items []any
	// Cover resolves mac_type_cover(type_id); nil uses card/ratio props.
	Cover mediarelatedpanel.CoverResolver
	// Card renders one list-item card via the shared partial; nil renders empty
	// items.
	Card mediarelatedpanel.CardRenderer
	// Empty renders the empty_state partial; nil renders an empty wrapper.
	Empty mediarelatedpanel.EmptyRenderer
	// LangKnown reports whether the title i18n key is known (mac_i18n_key).
	LangKnown func(title, lang string) bool
}

// MediaRelatedPanelProps extracts the media_related_panel designer props from a
// JSON-shaped block. It is the page-tree -> typed-props bridge; values are
// coerced with the sanitizer's PHP-cast semantics and the type prop is kept raw
// (int/float64/"current"). The enum/num fields are left verbatim: the
// component's render applies Normalize (empty/unknown values fall back to
// defaults, num clamped).
func MediaRelatedPanelProps(block map[string]any) mediarelatedpanel.Props {
	props, _ := block["props"].(map[string]any)
	return mediaRelatedPanelPropsFromMap(props)
}

func mediaRelatedPanelPropsFromMap(props map[string]any) mediarelatedpanel.Props {
	var p mediarelatedpanel.Props
	if props == nil {
		return p
	}
	if v, ok := props["title"]; ok {
		p.Title = stringOf(v)
	}
	if v, ok := props["title_lang"]; ok {
		p.TitleLang = stringOf(v)
	}
	if v, ok := props["num"]; ok {
		p.Num = phpIntCast(v)
	}
	if v, ok := props["relation"]; ok {
		p.Relation = phpBool(v)
	}
	if v, ok := props["bind"]; ok {
		p.Bind = stringOf(v)
	}
	if v, ok := props["type"]; ok {
		p.Type = v // raw: int / float64 / "current"
	}
	if v, ok := props["layout"]; ok {
		p.Layout = stringOf(v)
	}
	if v, ok := props["context"]; ok {
		p.Context = stringOf(v)
	}
	if v, ok := props["by"]; ok {
		p.By = stringOf(v)
	}
	if v, ok := props["card"]; ok {
		p.Card = stringOf(v)
	}
	if v, ok := props["ratio"]; ok {
		p.Ratio = stringOf(v)
	}
	if v, ok := props["row_compact"]; ok {
		p.RowCompact = phpBool(v)
	}
	if v, ok := props["text_only"]; ok {
		p.TextOnly = phpBool(v)
	}
	return p
}

// RenderMediaRelatedPanel renders one media_related_panel block (JSON-shaped)
// into w using the mediarelatedpanel component. Props are read from
// block["props"]; rt supplies the resolved subject, items and resolvers. It
// performs no I/O beyond writing to w.
func RenderMediaRelatedPanel(w io.Writer, block map[string]any, rt MediaRelatedPanelRuntime) error {
	return mediarelatedpanel.Render(w, MediaRelatedPanelProps(block), rt.Subject, rt.Items, &mediarelatedpanel.Resolvers{
		Cover:     rt.Cover,
		Card:      rt.Card,
		Empty:     rt.Empty,
		LangKnown: rt.LangKnown,
	})
}

// FindMediaRelatedPanelBlock returns the first media_related_panel block in a
// page tree across all six regions (the scaffold places it in the detail/play
// content). It returns nil when the page carries no media_related_panel block.
func FindMediaRelatedPanelBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "media_related_panel" {
				return b
			}
		}
	}
	return nil
}

// RenderMediaRelatedPanelPage renders the media_related_panel block of a page
// tree (the preset/page-tree -> HTML entry). The bool reports whether the page
// carried a media_related_panel block; false means nothing was written (and err
// is nil), which is a valid outcome for pages without a related panel, not an
// error.
func RenderMediaRelatedPanelPage(w io.Writer, page map[string]any, rt MediaRelatedPanelRuntime) (bool, error) {
	block := FindMediaRelatedPanelBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderMediaRelatedPanel(w, block, rt)
}
